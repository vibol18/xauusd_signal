package engine

import (
	"context"
	"testing"
	"time"

	"github.com/xau-signals/go-backend/internal/models"
)

func m1Candle(sec int64, low, high float64) models.Candle {
	return models.Candle{
		Symbol: "XAUUSD", Timeframe: models.TFM1, Time: sec,
		Open: low, High: high, Low: low, Close: high, Volume: 10, Closed: true,
	}
}

func TestTrackerStopLossWinsOverTP(t *testing.T) {
	store := newFakeStore()
	signal := validSignal()
	tracker := NewTracker(store, &fakePublisher{}, &fakeHub{})
	tracker.Add(signal)
	// Candle spans both SL and TP1; SL must be applied first.
	if err := tracker.OnCandle(context.Background(), m1Candle(1730000060, 2644, 2658)); err != nil {
		t.Fatalf("OnCandle: %v", err)
	}
	if store.statuses[signal.ID] != models.StatusSL {
		t.Errorf("status = %q, want SL", store.statuses[signal.ID])
	}
	if store.pips[signal.ID] >= 0 {
		t.Errorf("outcome pips = %v, want negative", store.pips[signal.ID])
	}
	if len(tracker.Active()) != 0 {
		t.Error("terminal signal still tracked")
	}
}

func TestTrackerWalksTPStages(t *testing.T) {
	store := newFakeStore()
	pub := &fakePublisher{}
	signal := validSignal()
	// Start from TP1 to verify TP2 -> TP3 -> CLOSED.
	signal.Status = models.StatusTP1
	tracker := NewTracker(store, pub, &fakeHub{})
	tracker.Add(signal)
	if err := tracker.OnCandle(context.Background(), m1Candle(1730000120, 2650, 2673)); err != nil {
		t.Fatalf("OnCandle: %v", err)
	}
	if got := store.statuses[signal.ID]; got != models.StatusClosed {
		t.Errorf("final status = %q, want CLOSED", got)
	}
	wantPips := (2672 - 2650) * models.PipUnitsPerPriceUnit
	if store.pips[signal.ID] != wantPips {
		t.Errorf("outcome pips = %v, want %v", store.pips[signal.ID], wantPips)
	}
	if len(pub.signals) < 2 {
		t.Errorf("expected intermediate + final updates, got %d", len(pub.signals))
	}
}

func TestTrackerSellSignalStopLoss(t *testing.T) {
	store := newFakeStore()
	s := validSignal()
	s.Direction = "SELL"
	s.Entry, s.SL, s.TP1, s.TP2, s.TP3 = 2650, 2656, 2645, 2640, 2632
	tracker := NewTracker(store, &fakePublisher{}, &fakeHub{})
	tracker.Add(s)
	// Candle high touches SELL stop loss.
	if err := tracker.OnCandle(context.Background(), m1Candle(1730000180, 2648, 2657)); err != nil {
		t.Fatalf("OnCandle: %v", err)
	}
	if store.statuses[s.ID] != models.StatusSL {
		t.Errorf("status = %q, want SL", store.statuses[s.ID])
	}
	if store.pips[s.ID] >= 0 {
		t.Errorf("SELL SL pips = %v, want negative", store.pips[s.ID])
	}
}

func TestTrackerIgnoresNonM1(t *testing.T) {
	store := newFakeStore()
	tracker := NewTracker(store, &fakePublisher{}, &fakeHub{})
	tracker.Add(validSignal())
	c := m1Candle(1730000200, 2644, 2658)
	c.Timeframe = models.TFM15
	_ = tracker.OnCandle(context.Background(), c)
	if len(store.statuses) != 0 {
		t.Error("non-M1 candle changed signal status")
	}
}

func TestTrackerExpiresStaleSignals(t *testing.T) {
	store := newFakeStore()
	hub := &fakeHub{}
	s := validSignal()
	tracker := NewTracker(store, &fakePublisher{}, hub)
	tracker.Add(s)

	now := time.Unix(s.Time, 0).Add(30 * time.Minute)
	if err := tracker.ExpireStale(context.Background(), now, time.Hour); err != nil {
		t.Fatalf("ExpireStale (fresh): %v", err)
	}
	if len(store.statuses) != 0 {
		t.Fatal("fresh signal was expired")
	}
	if err := tracker.ExpireStale(context.Background(), now, 15*time.Minute); err != nil {
		t.Fatalf("ExpireStale: %v", err)
	}
	if got := store.statuses[s.ID]; got != models.StatusExpired {
		t.Errorf("status = %q, want EXPIRED", got)
	}
	if got := store.pips[s.ID]; got != 0 {
		t.Errorf("expired outcome = %v pips, want 0", got)
	}
	if len(tracker.Active()) != 0 {
		t.Error("expired signal still tracked")
	}
	if len(hub.msgs) != 1 || hub.msgs[0].Type != "signal" {
		t.Errorf("expected one expiry WS update, got %+v", hub.msgs)
	}
}

func TestTrackerSeedLoadsActiveSignals(t *testing.T) {
	store := newFakeStore()
	store.signals = []models.Signal{validSignal()}
	tracker := NewTracker(store, &fakePublisher{}, &fakeHub{})
	if err := tracker.Seed(context.Background()); err != nil {
		t.Fatalf("Seed: %v", err)
	}
	if len(tracker.Active()) != 1 {
		t.Errorf("active signals = %d, want 1", len(tracker.Active()))
	}
	// Ensure timestamps remain valid JSON-friendly values.
	if time.Unix(validSignal().Time, 0).Year() < 2024 {
		t.Error("unexpected signal time")
	}
}
