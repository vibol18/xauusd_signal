// Package engine turns closed candles into AI analysis requests, persists the
// resulting signals/no-trade decisions and drives their lifecycle.
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/xau-signals/go-backend/internal/analysis"
	"github.com/xau-signals/go-backend/internal/cache"
	"github.com/xau-signals/go-backend/internal/candle"
	"github.com/xau-signals/go-backend/internal/config"
	"github.com/xau-signals/go-backend/internal/metrics"
	"github.com/xau-signals/go-backend/internal/models"
)

// Store is the persistence surface needed by the engine and tracker.
type Store interface {
	GetCandles(ctx context.Context, symbol, timeframe string, limit int) ([]models.Candle, error)
	ListEvents(ctx context.Context, limit int) ([]models.EconomicEvent, error)
	InsertSignal(ctx context.Context, s models.Signal) error
	InsertNoTrade(ctx context.Context, n models.NoTrade) error
	ListActiveSignals(ctx context.Context) ([]models.Signal, error)
	UpdateSignalStatus(ctx context.Context, id, status string, outcomePips float64, closedAt time.Time) error
}

// Publisher publishes domain events to Redis.
type Publisher interface {
	Publish(ctx context.Context, channel string, payload any) error
	XAddSignal(ctx context.Context, s models.Signal) error
}

// Alerter dispatches signal notifications.
type Alerter interface {
	Dispatch(ctx context.Context, s models.Signal)
}

// Hub receives WebSocket envelopes. It is normally backed by Redis PubSub so
// multiple backend replicas share one fan-out path.
type Hub interface {
	Broadcast(msg models.WSMessage)
}

// PriceGuard reports whether live prices are trustworthy. Analysis is skipped
// while it is unhealthy, so no signal can be produced from stale or
// disagreeing sources.
type PriceGuard interface {
	Healthy() bool
}

// CandlePersister stores closed live candles.
type CandlePersister interface {
	UpsertCandle(ctx context.Context, c models.Candle) error
}

// Deps holds all injected collaborators. Nil values are replaced by safe
// no-ops, which keeps unit tests lightweight.
type Deps struct {
	Store       Store
	Publisher   Publisher
	Alerter     Alerter
	Hub         Hub
	Candles     *candle.Store
	HTTPClient  *http.Client
	Tracker     *Tracker
	PriceGuard  PriceGuard
	CandleStore CandlePersister
	Engine      *Engine
}

// Engine analyses closed candles and manages signal outcomes.
type Engine struct {
	cfg            *config.Config
	store          Store
	publisher      Publisher
	alerter        Alerter
	hub            Hub
	candles        *candle.Store
	client         *http.Client
	tracker        *Tracker
	priceGuard     PriceGuard
	candleStore    CandlePersister
	ctxCache       *contextCache
	seen           map[string]struct{}
	analysisTFs    map[string]struct{}
	lastScanByTF   map[string]int64
	signalMu       sync.Mutex
	lastSignal     map[string]time.Time
	statsMu        sync.Mutex
	running        bool
	lastRun        time.Time
	buyScore       float64
	sellScore      float64
	recommendations map[string]Recommendation
}

// TimeframeScanStatus summarizes scan freshness vs closed candles for one timeframe.
type TimeframeScanStatus struct {
	Timeframe        string `json:"timeframe"`
	LastScanTime     int64  `json:"lastScanTime"`
	LatestCandleTime int64  `json:"latestCandleTime"`
	LagCandles       int64  `json:"lagCandles"`
	Stale            bool   `json:"stale"`
}

// EngineSnapshot is a consistent, race-free view of engine runtime status for
// the /health endpoint.
type EngineSnapshot struct {
	Running   bool      `json:"running"`
	LastRun   time.Time `json:"lastRun"`
	BuyScore  float64   `json:"buyScore"`
	SellScore float64   `json:"sellScore"`
}

// Snapshot returns the current engine status for observability.
func (e *Engine) Snapshot() EngineSnapshot {
	if e == nil {
		return EngineSnapshot{}
	}
	e.statsMu.Lock()
	defer e.statsMu.Unlock()
	return EngineSnapshot{Running: e.running, LastRun: e.lastRun, BuyScore: e.buyScore, SellScore: e.sellScore}
}

// Recommendation is the current BUY/SELL/HOLD chart stance for one timeframe,
// derived from the latest AI analysis. It is advisory: HOLD means the model sees
// no tradable setup this cycle. Buy/Sell/Hold are the ML three-way percentages.
type Recommendation struct {
	Symbol          string    `json:"symbol"`
	Timeframe       string    `json:"timeframe"`
	Action          string    `json:"action"`
	Confidence      float64   `json:"confidence"`
	Confluence      float64   `json:"confluence"`
	MLConfidence    float64   `json:"mlConfidence"`
	MinConfluence   float64   `json:"minConfluence"`
	MinMLConfidence float64   `json:"minMlConfidence"`
	MeetsThresholds bool      `json:"meetsThresholds"`
	Buy             float64   `json:"buy"`
	Sell            float64   `json:"sell"`
	Hold            float64   `json:"hold"`
	Reason          string    `json:"reason"`
	LastScanTime    int64     `json:"lastScanTime"`
	LatestCandleTime int64    `json:"latestCandleTime"`
	ScanLagCandles  int64     `json:"scanLagCandles"`
	ScanStale       bool      `json:"scanStale"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

func (e *Engine) setRecommendation(rec Recommendation) {
	if e == nil {
		return
	}
	tf := strings.ToUpper(rec.Timeframe)
	st := e.TimeframeScanStatus(tf)
	rec.LastScanTime = st.LastScanTime
	rec.LatestCandleTime = st.LatestCandleTime
	rec.ScanLagCandles = st.LagCandles
	rec.ScanStale = st.Stale
	rec.UpdatedAt = time.Now().UTC()
	e.statsMu.Lock()
	if e.recommendations == nil {
		e.recommendations = make(map[string]Recommendation)
	}
	e.recommendations[tf] = rec
	e.statsMu.Unlock()
}

// Recommendation returns the latest stance for a timeframe.
func (e *Engine) Recommendation(timeframe string) (Recommendation, bool) {
	if e == nil {
		return Recommendation{}, false
	}
	e.statsMu.Lock()
	rec, ok := e.recommendations[strings.ToUpper(timeframe)]
	e.statsMu.Unlock()
	if !ok {
		return Recommendation{}, false
	}
	st := e.TimeframeScanStatus(timeframe)
	rec.LastScanTime = st.LastScanTime
	rec.LatestCandleTime = st.LatestCandleTime
	rec.ScanLagCandles = st.LagCandles
	rec.ScanStale = st.Stale
	return rec, true
}

// Recommendations returns every timeframe's latest stance, sorted by timeframe.
func (e *Engine) Recommendations() []Recommendation {
	if e == nil {
		return []Recommendation{}
	}
	e.statsMu.Lock()
	out := make([]Recommendation, 0, len(e.recommendations))
	for _, rec := range e.recommendations {
		out = append(out, rec)
	}
	e.statsMu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Timeframe < out[j].Timeframe })
	return out
}

func (e *Engine) markRun(at time.Time) {
	e.statsMu.Lock()
	e.running = true
	e.lastRun = at
	e.statsMu.Unlock()
}

func (e *Engine) recordScore(isBuy bool, score float64) {
	e.statsMu.Lock()
	if isBuy {
		e.buyScore = score
	} else {
		e.sellScore = score
	}
	e.statsMu.Unlock()
}

// New builds an engine from injected dependencies.
func New(cfg *config.Config, deps Deps) *Engine {
	if deps.HTTPClient == nil {
		deps.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if deps.Candles == nil {
		deps.Candles = candle.NewStore(cfg.Symbol, 2000)
	}
	return &Engine{
		cfg:             cfg, store: deps.Store, publisher: deps.Publisher,
		alerter:         deps.Alerter, hub: deps.Hub, candles: deps.Candles,
		client:          deps.HTTPClient, tracker: deps.Tracker,
		priceGuard:      deps.PriceGuard, candleStore: deps.CandleStore,
		ctxCache:        newContextCache(), seen: make(map[string]struct{}),
		analysisTFs:     analysisTimeframeSet(cfg), lastScanByTF: make(map[string]int64),
		lastSignal:      make(map[string]time.Time),
		lastRun:         time.Time{},
		buyScore:        0,
		sellScore:       0,
		recommendations: make(map[string]Recommendation),
	}
}

func (e *Engine) markAnalyzed(tf string, candleTime int64) {
	if e == nil || candleTime <= 0 {
		return
	}
	key := strings.ToUpper(strings.TrimSpace(tf))
	e.statsMu.Lock()
	if e.lastScanByTF == nil {
		e.lastScanByTF = make(map[string]int64)
	}
	if candleTime > e.lastScanByTF[key] {
		e.lastScanByTF[key] = candleTime
	}
	e.running = true
	e.lastRun = time.Now().UTC()
	e.statsMu.Unlock()
}

func (e *Engine) lastScanTime(tf string) int64 {
	if e == nil {
		return 0
	}
	key := strings.ToUpper(strings.TrimSpace(tf))
	e.statsMu.Lock()
	defer e.statsMu.Unlock()
	return e.lastScanByTF[key]
}

// SeedScanTimes initializes per-timeframe scan watermarks from stored signals and no-trade decisions.
func (e *Engine) SeedScanTimes(ctx context.Context) {
	if e == nil || e.store == nil {
		return
	}
	if sigs, err := e.store.ListActiveSignals(ctx); err == nil {
		for _, s := range sigs {
			e.markAnalyzed(s.Timeframe, s.Time)
		}
	}
}

// RecordSeededScan records an external/DB-loaded scan watermark without updating lastRun clock.
func (e *Engine) RecordSeededScan(tf string, candleTime int64) {
	if e == nil || candleTime <= 0 {
		return
	}
	key := strings.ToUpper(strings.TrimSpace(tf))
	e.statsMu.Lock()
	if e.lastScanByTF == nil {
		e.lastScanByTF = make(map[string]int64)
	}
	if candleTime > e.lastScanByTF[key] {
		e.lastScanByTF[key] = candleTime
	}
	e.statsMu.Unlock()
}

// TimeframeScanStatus reports scan lag relative to the latest closed candle for tf.
func (e *Engine) TimeframeScanStatus(tf string) TimeframeScanStatus {
	key := strings.ToUpper(strings.TrimSpace(tf))
	lastScan := e.lastScanTime(key)
	var latestCandle int64
	if e != nil && e.candles != nil {
		if recent := e.candles.Recent(key, 5); len(recent) > 0 {
			for i := len(recent) - 1; i >= 0; i-- {
				if recent[i].Closed {
					latestCandle = recent[i].Time
					break
				}
			}
		}
	}
	var lag int64
	stale := false
	if latestCandle > 0 {
		if lastScan <= 0 {
			lag = 999
			stale = true
		} else if latestCandle > lastScan {
			dur, err := models.TimeframeDuration(key)
			if err == nil && dur > 0 {
				step := int64(dur.Seconds())
				lag = (latestCandle - lastScan) / step
				stale = lag > 2
			}
		}
	}
	return TimeframeScanStatus{
		Timeframe:        key,
		LastScanTime:     lastScan,
		LatestCandleTime: latestCandle,
		LagCandles:       lag,
		Stale:            stale,
	}
}

// ScanStatus returns scan freshness for every configured analysis timeframe.
func (e *Engine) ScanStatus() []TimeframeScanStatus {
	if e == nil {
		return nil
	}
	tfs := make([]string, 0, len(e.analysisTFs))
	for tf := range e.analysisTFs {
		tfs = append(tfs, tf)
	}
	sort.Strings(tfs)
	out := make([]TimeframeScanStatus, 0, len(tfs))
	for _, tf := range tfs {
		out = append(out, e.TimeframeScanStatus(tf))
	}
	return out
}

// CatchUpLatestClosed evaluates any analysis timeframe whose latest closed candle is
// newer than the last completed scan (fixes stalls after restarts or downtime gaps).
func (e *Engine) CatchUpLatestClosed(ctx context.Context) {
	if e == nil || e.candles == nil {
		return
	}
	if e.priceGuard != nil && !e.priceGuard.Healthy() {
		slog.Warn("catch-up scan deferred: market data unhealthy")
		return
	}
	tfs := make([]string, 0, len(e.analysisTFs))
	for tf := range e.analysisTFs {
		tfs = append(tfs, tf)
	}
	sort.Strings(tfs)
	for _, tf := range tfs {
		if ctx.Err() != nil {
			return
		}
		recent := e.candles.Recent(tf, 200)
		var latestClosed *models.Candle
		for i := len(recent) - 1; i >= 0; i-- {
			if recent[i].Closed {
				c := recent[i]
				latestClosed = &c
				break
			}
		}
		if latestClosed == nil && e.store != nil && e.cfg != nil {
			if fetched, err := e.store.GetCandles(ctx, e.cfg.Symbol, tf, 5); err == nil {
				for i := len(fetched) - 1; i >= 0; i-- {
					if fetched[i].Closed {
						c := fetched[i]
						latestClosed = &c
						break
					}
				}
			}
		}
		if latestClosed == nil {
			continue
		}
		lastScan := e.lastScanTime(tf)
		if latestClosed.Time <= lastScan {
			// Ensure in-memory recommendation exists after startup even if DB already had the bar.
			if _, ok := e.Recommendation(tf); ok {
				continue
			}
		}
		if err := e.Analyze(ctx, *latestClosed); err != nil {
			slog.Warn("catch-up analysis failed", "timeframe", tf, "time", latestClosed.Time, "error", err)
		} else {
			slog.Info("catch-up analysis complete", "timeframe", tf, "time", latestClosed.Time)
		}
	}
}

func analysisTimeframeSet(cfg *config.Config) map[string]struct{} {
	tfs := cfg.AnalysisTimeframes
	if len(tfs) == 0 {
		tfs = cfg.Timeframes
	}
	set := make(map[string]struct{}, len(tfs))
	for _, tf := range tfs {
		set[strings.ToUpper(strings.TrimSpace(tf))] = struct{}{}
	}
	return set
}

func (e *Engine) analyses(tf string) bool {
	_, ok := e.analysisTFs[strings.ToUpper(tf)]
	return ok
}

// Run consumes closed candles until ctx is cancelled.
func (e *Engine) Run(ctx context.Context, candles <-chan models.Candle) error {
	e.statsMu.Lock()
	e.running = true
	e.statsMu.Unlock()
	defer func() {
		e.statsMu.Lock()
		e.running = false
		e.statsMu.Unlock()
	}()
	catchUpTicker := time.NewTicker(60 * time.Second)
	defer catchUpTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-catchUpTicker.C:
			e.CatchUpLatestClosed(ctx)
		case c, ok := <-candles:
			if !ok {
				return errors.New("engine: candle channel closed")
			}
			if !c.Closed {
				continue
			}
			if e.priceGuard != nil && !e.priceGuard.Healthy() {
				slog.Warn("market data unhealthy; new signals blocked", "timeframe", c.Timeframe, "time", c.Time)
				continue
			}
			key := fmt.Sprintf("%s:%d", c.Timeframe, c.Time)
			if _, duplicate := e.seen[key]; duplicate {
				continue
			}
			e.seen[key] = struct{}{}
			if len(e.seen) > 2048 {
				e.seen = make(map[string]struct{})
			}
			if e.hub != nil {
				e.hub.Broadcast(models.WSMessage{Type: "candle", Data: c, TS: time.Now().UnixMilli()})
			}
			if e.candleStore != nil {
				if err := e.candleStore.UpsertCandle(ctx, c); err != nil {
					slog.Warn("live candle persistence failed", "timeframe", c.Timeframe, "error", err)
				}
			}
			if e.tracker != nil {
				if e.cfg.SignalMaxAgeMinutes > 0 {
					maxAge := time.Duration(e.cfg.SignalMaxAgeMinutes) * time.Minute
					nowRef := time.Now().UTC()
					if ct := time.Unix(c.Time, 0).UTC(); ct.After(nowRef) {
						nowRef = ct
					}
					if err := e.tracker.ExpireStale(ctx, nowRef, maxAge); err != nil {
						slog.Warn("signal expiry failed", "error", err)
					}
				}
				if err := e.tracker.OnCandle(ctx, c); err != nil {
					slog.Warn("signal tracker failed", "error", err)
				}
			}
			e.checkTrendFlip(ctx, c)
			if !e.analyses(c.Timeframe) {
				continue
			}
			e.markRun(time.Now().UTC())
			if err := e.Analyze(ctx, c); err != nil {
				delete(e.seen, key)
				slog.Warn("analysis failed", "timeframe", c.Timeframe, "time", c.Time, "error", err)
			}
		}
	}
}

func (e *Engine) buildTrendSignal(c models.Candle, flip analysis.TrailFlip, isBacktest bool) models.Signal {
	prefix := "trend"
	if isBacktest {
		prefix = "bt-trend"
	}
	symbol := c.Symbol
	if symbol == "" && e.cfg != nil {
		symbol = e.cfg.Symbol
	}
	if symbol == "" {
		symbol = "XAUUSD"
	}
	return models.Signal{
		ID:          fmt.Sprintf("%s-%s-%s-%d-%s", prefix, symbol, c.Timeframe, c.Time, flip.Direction),
		Symbol:      symbol,
		Direction:   flip.Direction,
		Timeframe:   c.Timeframe,
		Time:        c.Time,
		Entry:       flip.Entry,
		SL:          flip.SL,
		TP1:         flip.TP1,
		TP2:         flip.TP2,
		TP3:         flip.TP3,
		RR:          flip.RR,
		Confidence:  0,
		Confluence:  0,
		SignalLevel: models.LevelTrend,
		Session:     sessionForTime(c.Time),
		Reasons:     []string{fmt.Sprintf("Stepped ATR Trail (10, 3.0) flipped %s on closed %s candle", flip.Direction, c.Timeframe)},
		WhyNot:      []string{},
		Breakdown:   []models.ConceptScore{},
		ML:          models.MLResult{ModelVersion: "trail-10-3"},
		Status:      models.StatusOpen,
		IsBacktest:  isBacktest,
	}
}

func (e *Engine) checkTrendFlip(ctx context.Context, c models.Candle) {
	if e == nil || e.candles == nil || !c.Closed {
		return
	}
	started := time.Now()
	recent := e.candles.Recent(c.Timeframe, 250)
	if len(recent) < 15 {
		return
	}
	flips := analysis.DetectTrailFlips(recent, 10, 3.0)
	if len(flips) == 0 {
		return
	}
	latest := flips[len(flips)-1]
	if latest.Time != c.Time {
		return
	}
	sig := e.buildTrendSignal(c, latest, false)
	if e.tracker != nil {
		e.tracker.CloseOppositeTrend(ctx, sig.Symbol, sig.Timeframe, sig.Direction, sig.Entry, time.Unix(c.Time, 0).UTC())
		e.tracker.Add(sig)
	}
	if e.store != nil {
		if err := e.store.InsertSignal(ctx, sig); err != nil {
			slog.Warn("trend signal insert failed", "signal", sig.ID, "error", err)
		}
	}
	if e.hub != nil {
		e.hub.Broadcast(models.WSMessage{Type: "signal", Data: sig, TS: time.Now().UnixMilli()})
	}
	if e.publisher != nil {
		if err := e.publisher.Publish(ctx, cache.ChannelSignals, sig); err != nil {
			slog.Warn("trend signal publish failed", "signal", sig.ID, "error", err)
		}
	}
	slog.Info("trend signal emitted", "signal", sig.ID, "timeframe", c.Timeframe, "direction", sig.Direction, "session", sig.Session, "processMs", time.Since(started).Milliseconds())
}

// SeedHistoricalTrendSignals registers only the latest confirmed closed-candle
// TREND flip per timeframe (M1..D1) as live (is_backtest=0, INSERT IGNORE) so
// startup never mixes short-history snapshots into the 6-month backtest bucket.
func (e *Engine) SeedHistoricalTrendSignals(ctx context.Context) {
	if e == nil || e.candles == nil || e.store == nil {
		return
	}
	for _, tf := range []string{models.TFM1, models.TFM5, models.TFM15, models.TFM30, models.TFH1, models.TFH4, models.TFD1} {
		if ctx.Err() != nil {
			return
		}
		bars := e.candles.Recent(tf, 600)
		if len(bars) < 20 {
			continue
		}
		flips := analysis.DetectTrailFlips(bars, 10, 3.0)
		if len(flips) == 0 {
			continue
		}
		fl := flips[len(flips)-1]
		c := bars[fl.Index]
		sig := e.buildTrendSignal(c, fl, false)
		// Replay closed subsequent bars strictly SL-first to catch any level hit before restart.
		for j := fl.Index + 1; j < len(bars); j++ {
			b := bars[j]
			if sig.HitSL(b.Low, b.High) {
				sig.Status = models.StatusSL
				sig.OutcomePips = -math.Abs(round2(sig.Pips(sig.SL)))
				sig.ClosedAt = b.Time
				break
			}
			tier := sig.ReachedTP(b.Low, b.High)
			if tier >= 3 {
				sig.Status = models.StatusClosed
				sig.OutcomePips = round2(sig.Pips(sig.TP3))
				sig.ClosedAt = b.Time
				break
			} else if tier == 2 {
				sig.Status = models.StatusTP2
				sig.OutcomePips = round2(sig.Pips(sig.TP2))
			} else if tier == 1 && sig.Status == models.StatusOpen {
				sig.Status = models.StatusTP1
				sig.OutcomePips = round2(sig.Pips(sig.TP1))
			}
		}
		if err := e.store.InsertSignal(ctx, sig); err != nil {
			slog.Warn("seed trend signal failed", "signal", sig.ID, "error", err)
		}
		if sig.IsActive() && e.tracker != nil {
			e.tracker.Add(sig)
		}
	}
}

// MarketContext is the non-candle context sent with every /analyze request.
type MarketContext struct {
	DXY            float64   `json:"dxy"`
	DXYChangePct   float64   `json:"dxyChangePct"`
	US10Y          float64   `json:"us10y"`
	US10YChangePct float64   `json:"us10yChangePct"`
	Sentiment      float64   `json:"sentiment"`
	UpdatedAt      time.Time `json:"updatedAt,omitempty"`
}

// UpdateContext replaces the in-memory macro context (also mirrored to Redis
// under xau:context so other replicas see it).
func (e *Engine) UpdateContext(ctx context.Context, mc MarketContext) error {
	mc.UpdatedAt = time.Now().UTC()
	e.ctxCache.SetMarket(mc)
	if e.publisher != nil {
		// cache.Cache implements SetJSON; a generic Publisher may not.
		if setter, ok := e.publisher.(interface {
			SetJSON(context.Context, string, any, time.Duration) error
		}); ok {
			return setter.SetJSON(ctx, cache.ContextKey, mc, 30*time.Minute)
		}
	}
	return nil
}

type newsItem struct {
	Time     int64  `json:"time"`
	Currency string `json:"currency"`
	Impact   string `json:"impact"`
	Title    string `json:"title"`
}

type analysisThresholds struct {
	MinConfluence    float64 `json:"minConfluence"`
	MinMLConfidence  float64 `json:"minMlConfidence"`
	NewsBlockMinutes int     `json:"newsBlockMinutes"`
}

type analysisRequest struct {
	Symbol    string                     `json:"symbol"`
	Timeframe string                     `json:"timeframe"`
	Candles   map[string][]models.Candle `json:"candles"`
	Context   struct {
		News           []newsItem         `json:"news"`
		DXY            float64            `json:"dxy"`
		DXYChangePct   float64            `json:"dxyChangePct"`
		US10Y          float64            `json:"us10y"`
		US10YChangePct float64            `json:"us10yChangePct"`
		Sentiment      float64            `json:"sentiment"`
		Thresholds     analysisThresholds `json:"thresholds"`
	} `json:"context"`
}

type analysisResponse struct {
	Signal    *models.Signal        `json:"signal"`
	NoTrade   *models.NoTrade       `json:"noTrade"`
	Breakdown []models.ConceptScore `json:"breakdown"`
	ML        models.MLResult       `json:"ml"`
	Action          string          `json:"action"`
	ActionConfidence float64        `json:"actionConfidence"`
	LatencyMs float64               `json:"latencyMs"`
}

// Analyze performs one closed-candle analysis cycle. It returns an error only
// for transport/decode failures; threshold rejections become NoTrade records.
func (e *Engine) Analyze(ctx context.Context, c models.Candle) error {
	started := time.Now()
	req := e.buildRequest(ctx, c)
	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("engine: marshal request: %w", err)
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost,
		e.cfg.ServerURL()+"/analyze", bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("engine: POST /analyze: %w", err)
	}
	defer resp.Body.Close()
	metrics.AnalysisLatencyMS.Observe(float64(time.Since(started).Milliseconds()))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("engine: AI service HTTP %s", resp.Status)
	}
	var result analysisResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return fmt.Errorf("engine: decode AI response: %w", err)
	}
	normalizeResponse(&result)
	if err := e.handleResult(ctx, c, result); err != nil {
		return err
	}
	e.markAnalyzed(c.Timeframe, c.Time)
	slog.Debug("analysis complete", "timeframe", c.Timeframe, "time", c.Time,
		"ms", time.Since(started).Milliseconds(), "latencyMs", result.LatencyMs)
	return nil
}

func (e *Engine) buildRequest(ctx context.Context, c models.Candle) analysisRequest {
	var req analysisRequest
	req.Symbol = c.Symbol
	if req.Symbol == "" {
		req.Symbol = e.cfg.Symbol
	}
	req.Timeframe = c.Timeframe
	req.Candles = make(map[string][]models.Candle, len(e.cfg.Timeframes))
	for _, tf := range e.cfg.Timeframes {
		list := e.candles.Recent(tf, 200)
		if len(list) == 0 && e.store != nil {
			if fetched, err := e.store.GetCandles(ctx, req.Symbol, tf, 200); err == nil {
				list = fetched
			} else {
				slog.Warn("candle fallback failed", "timeframe", tf, "error", err)
			}
		}
		if list == nil {
			list = []models.Candle{}
		}
		req.Candles[tf] = list
	}
	// Always include the just-closed candle in its own series.
	if _, ok := req.Candles[c.Timeframe]; !ok || len(req.Candles[c.Timeframe]) == 0 {
		req.Candles[c.Timeframe] = []models.Candle{c}
	}
	mc := e.ctxCache.Market()
	if (mc.UpdatedAt.IsZero() || time.Since(mc.UpdatedAt) > 10*time.Minute) && e.publisher != nil {
		if getter, ok := e.publisher.(interface {
			GetJSON(context.Context, string, any) error
		}); ok {
			var cached MarketContext
			if getter.GetJSON(ctx, cache.ContextKey, &cached) == nil {
				e.ctxCache.SetMarket(cached)
				mc = cached
			}
		}
	}
	req.Context.DXY = mc.DXY
	req.Context.DXYChangePct = mc.DXYChangePct
	req.Context.US10Y = mc.US10Y
	req.Context.US10YChangePct = mc.US10YChangePct
	req.Context.Sentiment = mc.Sentiment
	req.Context.Thresholds = analysisThresholds{
		MinConfluence:    e.cfg.SignalMinConfluence,
		MinMLConfidence:  e.cfg.SignalMinMLConfidence,
		NewsBlockMinutes: e.cfg.NewsBlockMinutes,
	}
	req.Context.News = e.newsAround(ctx, c.Time)
	return req
}

func (e *Engine) newsAround(ctx context.Context, candleTime int64) []newsItem {
	events := e.ctxCache.News()
	if events == nil {
		if e.store == nil {
			return []newsItem{}
		}
		all, err := e.store.ListEvents(ctx, 200)
		if err != nil {
			slog.Warn("economic calendar lookup failed", "error", err)
			return []newsItem{}
		}
		e.ctxCache.SetNews(all, 30*time.Second)
		events = all
	}
	warnWindow := int64(e.cfg.NewsWarnMinutes) * 60
	out := make([]newsItem, 0)
	for _, ev := range events {
		if ev.Impact != "high" && ev.Impact != "medium" {
			continue
		}
		if abs64(ev.Time-candleTime) > warnWindow {
			continue
		}
		out = append(out, newsItem{
			Time: ev.Time, Currency: ev.Currency, Impact: ev.Impact, Title: ev.Title,
		})
	}
	return out
}

func normalizeResponse(r *analysisResponse) {
	if r.Breakdown == nil {
		r.Breakdown = []models.ConceptScore{}
	}
	for i := range r.Breakdown {
		r.Breakdown[i].Score = clamp(r.Breakdown[i].Score, -100, 100)
	}
	r.ML.Buy = clamp(r.ML.Buy, 0, 100)
	r.ML.Sell = clamp(r.ML.Sell, 0, 100)
	r.ML.NoTrade = clamp(r.ML.NoTrade, 0, 100)
}

func mlGateApplies(modelVersion string) bool {
	return !strings.Contains(strings.ToLower(modelVersion), "rules-only")
}

func (e *Engine) sessionBlocked(s models.Signal) string {
	if e.cfg.SessionFilter == "" || e.cfg.SessionFilter == "none" {
		return ""
	}
	hour := time.Unix(s.Time, 0).UTC().Hour()
	allowed := false
	switch e.cfg.SessionFilter {
	case "london":
		allowed = hour >= 7 && hour < 12
	case "new_york":
		allowed = hour >= 12 && hour < 20
	case "asian":
		allowed = hour >= 0 && hour < 7
	case "london_new_york_asian":
		allowed = (hour >= 7 && hour < 12) || (hour >= 12 && hour < 20) || (hour >= 0 && hour < 7)
	}
	if !allowed {
		return fmt.Sprintf("Signal outside allowed session filter (%s)", e.cfg.SessionFilter)
	}
	return ""
}

// trackRecommendation records the single-source-of-truth stance AFTER gates
// evaluate. Rejected setups always record Action="HOLD" (MeetsThresholds=false).
func (e *Engine) trackRecommendation(c models.Candle, r analysisResponse, approved *models.Signal, rejectReasons []string) {
	symbol := c.Symbol
	if symbol == "" {
		symbol = e.cfg.Symbol
	}
	action := "HOLD"
	var confidence, confluenceVal, mlConf float64
	meets := false
	reason := "Waiting for setup that meets thresholds"
	if approved != nil {
		action = strings.ToUpper(approved.Direction)
		confluenceVal = approved.Confluence
		mlConf = approved.ML.Buy
		if action == "SELL" {
			mlConf = approved.ML.Sell
		}
		confidence = math.Max(approved.Confidence, mlConf)
		meets = true
		if len(approved.Reasons) > 0 {
			reason = approved.Reasons[0]
		} else {
			reason = "All signal gates passed"
		}
	} else {
		if r.NoTrade != nil {
			confluenceVal = r.NoTrade.Confluence
			mlConf = r.NoTrade.MLConfidence
		} else {
			mlConf = math.Max(r.ML.Buy, r.ML.Sell)
		}
		confidence = clamp(math.Max(r.ML.NoTrade, math.Max(r.ML.Buy, r.ML.Sell)), 0, 100)
		if len(rejectReasons) > 0 {
			reason = rejectReasons[0]
		} else if r.NoTrade != nil && len(r.NoTrade.Reasons) > 0 {
			reason = r.NoTrade.Reasons[0]
		}
	}
	e.setRecommendation(Recommendation{
		Symbol: symbol, Timeframe: c.Timeframe, Action: action,
		Confidence:      clamp(confidence, 0, 100),
		Confluence:      clamp(confluenceVal, -100, 100),
		MLConfidence:    clamp(mlConf, 0, 100),
		MinConfluence:   e.cfg.SignalMinConfluence,
		MinMLConfidence: e.cfg.SignalMinMLConfidence,
		MeetsThresholds: meets,
		Buy:             clamp(r.ML.Buy, 0, 100),
		Sell:            clamp(r.ML.Sell, 0, 100),
		Hold:            clamp(r.ML.NoTrade, 0, 100),
		Reason:          reason,
	})
}

func (e *Engine) handleResult(ctx context.Context, c models.Candle, r analysisResponse) error {
	newsBlock := e.blockingNews(c.Time)
	if r.Signal != nil {
		s := *r.Signal
		s = e.fillSignal(s, c, r)
		mlConfidence := s.ML.Buy
		if s.Direction == "SELL" {
			mlConfidence = s.ML.Sell
		}
		reasons := []string{}
		if s.Status == models.StatusRejected {
			reasons = append(reasons, s.WhyNot...)
		}
		if newsBlock != "" {
			reasons = append(reasons, newsBlock)
		}
		if math.Abs(s.Confluence) < e.cfg.SignalMinConfluence {
			reasons = append(reasons, fmt.Sprintf("Confluence score: current %.1f%% | required >= %.1f%%", math.Abs(s.Confluence), e.cfg.SignalMinConfluence))
		}
		if cooldown := e.cooldownBlocked(s); cooldown != "" {
			reasons = append(reasons, cooldown)
		}
		if mlGateApplies(s.ML.ModelVersion) && mlConfidence < e.cfg.SignalMinMLConfidence {
			reasons = append(reasons, fmt.Sprintf("ML confidence: current %.1f%% | required >= %.1f%%", mlConfidence, e.cfg.SignalMinMLConfidence))
		}
		if err := s.Validate(); err != nil {
			reasons = append(reasons, "Invalid signal levels: "+err.Error())
		}
		sessionBlock := e.sessionBlocked(s)
		if sessionBlock != "" {
			reasons = append(reasons, sessionBlock)
		}
		targetLevel := e.cfg.SignalConfluenceLevel
		if targetLevel == "" {
			targetLevel = "STRONG"
		}
		effectiveML := mlConfidence
		if !mlGateApplies(s.ML.ModelVersion) {
			effectiveML = 100
		}
		signalLvl := signalLevel(s.Confluence, effectiveML, targetLevel)
		if len(reasons) == 0 && signalLvl == "" {
			reasons = append(reasons, fmt.Sprintf("Signal level: current below %s | required Confluence >= %.0f%% & ML >= %.0f%%", targetLevel, e.cfg.SignalMinConfluence, e.cfg.SignalMinMLConfidence))
		}
		if len(reasons) == 0 {
			s.SignalLevel = signalLvl
			// Use deterministic IDs for live AI signals so catch-up/retries never duplicate rows.
			if s.ID == "" || (!strings.HasPrefix(s.ID, "trend-") && !strings.HasPrefix(s.ID, "bt-")) {
				s.ID = fmt.Sprintf("%s-%s-%s-%d-%s", strings.ToLower(signalLvl), s.Symbol, s.Timeframe, s.Time, s.Direction)
			}
			e.trackRecommendation(c, r, &s, nil)
			return e.publishSignal(ctx, s)
		}
		s.SignalLevel = signalLvl
		e.trackRecommendation(c, r, nil, reasons)
		return e.publishNoTrade(ctx, c, r, reasons)
	}
	n := models.NoTrade{}
	if r.NoTrade != nil {
		n = *r.NoTrade
	}
	reasons := e.noTradeReasons(c, r, newsBlock, n.Reasons)
	e.trackRecommendation(c, r, nil, reasons)
	return e.publishNoTrade(ctx, c, r, reasons)
}

func signalLevel(confluence float64, mlConfidence float64, level string) string {
	switch level {
	case "STRONG":
		if mlConfidence >= 65 && math.Abs(confluence) >= 70 {
			return "STRONG"
		}
	case "MEDIUM":
		if mlConfidence >= 50 && math.Abs(confluence) >= 50 {
			return "MEDIUM"
		}
	case "EARLY":
		if mlConfidence >= 40 && math.Abs(confluence) >= 35 {
			return "EARLY"
		}
		// Cold-start fallback: ML confidence is 0 (no trained model),
		// but confluence suggests a trend. Rate as EARLY since ML agreement is unknown.
		if mlConfidence == 0 && math.Abs(confluence) >= 35 {
			return "EARLY"
		}
	case "WATCH":
		if mlConfidence >= 30 && math.Abs(confluence) >= 30 {
			return "WATCH"
		}
	}
	return ""
}

func (e *Engine) fillSignal(s models.Signal, c models.Candle, r analysisResponse) models.Signal {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.Symbol == "" {
		s.Symbol = c.Symbol
	}
	if s.Timeframe == "" {
		s.Timeframe = c.Timeframe
	}
	if s.Time == 0 {
		s.Time = c.Time
	}
	if s.Session == "" {
		s.Session = sessionForTime(s.Time)
	}
	if s.Reasons == nil {
		s.Reasons = []string{}
	}
	if s.WhyNot == nil {
		s.WhyNot = []string{}
	}
	if len(s.Breakdown) == 0 {
		s.Breakdown = r.Breakdown
	}
	if s.ML == (models.MLResult{}) {
		s.ML = r.ML
	}
	// Validate RR >= 1:2; if not, recalculate from entry/SL/TP and reject if still insufficient
	if s.RR <= 0 {
		risk := math.Abs(s.Entry - s.SL)
		if risk > 0 {
			s.RR = round2(math.Abs(s.TP1-s.Entry) / risk)
		}
	}
	if s.RR > 0 && s.RR < 1.0 {
		reasons := fmt.Sprintf("TP1 R:R: current %.2f | required >= 1.00 (Entry %.2f, SL %.2f, TP1 %.2f)", s.RR, s.Entry, s.SL, s.TP1)
		s.WhyNot = append(s.WhyNot, reasons)
		s.Status = models.StatusRejected
	} else if s.RR <= 0 {
		s.WhyNot = append(s.WhyNot, "TP1 R:R: current 0.00 | required >= 1.00")
		s.Status = models.StatusRejected
	}
	if s.Status == models.StatusRejected {
		s.Confidence = clamp(s.Confidence, 0, 100)
		s.Confluence = clamp(s.Confluence, -100, 100)
		return s
	}
	// If entry is far from current candle close (>0.15% / ~50 pips), mark Pending until price reaches entry.
	entryDistance := math.Abs(s.Entry - c.Close)
	pendingThreshold := c.Close * 0.0015
	if pendingThreshold > 0 && entryDistance > pendingThreshold {
		s.WhyNot = append(s.WhyNot, fmt.Sprintf("Pending entry: price %.2f waiting for entry %.2f", c.Close, s.Entry))
		s.Status = models.StatusPending
		s.OutcomePips = 0
		s.Confluence = clamp(s.Confluence, -100, 100)
		s.Confidence = clamp(s.Confidence, 0, 100)
		s.SignalLevel = signalLevel(s.Confluence, s.ML.Confidence(), e.cfg.SignalConfluenceLevel)
		return s
	}
	s.Confidence = clamp(s.Confidence, 0, 100)
	s.Confluence = clamp(s.Confluence, -100, 100)
	s.SignalLevel = signalLevel(s.Confluence, s.ML.Confidence(), e.cfg.SignalConfluenceLevel)
	s.Status = models.StatusOpen
	s.OutcomePips = 0
	return s
}

func (e *Engine) noTradeReasons(c models.Candle, r analysisResponse, newsBlock string, upstream []string) []string {
	out := make([]string, 0, len(upstream)+4)
	out = append(out, upstream...)
	if newsBlock != "" {
		out = append(out, newsBlock)
	}
	mlConfidence := math.Max(r.ML.Buy, r.ML.Sell)
	if r.Signal != nil {
		mlConfidence = r.ML.Buy
		if r.Signal.Direction == "SELL" {
			mlConfidence = r.ML.Sell
		}
	}
	if mlGateApplies(r.ML.ModelVersion) && mlConfidence < e.cfg.SignalMinMLConfidence {
		out = append(out, fmt.Sprintf("ML confidence: current %.1f%% | required >= %.1f%%", mlConfidence, e.cfg.SignalMinMLConfidence))
	}
	if r.NoTrade != nil && math.Abs(r.NoTrade.Confluence) < e.cfg.SignalMinConfluence {
		out = append(out, fmt.Sprintf("Confluence score: current %.1f%% | required >= %.1f%%", math.Abs(r.NoTrade.Confluence), e.cfg.SignalMinConfluence))
	}
	if len(out) == 0 {
		out = append(out, fmt.Sprintf("Confluence score: below required %.1f%%", e.cfg.SignalMinConfluence))
	}
	return out
}

func (e *Engine) blockingNews(candleTime int64) string {
	for _, ev := range e.ctxCache.News() {
		if !stringsEqualFold(ev.Impact, "high") {
			continue
		}
		if abs64(ev.Time-candleTime) <= int64(e.cfg.NewsBlockMinutes)*60 {
			return fmt.Sprintf("High-impact news within %d min: %s", e.cfg.NewsBlockMinutes, ev.Title)
		}
	}
	return ""
}

func (e *Engine) cooldownBlocked(s models.Signal) string {
	if e.cfg.SignalCooldownMinutes <= 0 {
		return ""
	}
	key := strings.ToUpper(s.Symbol + ":" + s.Direction)
	e.signalMu.Lock()
	last := e.lastSignal[key]
	e.signalMu.Unlock()
	if last.IsZero() {
		return ""
	}
	elapsed := time.Since(last)
	if elapsed < time.Duration(e.cfg.SignalCooldownMinutes)*time.Minute {
		return fmt.Sprintf("Signal cooldown: last %s %s was %s ago",
			s.Direction, s.Symbol, elapsed.Round(time.Second))
	}
	return ""
}

func (e *Engine) publishSignal(ctx context.Context, s models.Signal) error {
	if e.cfg.SignalCooldownMinutes > 0 {
		e.signalMu.Lock()
		e.lastSignal[strings.ToUpper(s.Symbol+":"+s.Direction)] = time.Now()
		e.signalMu.Unlock()
	}
	if e.store != nil {
		if err := e.store.InsertSignal(ctx, s); err != nil {
			return fmt.Errorf("engine: persist signal: %w", err)
		}
	}
	if e.hub != nil {
		e.hub.Broadcast(models.WSMessage{Type: "signal", Data: s, TS: time.Now().UnixMilli()})
	}
	if e.publisher != nil {
		if err := e.publisher.Publish(ctx, cache.ChannelSignals, s); err != nil {
			slog.Warn("signal publish failed", "error", err)
		}
		if err := e.publisher.XAddSignal(ctx, s); err != nil {
			slog.Warn("signal stream append failed", "error", err)
		}
	}
	if e.alerter != nil {
		e.alerter.Dispatch(ctx, s)
	}
	if e.tracker != nil {
		e.tracker.Add(s)
	}
	metrics.SignalsTotal.WithLabelValues(s.Direction).Inc()
	e.recordScore(s.IsBuy(), s.Confidence)
	return nil
}

// SendTestSignal generates a test BUY and SELL signal for admin verification.
// This is not a live signal - it is marked with WhyNot="Test signal for admin verification"
// and will appear in the signal feed and chart for testing purposes.
func (e *Engine) SendTestSignal(ctx context.Context, direction string, entryPrice float64) error {
	var dir string
	switch strings.ToUpper(strings.TrimSpace(direction)) {
	case "BUY":
		dir = "BUY"
	case "SELL":
		dir = "SELL"
	default:
		return fmt.Errorf("invalid direction: %s", direction)
	}
	if entryPrice <= 0 {
		return fmt.Errorf("invalid entry price: %f", entryPrice)
	}

	sl := entryPrice - 10 // 10 point SL for test
	tp1 := entryPrice + 20
	tp2 := entryPrice + 30
	tp3 := entryPrice + 40
	confluence := 80.0
	ml := models.MLResult{Buy: 80, Sell: 20, NoTrade: 0}
	if dir == "SELL" {
		sl = entryPrice + 10
		tp1 = entryPrice - 20
		tp2 = entryPrice - 30
		tp3 = entryPrice - 40
		confluence = -80.0
		ml = models.MLResult{Buy: 20, Sell: 80, NoTrade: 0}
	}

	s := models.Signal{
		ID:          uuid.NewString(),
		Symbol:      "XAUUSD",
		Direction:   dir,
		Timeframe:   "M15",
		Time:        time.Now().Unix(),
		Entry:       entryPrice,
		SL:          sl,
		TP1:         tp1,
		TP2:         tp2,
		TP3:         tp3,
		RR:          2.0,
		Confidence:  80,
		Confluence:  confluence,
		ML:          ml,
		Status:      models.StatusOpen,
		SignalLevel: "STRONG",
		Reasons:     []string{},
		WhyNot:      []string{"Test signal for admin verification"},
	}
	if err := s.Validate(); err != nil {
		return fmt.Errorf("engine: invalid test signal: %w", err)
	}

	if e.store != nil {
		if err := e.store.InsertSignal(ctx, s); err != nil {
			return fmt.Errorf("engine: persist test signal: %w", err)
		}
	}
	if e.publisher != nil {
		if err := e.publisher.Publish(ctx, cache.ChannelSignals, s); err != nil {
			slog.Warn("test signal publish failed", "error", err)
		}
		if err := e.publisher.XAddSignal(ctx, s); err != nil {
			slog.Warn("test signal stream append failed", "error", err)
		}
	}
	if e.hub != nil {
		e.hub.Broadcast(models.WSMessage{Type: "signal", Data: s, TS: time.Now().UnixMilli()})
	}
	if e.alerter != nil {
		e.alerter.Dispatch(ctx, s)
	}
	if e.tracker != nil {
		e.tracker.Add(s)
	}
	metrics.SignalsTotal.WithLabelValues(dir).Inc()
	e.recordScore(dir == "BUY", s.Confidence)
	return nil
}

func (e *Engine) publishNoTrade(ctx context.Context, c models.Candle, r analysisResponse, reasons []string) error {
	n := models.NoTrade{
		Timeframe: c.Timeframe, Symbol: c.Symbol, Time: c.Time,
		Confluence: r.BreakdownConfluence(), MLConfidence: math.Max(r.ML.Buy, r.ML.Sell),
		Reasons: reasons, Breakdown: r.Breakdown,
	}
	if r.NoTrade != nil {
		if r.NoTrade.ID != "" {
			n.ID = r.NoTrade.ID
		}
		if r.NoTrade.Symbol != "" {
			n.Symbol = r.NoTrade.Symbol
		}
		if r.NoTrade.Time != 0 {
			n.Time = r.NoTrade.Time
		}
		if r.NoTrade.Confluence != 0 {
			n.Confluence = r.NoTrade.Confluence
		}
		if r.NoTrade.MLConfidence > 0 {
			n.MLConfidence = r.NoTrade.MLConfidence
		}
		if len(r.NoTrade.Breakdown) > 0 {
			n.Breakdown = r.NoTrade.Breakdown
		}
	}
	if n.ID == "" {
		n.ID = uuid.NewString()
	}
	if n.Reasons == nil {
		n.Reasons = []string{}
	}
	if n.Breakdown == nil {
		n.Breakdown = []models.ConceptScore{}
	}
	if e.store != nil {
		if err := e.store.InsertNoTrade(ctx, n); err != nil {
			return fmt.Errorf("engine: persist no-trade: %w", err)
		}
	}
	if e.publisher != nil {
		if err := e.publisher.Publish(ctx, cache.ChannelNoTrade, n); err != nil {
			slog.Warn("no-trade publish failed", "error", err)
		}
	}
	if e.hub != nil {
		e.hub.Broadcast(models.WSMessage{Type: "noTrade", Data: n, TS: time.Now().UnixMilli()})
	}
	return nil
}

// BreakdownConfluence returns the average positive concept score as an
// approximate confluence when the AI service omits an explicit value.
func (r analysisResponse) BreakdownConfluence() float64 {
	if len(r.Breakdown) == 0 {
		return 0
	}
	var sum float64
	count := 0
	for _, b := range r.Breakdown {
		if b.Score > 0 {
			sum += b.Score
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return round2(sum / float64(count))
}

func sessionForTime(unixSec int64) string {
	hour := time.Unix(unixSec, 0).UTC().Hour()
	switch {
	case hour >= 12 && hour < 16:
		return "LONDON_NY_OVERLAP"
	case hour >= 7 && hour < 12:
		return "LONDON"
	case hour >= 16 && hour < 21:
		return "NEW_YORK"
	default:
		return "ASIA"
	}
}

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func stringsEqualFold(a, b string) bool { return strings.EqualFold(a, b) }
