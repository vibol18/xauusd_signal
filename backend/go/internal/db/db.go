// Package db owns the MySQL/MariaDB connection pool, schema migration and all
// typed persistence queries for the platform.
package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/xau-signals/go-backend/internal/migrations"
	"github.com/xau-signals/go-backend/internal/models"
)

// DB is a thin, typed wrapper around a database/sql connection pool.
type DB struct {
	Pool *sql.DB
}

type scanner interface{ Scan(dest ...any) error }

// normalizeDSN accepts either a mysql:// URL or a go-sql-driver DSN and forces
// the options the persistence layer depends on.
func normalizeDSN(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("db: empty connection URL")
	}
	if strings.HasPrefix(raw, "mysql://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("db: parse mysql URL: %w", err)
		}
		if u.Hostname() == "" {
			return "", errors.New("db: mysql URL is missing a host")
		}
		port := u.Port()
		if port == "" {
			port = "3306"
		}
		cfg := mysql.NewConfig()
		cfg.Net = "tcp"
		cfg.Addr = net.JoinHostPort(u.Hostname(), port)
		cfg.User = u.User.Username()
		cfg.Passwd, _ = u.User.Password()
		cfg.DBName = strings.TrimPrefix(u.Path, "/")
		raw = cfg.FormatDSN()
	}
	cfg, err := mysql.ParseDSN(raw)
	if err != nil {
		return "", fmt.Errorf("db: parse DSN: %w", err)
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.MultiStatements = true
	if cfg.Params == nil {
		cfg.Params = make(map[string]string)
	}
	cfg.Params["time_zone"] = "'+00:00'"
	if cfg.Collation == "" {
		cfg.Collation = "utf8mb4_unicode_ci"
	}
	return cfg.FormatDSN(), nil
}

// New creates a pool and verifies connectivity. Retry policy is owned by the
// caller (main retries with backoff during container startup).
func New(ctx context.Context, url string) (*DB, error) {
	dsn, err := normalizeDSN(url)
	if err != nil {
		return nil, err
	}
	pool, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("db: create pool: %w", err)
	}
	pool.SetMaxOpenConns(20)
	pool.SetMaxIdleConns(2)
	pool.SetConnMaxLifetime(30 * time.Minute)
	pool.SetConnMaxIdleTime(5 * time.Minute)
	if err := pool.PingContext(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: ping: %w", err)
	}
	return &DB{Pool: pool}, nil
}

// Close releases all pooled connections.
func (d *DB) Close() {
	if d != nil && d.Pool != nil {
		d.Pool.Close()
	}
}

// Ping checks database liveness.
func (d *DB) Ping(ctx context.Context) error {
	if d == nil || d.Pool == nil {
		return errors.New("db: nil pool")
	}
	return d.Pool.PingContext(ctx)
}

// Migrate applies the embedded idempotent schema under a named lock so
// concurrent replicas cannot race on DDL.
func (d *DB) Migrate(ctx context.Context) error {
	conn, err := d.Pool.Conn(ctx)
	if err != nil {
		return fmt.Errorf("db: migration connection: %w", err)
	}
	defer conn.Close()
	var locked int
	if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK('goldsignal_migrate', 15)`).Scan(&locked); err != nil {
		return fmt.Errorf("db: migration lock: %w", err)
	}
	if locked != 1 {
		return errors.New("db: migration lock unavailable")
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT RELEASE_LOCK('goldsignal_migrate')`)
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: begin migration: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	if _, err := tx.ExecContext(ctx, migrations.SQL); err != nil {
		return fmt.Errorf("db: apply migration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: commit migration: %w", err)
	}
	return nil
}

func jsonb(v any) (string, error) {
	if v == nil {
		return "[]", nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("db: marshal json: %w", err)
	}
	return string(b), nil
}

// InsertTick stores one raw quote.
func (d *DB) InsertTick(ctx context.Context, t models.Tick) error {
	_, err := d.Pool.ExecContext(ctx,
		`INSERT INTO ticks (time, symbol, bid, ask, volume) VALUES (?,?,?,?,?)`,
		time.Unix(t.Time, 0).UTC(), t.Symbol, t.Bid, t.Ask, t.Volume)
	return err
}

const tickChunkSize = 500

// InsertTicks bulk-loads raw quotes with chunked multi-row inserts.
func (d *DB) InsertTicks(ctx context.Context, ticks []models.Tick) error {
	if len(ticks) == 0 {
		return nil
	}
	tx, err := d.Pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	for start := 0; start < len(ticks); start += tickChunkSize {
		end := min(start+tickChunkSize, len(ticks))
		var query strings.Builder
		query.WriteString(`INSERT INTO ticks (time, symbol, bid, ask, volume) VALUES `)
		args := make([]any, 0, (end-start)*5)
		for i, t := range ticks[start:end] {
			if i > 0 {
				query.WriteByte(',')
			}
			query.WriteString(`(?,?,?,?,?)`)
			args = append(args, time.Unix(t.Time, 0).UTC(), t.Symbol, t.Bid, t.Ask, t.Volume)
		}
		if _, err := tx.ExecContext(ctx, query.String(), args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const candleUpsert = `INSERT INTO candles (time, symbol, timeframe, open, high, low, close, volume, closed)
	VALUES %s
	ON DUPLICATE KEY UPDATE
		open=VALUES(open), high=VALUES(high), low=VALUES(low),
		close=VALUES(close), volume=VALUES(volume), closed=VALUES(closed)`

const candleChunkSize = 250

// UpsertCandle inserts a candle or updates an existing (time,symbol,timeframe).
func (d *DB) UpsertCandle(ctx context.Context, c models.Candle) error {
	_, err := d.Pool.ExecContext(ctx,
		fmt.Sprintf(candleUpsert, `(?,?,?,?,?,?,?,?,?)`),
		time.Unix(c.Time, 0).UTC(), c.Symbol, c.Timeframe, c.Open, c.High, c.Low, c.Close, c.Volume, c.Closed)
	return err
}

// UpsertCandles bulk-upserts candles in chunked multi-row statements.
func (d *DB) UpsertCandles(ctx context.Context, candles []models.Candle) error {
	if len(candles) == 0 {
		return nil
	}
	tx, err := d.Pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	for start := 0; start < len(candles); start += candleChunkSize {
		end := min(start+candleChunkSize, len(candles))
		placeholders := make([]string, 0, end-start)
		args := make([]any, 0, (end-start)*9)
		for _, c := range candles[start:end] {
			placeholders = append(placeholders, `(?,?,?,?,?,?,?,?,?)`)
			args = append(args, time.Unix(c.Time, 0).UTC(), c.Symbol, c.Timeframe,
				c.Open, c.High, c.Low, c.Close, c.Volume, c.Closed)
		}
		query := fmt.Sprintf(candleUpsert, strings.Join(placeholders, ","))
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const candleColumns = `symbol, timeframe, UNIX_TIMESTAMP(time), open, high, low, close, volume, closed`

func scanCandle(row scanner) (models.Candle, error) {
	var c models.Candle
	err := row.Scan(&c.Symbol, &c.Timeframe, &c.Time, &c.Open, &c.High, &c.Low, &c.Close, &c.Volume, &c.Closed)
	return c, err
}

// GetCandles returns at most limit closed candles in ascending time order.
func (d *DB) GetCandles(ctx context.Context, symbol, timeframe string, limit int) ([]models.Candle, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 10000 {
		limit = 10000
	}
	rows, err := d.Pool.QueryContext(ctx, `SELECT `+candleColumns+` FROM candles
		WHERE symbol=? AND timeframe=? AND closed=1
		ORDER BY time DESC LIMIT ?`, symbol, timeframe, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.Candle, 0, limit)
	for rows.Next() {
		c, err := scanCandle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	reverseCandles(out)
	return out, nil
}

// GetCandlesSince returns candles with open time >= since, capped by limit.
func (d *DB) GetCandlesSince(ctx context.Context, symbol, timeframe string, since time.Time, limit int) ([]models.Candle, error) {
	if limit <= 0 || limit > 10000 {
		limit = 2000
	}
	rows, err := d.Pool.QueryContext(ctx, `SELECT `+candleColumns+` FROM candles
		WHERE symbol=? AND timeframe=? AND time >= ? AND closed=1
		ORDER BY time ASC LIMIT ?`, symbol, timeframe, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.Candle, 0, limit)
	for rows.Next() {
		c, err := scanCandle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func reverseCandles(c []models.Candle) {
	for i, j := 0, len(c)-1; i < j; i, j = i+1, j-1 {
		c[i], c[j] = c[j], c[i]
	}
}

// InsertSignal persists a new signal. Missing IDs are generated here.
func (d *DB) InsertSignal(ctx context.Context, s models.Signal) error {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	reasons, err := jsonb(s.Reasons)
	if err != nil {
		return err
	}
	whyNot, err := jsonb(s.WhyNot)
	if err != nil {
		return err
	}
	breakdown, err := jsonb(s.Breakdown)
	if err != nil {
		return err
	}
	ml, err := jsonb(s.ML)
	if err != nil {
		return err
	}
	var closed any
	if s.ClosedAt > 0 {
		closed = time.Unix(s.ClosedAt, 0).UTC()
	}
	_, err = d.Pool.ExecContext(ctx, `
		INSERT IGNORE INTO signals (id, symbol, direction, timeframe, entry, sl, tp1, tp2, tp3,
			rr, confidence, confluence, signal_level, session, reasons, why_not, breakdown, ml, status,
			outcome_pips, is_backtest, closed_at, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.ID, s.Symbol, s.Direction, s.Timeframe, s.Entry, s.SL, s.TP1, s.TP2, s.TP3,
		s.RR, s.Confidence, s.Confluence, s.SignalLevel, s.Session, reasons, whyNot, breakdown, ml,
		normalizeStatus(s.Status), s.OutcomePips, s.IsBacktest, closed, time.Unix(s.Time, 0).UTC())
	return err
}

// UpsertSignal stores or updates a deterministic signal record (used by closed-candle
// TREND seeds and backtest persistence without duplicating existing rows).
func (d *DB) UpsertSignal(ctx context.Context, s models.Signal) error {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.Status == "" {
		s.Status = models.StatusOpen
	}
	reasons, err := jsonb(s.Reasons)
	if err != nil {
		return err
	}
	whyNot, err := jsonb(s.WhyNot)
	if err != nil {
		return err
	}
	breakdown, err := jsonb(s.Breakdown)
	if err != nil {
		return err
	}
	ml, err := jsonb(s.ML)
	if err != nil {
		return err
	}
	var closed any
	if s.ClosedAt > 0 {
		closed = time.Unix(s.ClosedAt, 0).UTC()
	}
	_, err = d.Pool.ExecContext(ctx, `
		INSERT INTO signals (id, symbol, direction, timeframe, entry, sl, tp1, tp2, tp3,
			rr, confidence, confluence, signal_level, session, reasons, why_not, breakdown, ml, status,
			outcome_pips, is_backtest, closed_at, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE status=VALUES(status), outcome_pips=VALUES(outcome_pips), closed_at=VALUES(closed_at)`,
		s.ID, s.Symbol, s.Direction, s.Timeframe, s.Entry, s.SL, s.TP1, s.TP2, s.TP3,
		s.RR, s.Confidence, s.Confluence, s.SignalLevel, s.Session, reasons, whyNot, breakdown, ml,
		normalizeStatus(s.Status), s.OutcomePips, s.IsBacktest, closed, time.Unix(s.Time, 0).UTC())
	return err
}

func normalizeStatus(status string) string {
	if status == "" {
		return models.StatusOpen
	}
	switch status {
	case models.StatusPending, models.StatusOpen, models.StatusTP1, models.StatusTP2, models.StatusTP3,
		models.StatusClosed, models.StatusSL, models.StatusExpired:
		return status
	default:
		return models.StatusOpen
	}
}

// InsertNoTrade persists a no-trade decision.
func (d *DB) InsertNoTrade(ctx context.Context, n models.NoTrade) error {
	if n.ID == "" {
		n.ID = uuid.NewString()
	}
	reasons, err := jsonb(n.Reasons)
	if err != nil {
		return err
	}
	breakdown, err := jsonb(n.Breakdown)
	if err != nil {
		return err
	}
	_, err = d.Pool.ExecContext(ctx, `
		INSERT IGNORE INTO no_trade_decisions (id, symbol, timeframe, confluence, ml_confidence,
			reasons, breakdown, created_at)
		VALUES (?,?,?,?,?,?,?,?)`,
		n.ID, n.Symbol, n.Timeframe, n.Confluence, n.MLConfidence, reasons, breakdown,
		time.Unix(n.Time, 0).UTC())
	return err
}

// UpdateSignalStatus persists a lifecycle transition. A zero closedAt writes
// NULL (used for intermediate TP stages).
func (d *DB) UpdateSignalStatus(ctx context.Context, id, status string, outcomePips float64, closedAt time.Time) error {
	status = normalizeStatus(status)
	var closed any
	if !closedAt.IsZero() {
		closed = closedAt.UTC()
	}
	result, err := d.Pool.ExecContext(ctx,
		`UPDATE signals SET status=?, outcome_pips=?, closed_at=? WHERE id=?`,
		status, outcomePips, closed, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("db: signal %s not found", id)
	}
	return nil
}

const signalColumns = `id, symbol, direction, timeframe, entry, sl, tp1, tp2, tp3, rr,
	confidence, confluence, COALESCE(signal_level,''), session, reasons, why_not, breakdown, ml, status,
	outcome_pips, COALESCE(is_backtest, 0), COALESCE(UNIX_TIMESTAMP(closed_at), 0), UNIX_TIMESTAMP(created_at)`

func scanSignal(row scanner) (models.Signal, error) {
	var s models.Signal
	var reasons, whyNot, breakdown, ml []byte
	err := row.Scan(&s.ID, &s.Symbol, &s.Direction, &s.Timeframe, &s.Entry, &s.SL,
		&s.TP1, &s.TP2, &s.TP3, &s.RR, &s.Confidence, &s.Confluence, &s.SignalLevel, &s.Session,
		&reasons, &whyNot, &breakdown, &ml, &s.Status, &s.OutcomePips, &s.IsBacktest, &s.ClosedAt, &s.Time)
	if err != nil {
		return s, err
	}
	_ = json.Unmarshal(reasons, &s.Reasons)
	_ = json.Unmarshal(whyNot, &s.WhyNot)
	_ = json.Unmarshal(breakdown, &s.Breakdown)
	_ = json.Unmarshal(ml, &s.ML)
	if s.Reasons == nil {
		s.Reasons = []string{}
	}
	if s.WhyNot == nil {
		s.WhyNot = []string{}
	}
	if s.Breakdown == nil {
		s.Breakdown = []models.ConceptScore{}
	}
	return s, nil
}

// SignalQuery filters ListSignals requests cleanly.
type SignalQuery struct {
	Limit     int
	Status    string
	Timeframe string
	Direction string
	Level     string
	Mode      string // "", "all", "live", "backtest"
}

// ListSignals returns signals ordered newest-first. An empty status means all.
func (d *DB) ListSignals(ctx context.Context, limit int, status string) ([]models.Signal, error) {
	return d.QuerySignals(ctx, SignalQuery{Limit: limit, Status: status})
}

// ListSignalsFiltered returns signals ordered newest-first filtered optionally by status and timeframe.
func (d *DB) ListSignalsFiltered(ctx context.Context, limit int, status, timeframe string) ([]models.Signal, error) {
	return d.QuerySignals(ctx, SignalQuery{Limit: limit, Status: status, Timeframe: timeframe})
}

// QuerySignals returns signals matching the structured filter newest-first.
func (d *DB) QuerySignals(ctx context.Context, q SignalQuery) ([]models.Signal, error) {
	limit := q.Limit
	if limit <= 0 || limit > 5000 {
		limit = 200
	}
	query := `SELECT ` + signalColumns + ` FROM signals`
	conds := []string{}
	args := []any{}
	if q.Status != "" {
		conds = append(conds, `status=?`)
		args = append(args, q.Status)
	}
	if q.Timeframe != "" {
		conds = append(conds, `timeframe=?`)
		args = append(args, q.Timeframe)
	}
	if q.Direction != "" {
		conds = append(conds, `direction=?`)
		args = append(args, strings.ToUpper(q.Direction))
	}
	if q.Level != "" {
		conds = append(conds, `signal_level=?`)
		args = append(args, strings.ToUpper(q.Level))
	}
	switch strings.ToLower(strings.TrimSpace(q.Mode)) {
	case "live":
		conds = append(conds, `is_backtest=0`)
	case "backtest":
		conds = append(conds, `is_backtest=1`)
	}
	if len(conds) > 0 {
		query += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	query += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.Pool.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.Signal, 0, limit)
	for rows.Next() {
		s, err := scanSignal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ListActiveSignals returns live signals that can still hit SL/TP levels.
func (d *DB) ListActiveSignals(ctx context.Context) ([]models.Signal, error) {
	rows, err := d.Pool.QueryContext(ctx, `SELECT `+signalColumns+` FROM signals
		WHERE is_backtest=0 AND status IN ('PENDING','OPEN','TP1','TP2','TP3') ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Signal{}
	for rows.Next() {
		s, err := scanSignal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ListNoTrade returns the most recent no-trade decisions.
func (d *DB) ListNoTrade(ctx context.Context, limit int) ([]models.NoTrade, error) {
	return d.ListNoTradeFiltered(ctx, limit, "")
}

// ListNoTradeFiltered returns the most recent no-trade decisions optionally filtered by timeframe.
func (d *DB) ListNoTradeFiltered(ctx context.Context, limit int, timeframe string) ([]models.NoTrade, error) {
	if limit <= 0 || limit > 1000 {
		limit = 20
	}
	query := `SELECT id, symbol, timeframe, confluence, ml_confidence, reasons, breakdown, UNIX_TIMESTAMP(created_at) FROM no_trade_decisions`
	args := []any{}
	if timeframe != "" {
		query += ` WHERE timeframe=?`
		args = append(args, timeframe)
	}
	query += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.Pool.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.NoTrade, 0, limit)
	for rows.Next() {
		var n models.NoTrade
		var reasons, breakdown []byte
		if err := rows.Scan(&n.ID, &n.Symbol, &n.Timeframe, &n.Confluence, &n.MLConfidence,
			&reasons, &breakdown, &n.Time); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(reasons, &n.Reasons)
		_ = json.Unmarshal(breakdown, &n.Breakdown)
		if n.Reasons == nil {
			n.Reasons = []string{}
		}
		if n.Breakdown == nil {
			n.Breakdown = []models.ConceptScore{}
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// UpsertEconomicEvent stores a calendar entry idempotently.
func (d *DB) UpsertEconomicEvent(ctx context.Context, e models.EconomicEvent) error {
	var country any
	if e.Country != "" {
		country = e.Country
	}
	_, err := d.Pool.ExecContext(ctx, `
		INSERT INTO economic_events (time, currency, impact, title, country)
		VALUES (?,?,?,?,?)
		ON DUPLICATE KEY UPDATE impact=VALUES(impact), country=VALUES(country)`,
		time.Unix(e.Time, 0).UTC(), e.Currency, e.Impact, e.Title, country)
	return err
}

// ListEvents returns upcoming/recent economic events in ascending time order.
func (d *DB) ListEvents(ctx context.Context, limit int) ([]models.EconomicEvent, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := d.Pool.QueryContext(ctx, `
		SELECT UNIX_TIMESTAMP(time), currency, impact, title, COALESCE(country,'')
		FROM economic_events ORDER BY time ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.EconomicEvent, 0, limit)
	for rows.Next() {
		var e models.EconomicEvent
		if err := rows.Scan(&e.Time, &e.Currency, &e.Impact, &e.Title, &e.Country); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// UserByEmail looks up a dashboard user for password verification (DB fallback
// when the user is not configured via environment variables).
func (d *DB) UserByEmail(ctx context.Context, email string) (hash string, found bool, err error) {
	err = d.Pool.QueryRowContext(ctx, `SELECT password_hash FROM app_users WHERE email=?`, email).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return hash, true, nil
}

// CreateUser inserts a dashboard account. created is false when the email is
// already registered; the existing row is left untouched.
func (d *DB) CreateUser(ctx context.Context, email, hash, role string) (created bool, err error) {
	result, err := d.Pool.ExecContext(ctx, `
		INSERT IGNORE INTO app_users (email, password_hash, role) VALUES (?,?,?)`, email, hash, role)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

// LogAlertDelivery records one delivery attempt for observability.
func (d *DB) LogAlertDelivery(ctx context.Context, signalID, channel, recipient, status string, errText string) error {
	var e any
	if errText != "" {
		e = errText
	}
	_, err := d.Pool.ExecContext(ctx, `
		INSERT INTO alert_deliveries (signal_id, channel, recipient, status, `+"`error`"+`)
		VALUES (?,?,?,?,?)`, signalID, channel, recipient, status, e)
	return err
}

// DefaultCostPips accounts for realistic XAUUSD spread (~30 pips) + slippage (~5 pips) per closed trade.
const DefaultCostPips = 35.0

// StatsFilter configures GET /api/v1/stats aggregation.
type StatsFilter struct {
	Level     string   // "", "TREND", "STRONG"
	Mode      string   // "live", "backtest", "all"
	Timeframe string   // "", "M5", ...
	CostPips  *float64 // override DefaultCostPips
}

// GetStats computes live performance aggregates from stored signals.
func (d *DB) GetStats(ctx context.Context) (models.Stats, error) {
	return d.GetStatsFiltered(ctx, StatsFilter{Mode: "live"})
}

// GetStatsFiltered computes performance aggregates matching the given filters and broker cost.
func (d *DB) GetStatsFiltered(ctx context.Context, filter StatsFilter) (models.Stats, error) {
	costPips := DefaultCostPips
	if filter.CostPips != nil && *filter.CostPips >= 0 {
		costPips = *filter.CostPips
	}
	stats := models.Stats{
		SpreadSlippagePips: costPips,
		ByDirection: map[string]models.DirectionStats{
			"BUY":  {},
			"SELL": {},
		},
		ByTimeframe: map[string]models.StatBucket{},
		BySession:   map[string]models.StatBucket{},
		ByConcept:   map[string]models.StatBucket{},
	}
	query := `SELECT ` + signalColumns + ` FROM signals`
	conds := []string{}
	args := []any{}
	switch strings.ToLower(strings.TrimSpace(filter.Mode)) {
	case "backtest":
		conds = append(conds, `is_backtest=1`)
	case "all":
		// Include both live and backtest signals when explicitly requested.
	default:
		conds = append(conds, `is_backtest=0`)
	}
	if filter.Level != "" {
		conds = append(conds, `signal_level=?`)
		args = append(args, strings.ToUpper(filter.Level))
	}
	if filter.Timeframe != "" {
		conds = append(conds, `timeframe=?`)
		args = append(args, strings.ToUpper(filter.Timeframe))
	}
	if len(conds) > 0 {
		query += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	query += ` ORDER BY COALESCE(closed_at, created_at) ASC, created_at ASC`

	rows, err := d.Pool.QueryContext(ctx, query, args...)
	if err != nil {
		return stats, err
	}
	defer rows.Close()
	var grossProfit, grossLoss float64
	var rrSum float64
	equity, peak, maxDD := 0.0, 0.0, 0.0
	type dirAcc struct {
		trades, wins, losses int64
		totalPips, rrSum     float64
		grossWin, grossLoss  float64
		eq, peak, maxDD      float64
	}
	dirMap := map[string]*dirAcc{"BUY": {}, "SELL": {}}
	stats.EquityCurve = make([]models.EquityPoint, 0)
	stats.WinLossHistory = make([]models.WinLossPoint, 0)
	for rows.Next() {
		s, err := scanSignal(rows)
		if err != nil {
			return stats, err
		}
		if s.Status == models.StatusRejected {
			continue
		}
		stats.TotalSignals++
		if s.IsActive() {
			stats.OpenSignals++
			continue
		}
		if s.Status == models.StatusExpired {
			// Expired signals closed at entry (0 pips) — do not distort win rate or losses.
			stats.ClosedSignals++
			pointTime := s.ClosedAt
			if pointTime <= 0 {
				pointTime = s.Time
			}
			stats.WinLossHistory = append(stats.WinLossHistory, models.WinLossPoint{Time: pointTime, Pips: 0, Result: "EXPIRED"})
			continue
		}
		stats.ClosedSignals++
		pips := s.OutcomePips - costPips
		riskPips := math.Abs(s.Entry-s.SL) * models.PipUnitsPerPriceUnit
		realizedR := s.RR
		if riskPips >= 1.0 {
			realizedR = pips / riskPips
		}
		rrSum += realizedR
		stats.TotalPips += pips
		equity += pips
		pointTime := s.ClosedAt
		if pointTime <= 0 {
			pointTime = s.Time
		}
		stats.EquityCurve = append(stats.EquityCurve, models.EquityPoint{Time: pointTime, Equity: equity})
		result := "LOSS"
		if pips > 0 {
			result = "WIN"
		} else if pips == 0 {
			result = "BREAKEVEN"
		}
		stats.WinLossHistory = append(stats.WinLossHistory, models.WinLossPoint{Time: pointTime, Pips: pips, Result: result})
		if equity > peak {
			peak = equity
		}
		if dd := peak - equity; dd > maxDD {
			maxDD = dd
		}
		won := pips > 0
		if won {
			stats.Wins++
			grossProfit += pips
		} else {
			stats.Losses++
			grossLoss += -pips
		}
		dKey := "BUY"
		if !s.IsBuy() {
			dKey = "SELL"
		}
		da := dirMap[dKey]
		da.trades++
		da.totalPips += pips
		da.rrSum += realizedR
		da.eq += pips
		if da.eq > da.peak {
			da.peak = da.eq
		}
		if dd := da.peak - da.eq; dd > da.maxDD {
			da.maxDD = dd
		}
		if won {
			da.wins++
			da.grossWin += pips
		} else {
			da.losses++
			da.grossLoss += -pips
		}
		updateBucket(stats.ByTimeframe, s.Timeframe, pips, won, realizedR)
		updateBucket(stats.BySession, s.Session, pips, won, realizedR)
		seen := map[string]bool{}
		for _, c := range s.Breakdown {
			aligned := (s.Direction == "BUY" && c.Score > 0) || (s.Direction == "SELL" && c.Score < 0)
			if c.Concept == "" || seen[c.Concept] || !aligned {
				continue
			}
			seen[c.Concept] = true
			updateBucket(stats.ByConcept, c.Concept, pips, won, realizedR)
		}
	}
	if err := rows.Err(); err != nil {
		return stats, err
	}
	decided := stats.Wins + stats.Losses
	if decided > 0 {
		stats.WinRate = float64(stats.Wins) / float64(decided) * 100
		stats.AvgRR = rrSum / float64(decided)
	}
	if stats.ClosedSignals > 0 {
		finalizeBuckets(stats.ByTimeframe)
		finalizeBuckets(stats.BySession)
		finalizeBuckets(stats.ByConcept)
	}
	for k, da := range dirMap {
		ds := models.DirectionStats{
			Trades:          da.trades,
			Wins:            da.wins,
			Losses:          da.losses,
			MaxDrawdownPips: da.maxDD,
			TotalPips:       da.totalPips,
		}
		if da.trades > 0 {
			ds.WinRate = float64(da.wins) / float64(da.trades) * 100
			ds.AvgRR = da.rrSum / float64(da.trades)
		}
		if da.grossLoss > 0 {
			ds.ProfitFactor = da.grossWin / da.grossLoss
		} else if da.grossWin > 0 {
			ds.ProfitFactor = 99.99
		}
		stats.ByDirection[k] = ds
	}
	stats.MaxDrawdown = maxDD
	stats.MaxDrawdownPips = maxDD
	if grossLoss > 0 {
		stats.ProfitFactor = grossProfit / grossLoss
	} else if grossProfit > 0 {
		stats.ProfitFactor = 99.99
	}
	return stats, nil
}

func normalizeRejectionRule(raw string) string {
	r := strings.TrimSpace(raw)
	if r == "" {
		return ""
	}
	if idx := strings.Index(r, ": current"); idx > 0 {
		return strings.TrimSpace(r[:idx])
	}
	lower := strings.ToLower(r)
	switch {
	case strings.HasPrefix(lower, "confluence"):
		return "Confluence score below minimum"
	case strings.HasPrefix(lower, "ml confidence"):
		return "ML confidence below minimum"
	case strings.HasPrefix(lower, "ml direction opposes"):
		return "ML direction opposes concept confluence"
	case strings.HasPrefix(lower, "ml buy/sell probabilities"):
		return "ML buy/sell probabilities nearly tied"
	case strings.Contains(lower, "mtf conflict"):
		return "MTF conflict: higher timeframe opposes entry"
	case strings.HasPrefix(lower, "high-impact news"):
		return "High-impact news blackout window"
	case strings.HasPrefix(lower, "analysis unavailable"):
		return "AI analysis error / unavailable"
	case strings.Contains(lower, "did not emit a qualifying signal"):
		return "No qualifying gate pass"
	case strings.Index(r, ":") > 0 && strings.Contains(r[:strings.Index(r, ":")], "."):
		return "" // concept explanation line, not a hard gate rule
	case strings.Contains(lower, "fvg") || strings.Contains(lower, "order block") ||
		strings.Contains(lower, "supertrend") || strings.Contains(lower, "ema stack") ||
		strings.Contains(lower, "cloud") || strings.Contains(lower, "fib") ||
		strings.Contains(lower, "value area") || strings.Contains(lower, "clustered") ||
		strings.Contains(lower, "market structure") || strings.Contains(lower, "rejection wick"):
		return "" // directional indicator description, not gate failure rule
	}
	return r
}

// GetRejectionSummary aggregates rejected rules across no_trade_decisions for the last N days.
func (d *DB) GetRejectionSummary(ctx context.Context, days int) ([]models.RuleRejectionCount, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	rows, err := d.Pool.QueryContext(ctx, `
		SELECT reasons FROM no_trade_decisions
		WHERE created_at >= DATE_SUB(UTC_TIMESTAMP(), INTERVAL ? DAY)`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[string]int64)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var reasons []string
		if err := json.Unmarshal(raw, &reasons); err != nil {
			continue
		}
		seenInRow := make(map[string]bool)
		for _, r := range reasons {
			rule := normalizeRejectionRule(r)
			if rule == "" || seenInRow[rule] {
				continue
			}
			seenInRow[rule] = true
			counts[rule]++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]models.RuleRejectionCount, 0, len(counts))
	for rule, count := range counts {
		out = append(out, models.RuleRejectionCount{Rule: rule, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count == out[j].Count {
			return out[i].Rule < out[j].Rule
		}
		return out[i].Count > out[j].Count
	})
	return out, nil
}

func finalizeBuckets(m map[string]models.StatBucket) {
	for k, b := range m {
		if b.Signals > 0 {
			b.WinRate = float64(b.Wins) / float64(b.Signals) * 100
			b.AvgRR /= float64(b.Signals)
		}
		m[k] = b
	}
}

func updateBucket(m map[string]models.StatBucket, key string, pips float64, won bool, rr float64) {
	if key == "" {
		key = "UNKNOWN"
	}
	b := m[key]
	b.Signals++
	b.TotalPips += pips
	b.AvgRR += rr
	if won {
		b.Wins++
	}
	m[key] = b
}
