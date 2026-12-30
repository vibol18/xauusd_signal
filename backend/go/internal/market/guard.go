// Package market validates live price data before it can drive analysis or
// signals. It combines the active feed with an independent second source and
// fails closed only when the feed is stale, the provider reports a hard error,
// or the two sources genuinely disagree.
package market

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/xau-signals/go-backend/internal/models"
)

// Status is the browser-facing market-data health snapshot.
type Status struct {
	Symbol           string  `json:"symbol"`
	Price            float64 `json:"price"`
	Bid              float64 `json:"bid"`
	Ask              float64 `json:"ask"`
	Source           string  `json:"source"`
	CrossCheckPrice  float64 `json:"crossCheckPrice"`
	CrossCheckSource string  `json:"crossCheckSource"`
	DriftPct         float64 `json:"driftPct"`
	Verified         bool    `json:"verified"`
	UpdatedAt        int64   `json:"updatedAt"` // Unix seconds.
	State            string  `json:"state"`     // connecting | live | stale
	Healthy          bool    `json:"healthy"`
	Reason           string  `json:"reason,omitempty"`
}

// Guard observes every tick and polls a second source. No signal may be
// emitted while Healthy is false.
type Guard struct {
	mu             sync.RWMutex
	status         Status
	maxAge         time.Duration
	maxDrift       float64
	client         *http.Client
	crossCheckURL  string
	crossCheckedAt time.Time
	receivedAt     time.Time
	issue          string
}

func New(symbol string, maxAge time.Duration, maxDriftPct float64, source ...string) *Guard {
	if maxAge <= 0 {
		maxAge = 30 * time.Second
	}
	if maxDriftPct <= 0 {
		maxDriftPct = 0.5
	}
	sourceName := "market data provider"
	if len(source) > 0 && source[0] != "" {
		sourceName = source[0]
	}
	return &Guard{
		status: Status{
			Symbol: symbol, Source: sourceName, CrossCheckSource: "unverified",
			State: "connecting",
		},
		maxAge: maxAge, maxDrift: maxDriftPct,
		client: &http.Client{Timeout: 5 * time.Second},
	}
}

// SetCrossCheck overrides the independent price source. An empty value keeps
// the built-in keyless Kraken PAXG/USD ticker.
func (g *Guard) SetCrossCheck(url string) {
	g.mu.Lock()
	g.crossCheckURL = strings.TrimSpace(url)
	g.mu.Unlock()
}

// SetIssue records a provider-level problem such as a missing key or a rate
// limit. An empty reason clears it.
func (g *Guard) SetIssue(reason string) {
	g.mu.Lock()
	g.issue = strings.TrimSpace(reason)
	g.evaluateLocked()
	g.mu.Unlock()
}

// OnTick implements feed.TickSink so the guard sees every live quote.
func (g *Guard) OnTick(t models.Tick) { g.Observe(t) }

// Observe records a tick from the active feed.
func (g *Guard) Observe(t models.Tick) {
	g.mu.Lock()
	defer g.mu.Unlock()
	price := t.Mid()
	if price <= 0 {
		return
	}
	g.status.Price = price
	g.status.Bid = t.Bid
	g.status.Ask = t.Ask
	g.receivedAt = time.Now()
	if t.Time > 0 {
		g.status.UpdatedAt = t.Time
	} else {
		g.status.UpdatedAt = g.receivedAt.Unix()
	}
	g.evaluateLocked()
}

// Start polls the independent cross-check source and re-evaluates staleness.
func (g *Guard) Start(ctx context.Context) {
	g.pollCrossCheck(ctx)
	ticker := time.NewTicker(time.Second)
	crossCheckTicker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	defer crossCheckTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-crossCheckTicker.C:
			g.pollCrossCheck(ctx)
		case <-ticker.C:
			g.mu.Lock()
			g.evaluateLocked()
			g.mu.Unlock()
		}
	}
}

func (g *Guard) pollCrossCheck(ctx context.Context) {
	g.mu.RLock()
	url := g.crossCheckURL
	g.mu.RUnlock()
	price, source, err := fetchCrossCheck(ctx, g.client, url)
	if err != nil {
		slog.Warn("price cross-check unavailable", "error", err)
		return
	}
	g.mu.Lock()
	g.status.CrossCheckPrice = price
	g.status.CrossCheckSource = source
	g.crossCheckedAt = time.Now()
	g.evaluateLocked()
	g.mu.Unlock()
}

func (g *Guard) evaluateLocked() {
	s := &g.status
	s.DriftPct = 0
	s.Verified = false
	s.Reason = ""
	s.State = "connecting"
	s.Healthy = false

	if g.issue != "" {
		s.State = "stale"
		s.Reason = g.issue
		return
	}
	if s.UpdatedAt <= 0 || g.receivedAt.IsZero() {
		s.Reason = "No data: waiting for first live tick"
		return
	}
	age := time.Since(g.receivedAt)
	if age > g.maxAge {
		s.State = "stale"
		s.Reason = fmt.Sprintf("No data: last tick %ds old", int(age.Seconds()))
		return
	}
	if s.Price > 0 && s.CrossCheckPrice > 0 {
		base := s.Price
		s.DriftPct = abs(s.Price-s.CrossCheckPrice) / base * 100
		if s.DriftPct > g.maxDrift {
			s.State = "stale"
			s.Reason = fmt.Sprintf("Price sources differ by %.2f%% (%s vs %s)",
				s.DriftPct, s.Source, s.CrossCheckSource)
			return
		}
		s.Verified = true
	}
	s.State = "live"
	s.Healthy = true
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// Status returns a copy of the current snapshot.
func (g *Guard) Status() Status {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.status
}

// Healthy reports whether live data may be used for new signals.
func (g *Guard) Healthy() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.status.Healthy
}
