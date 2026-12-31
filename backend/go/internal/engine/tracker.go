package engine

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/xau-signals/go-backend/internal/cache"
	"github.com/xau-signals/go-backend/internal/models"
)

// Tracker follows OPEN/TP1/TP2/TP3 signals and persists SL/TP transitions.
// Conservative rule: when one M1 candle touches both SL and TP, SL wins.
type Tracker struct {
	store     Store
	publisher Publisher
	hub       Hub
	mu        sync.Mutex
	signals   map[string]models.Signal
}

// NewTracker creates a signal tracker.
func NewTracker(store Store, publisher Publisher, hub Hub) *Tracker {
	return &Tracker{
		store: store, publisher: publisher, hub: hub,
		signals: make(map[string]models.Signal),
	}
}

// Seed loads all active signals from the database at startup.
func (t *Tracker) Seed(ctx context.Context) error {
	if t == nil || t.store == nil {
		return nil
	}
	signals, err := t.store.ListActiveSignals(ctx)
	if err != nil {
		return fmt.Errorf("tracker: seed: %w", err)
	}
	t.mu.Lock()
	for _, s := range signals {
		if s.IsActive() {
			t.signals[s.ID] = s
		}
	}
	t.mu.Unlock()
	slog.Info("signal tracker seeded", "active", len(signals))
	return nil
}

// Add registers a newly persisted signal for tracking.
func (t *Tracker) Add(s models.Signal) {
	if t == nil || !s.IsActive() {
		return
	}
	t.mu.Lock()
	t.signals[s.ID] = s
	t.mu.Unlock()
}

// ExpireStale closes signals that never reached a target before maxAge.
// Expired signals are booked at entry (zero pips) so they cannot inflate
// win-rate or profit-factor statistics.
func (t *Tracker) ExpireStale(ctx context.Context, now time.Time, maxAge time.Duration) error {
	if t == nil || maxAge <= 0 {
		return nil
	}
	t.mu.Lock()
	snapshot := make([]models.Signal, 0, len(t.signals))
	for _, s := range t.signals {
		snapshot = append(snapshot, s)
	}
	t.mu.Unlock()
	for _, s := range snapshot {
		if !s.IsActive() {
			continue
		}
		// TREND signals stay active until SL, TP3, or an opposite closed-candle flip.
		if s.SignalLevel == models.LevelTrend {
			continue
		}
		if now.Sub(time.Unix(s.Time, 0)) < maxAge {
			continue
		}
		slog.Info("signal expired", "signal", s.ID, "age", now.Sub(time.Unix(s.Time, 0)).Round(time.Minute))
		t.transition(ctx, s, models.StatusExpired, s.Entry, now.UTC())
	}
	return nil
}

// Active returns a snapshot of currently tracked signals.
func (t *Tracker) Active() []models.Signal {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]models.Signal, 0, len(t.signals))
	for _, s := range t.signals {
		out = append(out, s)
	}
	return out
}

// OnTick updates PENDING -> OPEN (Active) and OPEN/TP1/TP2 -> TP1/TP2/TP3/SL
// from live bid/ask quotes immediately without waiting for the 1m candle close.
func (t *Tracker) OnTick(ctx context.Context, tick models.Tick) error {
	if t == nil || (tick.Bid <= 0 && tick.Ask <= 0) {
		return nil
	}
	t.mu.Lock()
	if len(t.signals) == 0 {
		t.mu.Unlock()
		return nil
	}
	snapshot := make([]models.Signal, 0, len(t.signals))
	for _, s := range t.signals {
		snapshot = append(snapshot, s)
	}
	t.mu.Unlock()

	ts := time.Now().UTC()
	if tick.Time > 0 {
		ts = time.Unix(tick.Time, 0).UTC()
	}
	for _, s := range snapshot {
		if !s.IsActive() {
			continue
		}
		if s.Status == models.StatusPending {
			filled := false
			if s.IsBuy() && tick.Ask > 0 && tick.Ask <= s.Entry {
				filled = true
			} else if !s.IsBuy() && tick.Bid > 0 && tick.Bid >= s.Entry {
				filled = true
			}
			if filled {
				t.transition(ctx, s, models.StatusOpen, s.Entry, time.Time{})
			}
			continue
		}
		price := tick.Bid
		if !s.IsBuy() {
			price = tick.Ask
		}
		if price <= 0 {
			price = tick.Mid()
		}
		if price <= 0 {
			continue
		}
		if s.HitSL(price, price) {
			t.transition(ctx, s, models.StatusSL, s.SL, ts)
			continue
		}
		tier := s.ReachedTP(price, price)
		current := tierOf(s.Status)
		for stage := current + 1; stage <= tier; stage++ {
			status := statusForTier(stage)
			exit := s.TP1
			switch stage {
			case 2:
				exit = s.TP2
			case 3:
				exit = s.TP3
			}
			closedAt := time.Time{}
			if stage == 3 {
				status = models.StatusClosed
				closedAt = ts
			}
			s = t.transition(ctx, s, status, exit, closedAt)
			if s.Status == models.StatusClosed {
				break
			}
		}
	}
	return nil
}

// CloseOppositeTrend closes any active TREND signal for (symbol, timeframe)
// whose direction opposes newDirection when a confirmed opposite trend flip closes.
func (t *Tracker) CloseOppositeTrend(ctx context.Context, symbol, timeframe, newDirection string, closePrice float64, closedAt time.Time) {
	if t == nil || closePrice <= 0 {
		return
	}
	t.mu.Lock()
	snapshot := make([]models.Signal, 0, len(t.signals))
	for _, s := range t.signals {
		snapshot = append(snapshot, s)
	}
	t.mu.Unlock()
	if closedAt.IsZero() {
		closedAt = time.Now().UTC()
	}
	for _, s := range snapshot {
		if !s.IsActive() || s.IsBacktest {
			continue
		}
		if s.SignalLevel != models.LevelTrend {
			continue
		}
		if !stringsEqualFold(s.Timeframe, timeframe) || (symbol != "" && !stringsEqualFold(s.Symbol, symbol)) {
			continue
		}
		if stringsEqualFold(s.Direction, newDirection) {
			continue
		}
		t.transition(ctx, s, models.StatusClosed, closePrice, closedAt)
	}
}

// OnCandle checks stops and targets on every closed M1 candle.
func (t *Tracker) OnCandle(ctx context.Context, c models.Candle) error {
	if t == nil || c.Timeframe != models.TFM1 || !c.Closed {
		return nil
	}
	t.mu.Lock()
	snapshot := make([]models.Signal, 0, len(t.signals))
	for _, s := range t.signals {
		snapshot = append(snapshot, s)
	}
	t.mu.Unlock()

	for _, s := range snapshot {
		if !s.IsActive() {
			continue
		}
		if s.Status == models.StatusPending {
			if c.Low <= s.Entry && s.Entry <= c.High {
				t.transition(ctx, s, models.StatusOpen, s.Entry, time.Time{})
			}
			continue
		}
		if s.HitSL(c.Low, c.High) {
			t.transition(ctx, s, models.StatusSL, s.SL, time.Unix(c.Time, 0).UTC())
			continue
		}
		tier := s.ReachedTP(c.Low, c.High)
		current := tierOf(s.Status)
		for stage := current + 1; stage <= tier; stage++ {
			status := statusForTier(stage)
			exit := s.TP1
			switch stage {
			case 2:
				exit = s.TP2
			case 3:
				exit = s.TP3
			}
			closedAt := time.Time{}
			if stage == 3 {
				// TP3 completes the lifecycle: TP3 -> CLOSED.
				status = models.StatusClosed
				closedAt = time.Unix(c.Time, 0).UTC()
			}
			s = t.transition(ctx, s, status, exit, closedAt)
			if s.Status == models.StatusClosed {
				break
			}
		}
	}
	return nil
}

// transition persists one status change and returns the updated signal.
func (t *Tracker) transition(ctx context.Context, s models.Signal, status string, exit float64, closedAt time.Time) models.Signal {
	updated := s
	updated.Status = status
	updated.OutcomePips = round2(s.Pips(exit))
	if status == models.StatusSL {
		updated.OutcomePips = -absFloat(updated.OutcomePips)
	} else if status == models.StatusOpen {
		updated.OutcomePips = 0
	}
	if t.store != nil {
		if err := t.store.UpdateSignalStatus(ctx, s.ID, status, updated.OutcomePips, closedAt); err != nil {
			slog.Warn("tracker status update failed", "signal", s.ID, "status", status, "error", err)
		}
	}
	if t.hub != nil {
		t.hub.Broadcast(models.WSMessage{Type: "signal", Data: updated, TS: time.Now().UnixMilli()})
	}
	if t.publisher != nil {
		if err := t.publisher.Publish(ctx, cache.ChannelSignals, updated); err != nil {
			slog.Warn("tracker signal publish failed", "signal", s.ID, "error", err)
		}
	}
	t.mu.Lock()
	if updated.IsTerminal() {
		delete(t.signals, s.ID)
	} else {
		t.signals[s.ID] = updated
	}
	t.mu.Unlock()
	return updated
}

func tierOf(status string) int {
	switch status {
	case models.StatusTP1:
		return 1
	case models.StatusTP2:
		return 2
	case models.StatusTP3, models.StatusClosed, models.StatusSL:
		return 3
	default:
		return 0
	}
}

func statusForTier(tier int) string {
	switch tier {
	case 1:
		return models.StatusTP1
	case 2:
		return models.StatusTP2
	case 3:
		return models.StatusTP3
	default:
		return models.StatusOpen
	}
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
