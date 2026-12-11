package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/xau-signals/go-backend/internal/models"
)

// TwelveData streams price quotes and backfills candles via the REST
// /time_series endpoint. Single prices are converted into bids/asks. If the
// WebSocket subscription fails, REST polling keeps ticks flowing.
type TwelveData struct {
	creds   Credentials
	stream  *streamer
	limiter *tdRateLimiter

	ctx    context.Context
	cancel context.CancelFunc

	historyMu    sync.Mutex
	historyCache map[string]historyCacheEntry

	restMu     sync.Mutex
	restCancel context.CancelFunc
	restActive bool
}

type historyCacheEntry struct {
	candles   []models.Candle
	expiresAt time.Time
}

func newTwelveData(c Credentials) *TwelveData {
	t := &TwelveData{
		creds: c, limiter: twelveRESTRateLimit,
		historyCache: make(map[string]historyCacheEntry),
	}
	streamURL := fmt.Sprintf("wss://ws.twelvedata.com/v1/quotes/price?apikey=%s", url.QueryEscape(c.TwelveDataAPIKey))
	symbol := twelveSymbol(c.Symbol)
	subscribe := func(conn *websocketConn) error {
		return conn.WriteJSON(map[string]any{
			"action": "subscribe",
			"params": map[string]any{"symbols": symbol},
		})
	}
	t.stream = newStreamer("twelvedata", streamURL, nil, subscribe, t.parse)
	t.stream.onFrame = t.inspectFrame
	t.stream.onFailure = func(err error) { t.activateREST(err.Error()) }
	return t
}

// websocketConn is an alias keeping subscribe signatures readable.
type websocketConn = websocket.Conn

func twelveSymbol(symbol string) string {
	s := strings.TrimSpace(symbol)
	if strings.Contains(s, "/") || s == "" {
		return s
	}
	if len(s) == 6 {
		return s[:3] + "/" + s[3:]
	}
	return s
}

func (t *TwelveData) parse(raw []byte) ([]models.Tick, bool) {
	var m struct {
		Event     string `json:"event"`
		Symbol    string `json:"symbol"`
		Price     any    `json:"price"`
		Bid       any    `json:"bid"`
		Ask       any    `json:"ask"`
		Timestamp any    `json:"timestamp"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, true
	}
	if !strings.EqualFold(m.Event, "price") {
		return nil, true
	}
	price, ok := asFloat64(m.Price)
	if !ok {
		price, ok = asFloat64(m.Bid)
		if ask, askOK := asFloat64(m.Ask); ok && askOK {
			price = (price + ask) / 2
		}
	}
	if !ok {
		return nil, true
	}
	symbol := m.Symbol
	if symbol == "" {
		symbol = t.creds.Symbol
	}
	tick, ok := spreadQuote(symbol, float64(millisecondsFromAny(m.Timestamp)), price)
	if ok {
		if bid, bidOK := asFloat64(m.Bid); bidOK {
			if ask, askOK := asFloat64(m.Ask); askOK && bid > 0 && ask >= bid {
				tick.Bid, tick.Ask = bid, ask
			}
		}
		t.deactivateREST()
	}
	return []models.Tick{tick}, !ok
}

// inspectFrame detects rejected WebSocket subscriptions and successful price
// frames, so REST polling can start and stop without waiting for staleness.
func (t *TwelveData) inspectFrame(raw []byte) {
	var m struct {
		Event   string `json:"event"`
		Status  string `json:"status"`
		Message string `json:"message"`
		Fails   []any  `json:"fails"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	event := strings.ToLower(m.Event)
	if event == "" || (!strings.Contains(event, "status") && event != "error") {
		return
	}
	if strings.EqualFold(m.Status, "ok") && len(m.Fails) == 0 {
		return
	}
	reason := strings.ToLower(m.Status)
	if reason == "" {
		reason = event
	}
	if msg := strings.TrimSpace(m.Message); msg != "" {
		reason += ": " + msg
	}
	t.creds.reportIssue(issueForProviderError(errors.New(reason)))
	t.activateREST(reason)
}

const tdRESTPollInterval = 8 * time.Second

const (
	twelveDataRESTBase = "https://api.twelvedata.com"
	tdHistoryCacheTTL  = time.Minute
)

// activateREST starts a rate-limited price poller. Repeated calls are no-ops
// while the poller is running.
func (t *TwelveData) activateREST(reason string) {
	t.restMu.Lock()
	if t.restActive || t.ctx == nil || t.ctx.Err() != nil {
		t.restMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(t.ctx)
	t.restActive = true
	t.restCancel = cancel
	t.restMu.Unlock()

	slog.Warn("twelvedata websocket unavailable; switching to REST polling",
		"reason", reason, "interval_seconds", int(tdRESTPollInterval.Seconds()))
	go t.pollREST(ctx)
}

func (t *TwelveData) deactivateREST() {
	t.restMu.Lock()
	if !t.restActive {
		t.restMu.Unlock()
		return
	}
	t.restActive = false
	cancel := t.restCancel
	t.restCancel = nil
	t.restMu.Unlock()
	if cancel != nil {
		cancel()
	}
	slog.Info("twelvedata websocket recovered; stopped REST polling")
}

func (t *TwelveData) pollREST(ctx context.Context) {
	ticker := time.NewTicker(tdRESTPollInterval)
	defer ticker.Stop()
	for {
		if err := t.pollQuote(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("twelvedata REST poll failed", "error", err)
			t.creds.reportIssue(issueForProviderError(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (t *TwelveData) pollQuote(ctx context.Context) error {
	if err := t.limiter.wait(ctx); err != nil {
		return err
	}
	symbol := twelveSymbol(t.creds.Symbol)
	if symbol == "" {
		symbol = "XAU/USD"
	}
	q := url.Values{}
	q.Set("symbol", symbol)
	q.Set("apikey", t.creds.TwelveDataAPIKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		twelveDataRESTBase+"/price?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	var body struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Price   any    `json:"price"`
	}
	if err := doJSON(ctx, req, &body); err != nil {
		return err
	}
	price, priceOK := asFloat64(body.Price)
	if !priceOK {
		if body.Message != "" {
			return fmt.Errorf("twelvedata price: %s", body.Message)
		}
		return errors.New("twelvedata price has no usable price")
	}
	if !strings.EqualFold(body.Status, "ok") && body.Message != "" {
		return fmt.Errorf("twelvedata price: %s", body.Message)
	}
	tick, ok := spreadQuote(symbol, float64(time.Now().UnixMilli()), price)
	if !ok {
		return errors.New("twelvedata price returned a non-positive price")
	}
	if !t.stream.emit(tick) {
		return t.stream.ctx.Err()
	}
	t.creds.reportIssue("")
	return nil
}

// tdRateLimiter caps Twelve Data REST usage to the free tier: no more than 8
// requests in any rolling 60-second window and 800 per UTC day. A sliding
// window (rather than a token bucket) is required because the API counter is
// rolling: a fast burst must not be followed by another burst after 7.5 s.
// It is shared by backfill and polling.
type tdRateLimiter struct {
	mu        sync.Mutex
	now       func() time.Time
	hits      []time.Time
	dayStart  time.Time
	dayUsed   int
	perMinute int
	perDay    int
}

var twelveRESTRateLimit = newTDRateLimiter(8, 800)

func newTDRateLimiter(perMinute, perDay int) *tdRateLimiter {
	return newTDRateLimiterAt(perMinute, perDay, time.Now)
}

// newTDRateLimiterAt allows tests to drive the bucket with a fake clock.
func newTDRateLimiterAt(perMinute, perDay int, now func() time.Time) *tdRateLimiter {
	if perMinute <= 0 {
		perMinute = 8
	}
	if perDay <= 0 {
		perDay = 800
	}
	if now == nil {
		now = time.Now
	}
	start := now().UTC()
	return &tdRateLimiter{
		now:       now,
		dayStart:  start.Truncate(24 * time.Hour),
		perMinute: perMinute, perDay: perDay,
	}
}

// allow records a request at time at. It reports whether the request is
// permitted, when the oldest request in the window expires, and a daily-budget
// error once the UTC-day quota is spent.
func (l *tdRateLimiter) allow(at time.Time) (bool, time.Time, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	at = at.UTC()
	if day := at.Truncate(24 * time.Hour); !day.Equal(l.dayStart) {
		l.dayStart = day
		l.dayUsed = 0
	}
	if l.dayUsed >= l.perDay {
		return false, time.Time{}, errors.New("twelvedata free-tier daily request limit reached")
	}
	cutoff := at.Add(-time.Minute)
	keep := 0
	for keep < len(l.hits) && !l.hits[keep].After(cutoff) {
		keep++
	}
	if keep > 0 {
		l.hits = append([]time.Time(nil), l.hits[keep:]...)
	}
	if len(l.hits) >= l.perMinute {
		return false, l.hits[0].Add(time.Minute), nil
	}
	l.hits = append(l.hits, at)
	l.dayUsed++
	return true, time.Time{}, nil
}

func (l *tdRateLimiter) wait(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, next, err := l.allow(l.now())
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		waitFor := time.Until(next)
		if waitFor < 0 {
			waitFor = 0
		}
		timer := time.NewTimer(waitFor)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (t *TwelveData) Name() string { return "twelvedata" }

func (t *TwelveData) Connect(ctx context.Context) error {
	if t.ctx == nil {
		t.ctx, t.cancel = context.WithCancel(ctx)
	}
	if t.creds.TwelveDataAPIKey == "" {
		slog.Warn("twelvedata feed disabled: TWELVEDATA_API_KEY is not configured")
		t.creds.reportIssue("No data: TWELVEDATA_API_KEY missing")
		return nil
	}
	if err := t.stream.connect(); err != nil {
		return err
	}
	// A WebSocket can connect successfully but remain silent when the provider
	// plan does not permit streaming. Poll until a valid stream tick arrives.
	t.activateREST("waiting for WebSocket price")
	return nil
}

func (t *TwelveData) Subscribe(symbols []string) (<-chan models.Tick, error) {
	return t.stream.subscribeTicks()
}

func (t *TwelveData) Close() error {
	t.deactivateREST()
	if t.cancel != nil {
		t.cancel()
	}
	return t.stream.close()
}

// Backfill loads and caches the latest 500 candles for one timeframe.
func (t *TwelveData) Backfill(ctx context.Context, symbol, timeframe string, days int) ([]models.Candle, error) {
	interval, ok := twelveInterval(timeframe)
	if !ok {
		return nil, fmt.Errorf("twelvedata: unsupported timeframe %q", timeframe)
	}
	if t.creds.TwelveDataAPIKey == "" {
		return nil, errors.New("twelvedata backfill requires TWELVEDATA_API_KEY")
	}
	if symbol == "" {
		symbol = t.creds.Symbol
	}
	cacheKey := strings.ToUpper(symbol) + ":" + strings.ToUpper(timeframe)
	t.historyMu.Lock()
	defer t.historyMu.Unlock()
	if cached, exists := t.historyCache[cacheKey]; exists && time.Now().Before(cached.expiresAt) {
		return append([]models.Candle(nil), cached.candles...), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := t.limiter.wait(ctx); err != nil {
		return nil, fmt.Errorf("twelvedata backfill: %w", err)
	}
	q := url.Values{}
	q.Set("symbol", twelveSymbol(symbol))
	q.Set("interval", interval)
	q.Set("outputsize", "500")
	q.Set("apikey", t.creds.TwelveDataAPIKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		twelveDataRESTBase+"/time_series?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var body struct {
		Status  string            `json:"status"`
		Message string            `json:"message"`
		Values  []twelveDataValue `json:"values"`
	}
	if err := doJSON(ctx, req, &body); err != nil {
		return nil, fmt.Errorf("twelvedata backfill: %w", err)
	}
	if !strings.EqualFold(body.Status, "ok") && len(body.Values) == 0 {
		if body.Message != "" {
			return nil, fmt.Errorf("twelvedata backfill: %s", body.Message)
		}
		return nil, errors.New("twelvedata backfill returned no values")
	}
	out := parseTwelveDataCandles(body.Values, symbol, timeframe)
	t.historyCache[cacheKey] = historyCacheEntry{
		candles:   append([]models.Candle(nil), out...),
		expiresAt: time.Now().Add(tdHistoryCacheTTL),
	}
	return out, nil
}

type twelveDataValue struct {
	Datetime any `json:"datetime"`
	Time     any `json:"time"`
	Open     any `json:"open"`
	High     any `json:"high"`
	Low      any `json:"low"`
	Close    any `json:"close"`
	Volume   any `json:"volume"`
}

func parseTwelveDataCandles(values []twelveDataValue, symbol, timeframe string) []models.Candle {
	out := make([]models.Candle, 0, len(values))
	for _, v := range values {
		ts := int64(0)
		if n, ok := asFloat64(v.Time); ok {
			ts = millisecondsFromAny(n) / 1000
		}
		if ts == 0 {
			if s, ok := v.Datetime.(string); ok {
				ts = parseDatetime(s)
			}
		}
		if ts == 0 {
			continue
		}
		o, e1 := asFloat64(v.Open)
		h, e2 := asFloat64(v.High)
		l, e3 := asFloat64(v.Low)
		c, e4 := asFloat64(v.Close)
		vol, _ := asFloat64(v.Volume)
		if e1 && e2 && e3 && e4 {
			out = append(out, models.Candle{
				Symbol: symbol, Timeframe: timeframe, Time: ts,
				Open: o, High: h, Low: l, Close: c, Volume: vol, Closed: true,
			})
		}
	}
	out = dedupeCandles(out)
	if len(out) > 500 {
		out = out[len(out)-500:]
	}
	return out
}

func issueForProviderError(err error) string {
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "401"), strings.Contains(message, "403"),
		strings.Contains(message, "apikey"), strings.Contains(message, "api key"):
		return "No data: API key missing or invalid"
	case strings.Contains(message, "429"), strings.Contains(message, "rate limit"):
		return "No data: provider rate limit reached"
	case strings.Contains(message, "timeout"), strings.Contains(message, "deadline"):
		return "No data: provider request timed out"
	default:
		return "No data: provider request failed"
	}
}

func twelveInterval(tf string) (string, bool) {
	switch strings.ToUpper(tf) {
	case models.TFM1:
		return "1min", true
	case models.TFM5:
		return "5min", true
	case models.TFM15:
		return "15min", true
	case models.TFM30:
		return "30min", true
	case models.TFH1:
		return "1h", true
	case models.TFH4:
		return "4h", true
	case models.TFD1:
		return "1day", true
	default:
		return "", false
	}
}
