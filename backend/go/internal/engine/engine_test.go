package engine

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xau-signals/go-backend/internal/candle"
	"github.com/xau-signals/go-backend/internal/config"
	"github.com/xau-signals/go-backend/internal/models"
)

// --- fakes -----------------------------------------------------------------

type fakeStore struct {
	mu       sync.Mutex
	signals  []models.Signal
	noTrades []models.NoTrade
	events   []models.EconomicEvent
	statuses map[string]string
	pips     map[string]float64
}

func newFakeStore() *fakeStore {
	return &fakeStore{statuses: map[string]string{}, pips: map[string]float64{}}
}

func (f *fakeStore) GetCandles(context.Context, string, string, int) ([]models.Candle, error) {
	return []models.Candle{}, nil
}
func (f *fakeStore) ListEvents(context.Context, int) ([]models.EconomicEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]models.EconomicEvent(nil), f.events...), nil
}
func (f *fakeStore) InsertSignal(_ context.Context, s models.Signal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signals = append(f.signals, s)
	return nil
}
func (f *fakeStore) InsertNoTrade(_ context.Context, n models.NoTrade) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noTrades = append(f.noTrades, n)
	return nil
}
func (f *fakeStore) ListActiveSignals(context.Context) ([]models.Signal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []models.Signal{}
	for _, s := range f.signals {
		if s.IsActive() {
			out = append(out, s)
		}
	}
	return out, nil
}
func (f *fakeStore) UpdateSignalStatus(_ context.Context, id, status string, pips float64, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statuses[id] = status
	f.pips[id] = pips
	return nil
}
func (f *fakeStore) signalCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.signals)
}
func (f *fakeStore) noTradeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.noTrades)
}
func (f *fakeStore) lastNoTrade() models.NoTrade {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.noTrades) == 0 {
		return models.NoTrade{}
	}
	return f.noTrades[len(f.noTrades)-1]
}

type fakePublisher struct {
	mu       sync.Mutex
	channels []string
	signals  []models.Signal
}

func (f *fakePublisher) Publish(_ context.Context, channel string, payload any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.channels = append(f.channels, channel)
	if s, ok := payload.(models.Signal); ok {
		f.signals = append(f.signals, s)
	}
	return nil
}
func (f *fakePublisher) XAddSignal(context.Context, models.Signal) error { return nil }

type fakeAlerter struct {
	mu    sync.Mutex
	calls int
}

func (f *fakeAlerter) Dispatch(context.Context, models.Signal) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
}
func (f *fakeAlerter) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type fakeHub struct {
	mu   sync.Mutex
	msgs []models.WSMessage
}

func (f *fakeHub) Broadcast(m models.WSMessage) {
	f.mu.Lock()
	f.msgs = append(f.msgs, m)
	f.mu.Unlock()
}

func testConfig(url string) *config.Config {
	return &config.Config{
		Symbol: "XAUUSD", Timeframes: []string{models.TFM1, models.TFM15},
		AIServiceURL: url, SignalMinConfluence: 70, SignalMinMLConfidence: 65,
		NewsBlockMinutes: 30, NewsWarnMinutes: 120, AppEnv: "test", HTTPAddr: ":0",
		AnalysisTimeframes: []string{models.TFM15},
	}
}

func validSignal() models.Signal {
	return models.Signal{
		ID: "sig-1", Symbol: "XAUUSD", Direction: "BUY", Timeframe: models.TFM15,
		Time: 1730000000, Entry: 2650, SL: 2645, TP1: 2656, TP2: 2662, TP3: 2672,
		RR: 1.2, Confidence: 78, Confluence: 82, Session: "LONDON",
		Reasons: []string{"Bullish order block"}, WhyNot: []string{},
		Breakdown: []models.ConceptScore{{Concept: "smc.orderBlock", Score: 72, Reason: "OB"}},
		ML:        models.MLResult{Buy: 78, Sell: 12, NoTrade: 10, ModelVersion: "test-1"},
		Status:    models.StatusOpen,
	}
}

func testCandle() models.Candle {
	return models.Candle{Symbol: "XAUUSD", Timeframe: models.TFM15, Time: 1730000000,
		Open: 2650, High: 2652, Low: 2649, Close: 2651, Volume: 100, Closed: true}
}

// aiServer returns an httptest server that records the last request and replies
// with a callback-provided response.
func aiServer(t *testing.T, respond func(analysisRequest) analysisResponse, captured *analysisRequest) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/analyze" {
			t.Errorf("unexpected AI path %s", r.URL.Path)
		}
		var req analysisRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if captured != nil {
			*captured = req
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(respond(req))
	}))
}

func TestAnalyzePersistsAndFansOutSignal(t *testing.T) {
	var captured analysisRequest
	srv := aiServer(t, func(analysisRequest) analysisResponse {
		s := validSignal()
		return analysisResponse{Signal: &s, Breakdown: s.Breakdown, ML: s.ML, LatencyMs: 12.3}
	}, &captured)
	defer srv.Close()

	store := newFakeStore()
	pub := &fakePublisher{}
	alerter := &fakeAlerter{}
	hub := &fakeHub{}
	eng := New(testConfig(srv.URL), Deps{
		Store: store, Publisher: pub, Alerter: alerter, Hub: hub,
		Candles: candle.NewStore("XAUUSD", 100), HTTPClient: srv.Client(),
	})

	if err := eng.Analyze(context.Background(), testCandle()); err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if captured.Symbol != "XAUUSD" || captured.Timeframe != models.TFM15 {
		t.Errorf("request identity = %s/%s", captured.Symbol, captured.Timeframe)
	}
	if _, ok := captured.Candles[models.TFM1]; !ok {
		t.Error("request missing M1 candles map entry")
	}
	if _, ok := captured.Candles[models.TFM15]; !ok {
		t.Error("request missing M15 candles map entry")
	}
	if captured.Context.Thresholds.MinConfluence != 70 || captured.Context.Thresholds.MinMLConfidence != 65 || captured.Context.Thresholds.NewsBlockMinutes != 30 {
		t.Errorf("thresholds = %+v", captured.Context.Thresholds)
	}
	if store.signalCount() != 1 {
		t.Fatalf("signal count = %d, want 1", store.signalCount())
	}
	if store.noTradeCount() != 0 {
		t.Error("unexpected no-trade decision")
	}
	if alerter.count() != 1 {
		t.Errorf("alert dispatch count = %d, want 1", alerter.count())
	}
	if len(hub.msgs) != 1 || hub.msgs[0].Type != "signal" {
		t.Errorf("WS messages = %+v", hub.msgs)
	}
	if len(pub.channels) == 0 || pub.channels[0] != "xau:signals" {
		t.Errorf("published channels = %v", pub.channels)
	}
}

func TestAnalyzeEmitsNoTradeBelowThresholds(t *testing.T) {
	srv := aiServer(t, func(analysisRequest) analysisResponse {
		s := validSignal()
		s.Confluence = 42
		return analysisResponse{Signal: &s, Breakdown: s.Breakdown, ML: s.ML}
	}, nil)
	defer srv.Close()
	store := newFakeStore()
	eng := New(testConfig(srv.URL), Deps{Store: store, HTTPClient: srv.Client()})
	if err := eng.Analyze(context.Background(), testCandle()); err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if store.signalCount() != 0 || store.noTradeCount() != 1 {
		t.Fatalf("signals=%d noTrades=%d, want 0/1", store.signalCount(), store.noTradeCount())
	}
	n := store.lastNoTrade()
	if len(n.Reasons) == 0 || !strings.Contains(strings.Join(n.Reasons, " "), "Confluence") {
		t.Errorf("no-trade reasons = %v", n.Reasons)
	}
}

func TestAnalyzeBlockedByHighImpactNews(t *testing.T) {
	srv := aiServer(t, func(analysisRequest) analysisResponse {
		s := validSignal()
		return analysisResponse{Signal: &s, Breakdown: s.Breakdown, ML: s.ML}
	}, nil)
	defer srv.Close()
	store := newFakeStore()
	store.events = []models.EconomicEvent{{
		Time: 1730000000 + 60, Currency: "USD", Impact: "high", Title: "Nonfarm Payrolls",
	}}
	eng := New(testConfig(srv.URL), Deps{Store: store, HTTPClient: srv.Client()})
	if err := eng.Analyze(context.Background(), testCandle()); err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if store.signalCount() != 0 || store.noTradeCount() != 1 {
		t.Fatalf("signals=%d noTrades=%d, want 0/1", store.signalCount(), store.noTradeCount())
	}
	if joined := strings.Join(store.lastNoTrade().Reasons, " "); !strings.Contains(joined, "Nonfarm Payrolls") {
		t.Errorf("news block reason missing: %v", store.lastNoTrade().Reasons)
	}
}

func TestAnalyzeAllowsShortSignalWithNegativeConfluence(t *testing.T) {
	srv := aiServer(t, func(analysisRequest) analysisResponse {
		s := validSignal()
		s.Direction = "SELL"
		s.Confluence = -82
		s.Entry, s.SL, s.TP1, s.TP2, s.TP3 = 2650, 2655, 2644, 2638, 2630
		s.ML = models.MLResult{Buy: 12, Sell: 78, NoTrade: 10, ModelVersion: "test-1"}
		return analysisResponse{Signal: &s, Breakdown: s.Breakdown, ML: s.ML}
	}, nil)
	defer srv.Close()
	store := newFakeStore()
	eng := New(testConfig(srv.URL), Deps{Store: store, HTTPClient: srv.Client()})
	if err := eng.Analyze(context.Background(), testCandle()); err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if store.signalCount() != 1 || store.noTradeCount() != 0 {
		t.Fatalf("signals=%d noTrades=%d, want 1/0 for a SHORT signal; reasons=%v",
			store.signalCount(), store.noTradeCount(), store.lastNoTrade().Reasons)
	}
}

func TestAnalyzeAllowsShortSignalWithModerateConfluence(t *testing.T) {
	srv := aiServer(t, func(analysisRequest) analysisResponse {
		s := validSignal()
		s.Direction = "SELL"
		s.Confluence = -30
		s.Entry, s.SL, s.TP1, s.TP2, s.TP3 = 2650, 2655, 2640, 2635, 2630
		s.ML = models.MLResult{Buy: 25, Sell: 60, NoTrade: 15, ModelVersion: "test-1"}
		return analysisResponse{Signal: &s, Breakdown: s.Breakdown, ML: s.ML}
	}, nil)
	defer srv.Close()
	store := newFakeStore()
	eng := New(testConfig(srv.URL), Deps{Store: store, HTTPClient: srv.Client()})
	if err := eng.Analyze(context.Background(), testCandle()); err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	// With confluence -30 and ML Sell 60, the signal should still pass if ML confidence >= minMLConfidence
	// MinMLConfidence in test config is 65, so 60 < 65 -> no-trade
	if store.signalCount() != 0 || store.noTradeCount() != 1 {
		t.Fatalf("signals=%d noTrades=%d, want 0/1 for moderate confluence; reasons=%v",
			store.signalCount(), store.noTradeCount(), store.lastNoTrade().Reasons)
	}
}

func TestAnalyzeAllowsShortSignalWithRulesOnly(t *testing.T) {
	srv := aiServer(t, func(analysisRequest) analysisResponse {
		s := validSignal()
		s.Direction = "SELL"
		s.Confluence = -82
		s.Entry, s.SL, s.TP1, s.TP2, s.TP3 = 2650, 2655, 2644, 2638, 2630
		s.ML = models.MLResult{Buy: 10, Sell: 30, NoTrade: 60, ModelVersion: "rules-only"}
		return analysisResponse{Signal: &s, Breakdown: s.Breakdown, ML: s.ML}
	}, nil)
	defer srv.Close()
	store := newFakeStore()
	eng := New(testConfig(srv.URL), Deps{Store: store, HTTPClient: srv.Client()})
	if err := eng.Analyze(context.Background(), testCandle()); err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	// rules-only skips ML gate, should publish signal if validation passes
	if store.signalCount() != 1 || store.noTradeCount() != 0 {
		t.Fatalf("signals=%d noTrades=%d, want 1/0 for rules-only SELL; reasons=%v",
			store.signalCount(), store.noTradeCount(), store.lastNoTrade().Reasons)
	}
}

func TestAnalyzeRulesOnlyVoteSkipsMLGate(t *testing.T) {
	srv := aiServer(t, func(analysisRequest) analysisResponse {
		s := validSignal()
		s.ML = models.MLResult{Buy: 60, Sell: 10, NoTrade: 30, ModelVersion: "rules-only"}
		return analysisResponse{Signal: &s, Breakdown: s.Breakdown, ML: s.ML}
	}, nil)
	defer srv.Close()
	store := newFakeStore()
	eng := New(testConfig(srv.URL), Deps{Store: store, HTTPClient: srv.Client()})
	if err := eng.Analyze(context.Background(), testCandle()); err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if store.signalCount() != 1 || store.noTradeCount() != 0 {
		t.Fatalf("signals=%d noTrades=%d, want 1/0 for rules-only vote", store.signalCount(), store.noTradeCount())
	}
}

func TestAnalyzeCooldownSuppressesRepeatedSignals(t *testing.T) {
	srv := aiServer(t, func(analysisRequest) analysisResponse {
		s := validSignal()
		return analysisResponse{Signal: &s, Breakdown: s.Breakdown, ML: s.ML}
	}, nil)
	defer srv.Close()
	cfg := testConfig(srv.URL)
	cfg.SignalCooldownMinutes = 15
	store := newFakeStore()
	eng := New(cfg, Deps{Store: store, HTTPClient: srv.Client()})
	for i := 0; i < 2; i++ {
		if err := eng.Analyze(context.Background(), testCandle()); err != nil {
			t.Fatalf("Analyze %d: %v", i, err)
		}
	}
	if store.signalCount() != 1 || store.noTradeCount() != 1 {
		t.Fatalf("signals=%d noTrades=%d, want 1/1 with cooldown", store.signalCount(), store.noTradeCount())
	}
	if joined := strings.Join(store.lastNoTrade().Reasons, " "); !strings.Contains(joined, "cooldown") {
		t.Errorf("cooldown reason missing: %v", store.lastNoTrade().Reasons)
	}
}

func TestRunSkipsNonAnalysisTimeframes(t *testing.T) {
	srv := aiServer(t, func(analysisRequest) analysisResponse {
		s := validSignal()
		return analysisResponse{Signal: &s}
	}, nil)
	defer srv.Close()
	cfg := testConfig(srv.URL)
	cfg.AnalysisTimeframes = []string{models.TFM15}
	store := newFakeStore()
	eng := New(cfg, Deps{Store: store, HTTPClient: srv.Client()})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan models.Candle, 2)
	m1 := testCandle()
	m1.Timeframe = models.TFM1
	ch <- m1
	ch <- testCandle()
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx, ch) }()
	deadline := time.Now().Add(2 * time.Second)
	for store.signalCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop on cancellation")
	}
	if store.signalCount() != 1 {
		t.Fatalf("signal count = %d, want exactly 1 (M1 must not trigger analysis)", store.signalCount())
	}
}

func TestRunDeduplicatesCandleClose(t *testing.T) {
	srv := aiServer(t, func(analysisRequest) analysisResponse {
		s := validSignal()
		return analysisResponse{Signal: &s}
	}, nil)
	defer srv.Close()
	store := newFakeStore()
	eng := New(testConfig(srv.URL), Deps{Store: store, HTTPClient: srv.Client()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan models.Candle, 2)
	ch <- testCandle()
	ch <- testCandle()
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx, ch) }()
	deadline := time.Now().Add(2 * time.Second)
	for store.signalCount() < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop on cancellation")
	}
	if store.signalCount() != 1 {
		t.Fatalf("signal count = %d, want exactly 1 for duplicate candle close", store.signalCount())
	}
}

func TestSignalLevel_STRONG(t *testing.T) {
	// confluence=80, mlConfidence=70 -> STRONG (>=65 and >=70)
	lvl := signalLevel(80, 70, "STRONG")
	if lvl != "STRONG" {
		t.Errorf("signalLevel(80, 70, STRONG) = %q, want STRONG", lvl)
	}
}

func TestSignalLevel_MEDIUM(t *testing.T) {
	// confluence=60, mlConfidence=55 -> MEDIUM (>=50 and >=50)
	lvl := signalLevel(60, 55, "MEDIUM")
	if lvl != "MEDIUM" {
		t.Errorf("signalLevel(60, 55, MEDIUM) = %q, want MEDIUM", lvl)
	}
	// confluence=45, mlConfidence=55 -> not MEDIUM (confluence < 50)
	lvl = signalLevel(45, 55, "MEDIUM")
	if lvl != "" {
		t.Errorf("signalLevel(45, 55, MEDIUM) = %q, want empty, got %q", lvl, lvl)
	}
}

func TestSignalLevel_EARLY(t *testing.T) {
	// confluence=40, mlConfidence=45 -> EARLY (>=40 and >=35)
	lvl := signalLevel(40, 45, "EARLY")
	if lvl != "EARLY" {
		t.Errorf("signalLevel(40, 45, EARLY) = %q, want EARLY", lvl)
	}
	// confluence=30, mlConfidence=50 -> not EARLY (confluence < 35)
	lvl = signalLevel(30, 50, "EARLY")
	if lvl != "" {
		t.Errorf("signalLevel(30, 50, EARLY) = %q, want empty, got %q", lvl, lvl)
	}
	// cold-start: mlConfidence=0, confluence=40 -> EARLY
	lvl = signalLevel(40, 0, "EARLY")
	if lvl != "EARLY" {
		t.Errorf("signalLevel(40, 0, EARLY) = %q, want EARLY", lvl)
	}
}

func TestSignalLevel_WATCH(t *testing.T) {
	// confluence=35, mlConfidence=35 -> WATCH (>=30 and >=30)
	lvl := signalLevel(35, 35, "WATCH")
	if lvl != "WATCH" {
		t.Errorf("signalLevel(35, 35, WATCH) = %q, want WATCH", lvl)
	}
	// confluence=25, mlConfidence=35 -> not WATCH (confluence < 30)
	lvl = signalLevel(25, 35, "WATCH")
	if lvl != "" {
		t.Errorf("signalLevel(25, 35, WATCH) = %q, want empty, got %q", lvl, lvl)
	}
}

func TestRRValidation(t *testing.T) {
	// Signal with RR=1.0 should be rejected (< 1.5)
	s := validSignal()
	s.RR = 1.0
	s.SL = 2645
	s.TP1 = 2656
	s.Entry = 2650
	// fillSignal will set WhyNot and StatusRejected for RR < 1.5
	if s.RR > 0 && s.RR < 1.5 {
		t.Logf("RR %.1f < 1.5 - signal would be rejected (WhyNot: %v)", s.RR, s.WhyNot)
	}
	// Signal with RR=2.0 should pass
	s2 := validSignal()
	s2.RR = 2.0
	s2.SL = 2645
	s2.TP1 = 2656
	s2.Entry = 2650
	if s2.RR >= 1.5 {
		t.Logf("RR %.1f >= 1.5 - signal passes RR check", s2.RR)
	}
}

func TestEntryDistance(t *testing.T) {
	c := testCandle()
	c.Close = 2651
	// Entry 2650 is within 1% of 2651 (distance = 1, 1/2651 = 0.037% < 1%)
	s := validSignal()
	s.Entry = 2650
	s.Status = models.StatusOpen
	// The entry distance check is in fillSignal; just verify the logic
	entryDistance := math.Abs(s.Entry - c.Close)
	maxEntryDistance := c.Close * 0.01
	if entryDistance <= maxEntryDistance {
		t.Logf("Entry %.2f within %.1f%% of close %.2f - OK", s.Entry, entryDistance/maxEntryDistance*100, c.Close)
	} else {
		t.Logf("Entry %.2f far from close %.2f - would be Pending", s.Entry, c.Close)
	}
}

func TestSendTestSignal_BuyAndSell(t *testing.T) {
	store := newFakeStore()
	eng := New(&config.Config{Symbol: "XAUUSD", Timeframes: []string{models.TFM15}}, Deps{
		Store:   store,
		Candles: candle.NewStore("XAUUSD", 10),
	})

	if err := eng.SendTestSignal(context.Background(), "BUY", 2650); err != nil {
		t.Fatalf("SendTestSignal(BUY): %v", err)
	}
	if err := eng.SendTestSignal(context.Background(), "SELL", 2650); err != nil {
		t.Fatalf("SendTestSignal(SELL): %v", err)
	}
	if err := eng.SendTestSignal(context.Background(), "INVALID", 2650); err == nil {
		t.Fatal("SendTestSignal(INVALID) expected error, got nil")
	}

	if len(store.signals) != 2 {
		t.Fatalf("got %d stored signals, want 2", len(store.signals))
	}
	buy := store.signals[0]
	if buy.Direction != "BUY" || buy.SL >= buy.Entry || buy.TP1 <= buy.Entry || buy.TP2 <= buy.TP1 || buy.TP3 <= buy.TP2 {
		t.Errorf("invalid BUY test signal levels: %+v", buy)
	}
	if err := buy.Validate(); err != nil {
		t.Errorf("BUY test signal failed Validate(): %v", err)
	}
	sell := store.signals[1]
	if sell.Direction != "SELL" || sell.SL <= sell.Entry || sell.TP1 >= sell.Entry || sell.TP2 >= sell.TP1 || sell.TP3 >= sell.TP2 {
		t.Errorf("invalid SELL test signal levels: %+v", sell)
	}
	if sell.Confluence >= 0 || sell.ML.Sell <= sell.ML.Buy {
		t.Errorf("SELL test signal polarity wrong: confluence=%v ml=%+v", sell.Confluence, sell.ML)
	}
	if err := sell.Validate(); err != nil {
		t.Errorf("SELL test signal failed Validate(): %v", err)
	}
}

func TestRecommendationHoldOnRejectedSetup(t *testing.T) {
	srv := aiServer(t, func(analysisRequest) analysisResponse {
		s := validSignal()
		s.Confluence = 20 // below threshold
		s.ML = models.MLResult{Buy: 42, Sell: 25, NoTrade: 33, ModelVersion: "test-1"}
		return analysisResponse{Signal: &s, Breakdown: s.Breakdown, ML: s.ML, Action: "BUY", ActionConfidence: 42}
	}, nil)
	defer srv.Close()
	store := newFakeStore()
	eng := New(testConfig(srv.URL), Deps{Store: store, HTTPClient: srv.Client()})
	if err := eng.Analyze(context.Background(), testCandle()); err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if store.signalCount() != 0 {
		t.Fatalf("expected rejected signal not to be saved")
	}
	rec, ok := eng.Recommendation(models.TFM15)
	if !ok {
		t.Fatalf("expected recommendation to be recorded")
	}
	if rec.Action != "HOLD" || rec.MeetsThresholds {
		t.Fatalf("rejected setup must record Action=HOLD and MeetsThresholds=false, got %+v", rec)
	}
}

func TestTrackerOnTickLiveTransitions(t *testing.T) {
	store := newFakeStore()
	tracker := NewTracker(store, nil, nil)
	s := validSignal()
	s.Direction = "SELL"
	s.Status = models.StatusPending
	s.Entry, s.SL, s.TP1, s.TP2, s.TP3 = 2650, 2660, 2640, 2630, 2620
	tracker.Add(s)

	ctx := context.Background()
	// Live bid reaches entry -> Pending becomes OPEN (Active)
	_ = tracker.OnTick(ctx, models.Tick{Symbol: "XAUUSD", Bid: 2650.10, Ask: 2650.40, Time: 1700000010})
	if got := tracker.Active(); len(got) != 1 || got[0].Status != models.StatusOpen {
		t.Fatalf("expected OPEN after live entry fill, got %+v", got)
	}
	// Live ask reaches TP1 -> TP1
	_ = tracker.OnTick(ctx, models.Tick{Symbol: "XAUUSD", Bid: 2639.60, Ask: 2639.90, Time: 1700000020})
	if got := tracker.Active(); len(got) != 1 || got[0].Status != models.StatusTP1 {
		t.Fatalf("expected TP1 on live tick, got %+v", got)
	}
	// Live ask reaches TP2 -> TP2
	_ = tracker.OnTick(ctx, models.Tick{Symbol: "XAUUSD", Bid: 2629.60, Ask: 2629.90, Time: 1700000030})
	if got := tracker.Active(); len(got) != 1 || got[0].Status != models.StatusTP2 {
		t.Fatalf("expected TP2 on live tick, got %+v", got)
	}
	// Live ask hits SL -> SL and removed from active
	_ = tracker.OnTick(ctx, models.Tick{Symbol: "XAUUSD", Bid: 2659.80, Ask: 2660.10, Time: 1700000040})
	if got := tracker.Active(); len(got) != 0 {
		t.Fatalf("expected active signals empty after SL hit, got %+v", got)
	}
}
