package provider

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/xau-signals/go-backend/internal/models"
)

type testClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	c.at = c.at.Add(d)
	c.mu.Unlock()
}

type stubProvider struct {
	mu           sync.Mutex
	name         string
	ticks        chan models.Tick
	connectErr   error
	subscribeErr error
	connects     int
}

func (p *stubProvider) Name() string { return p.name }
func (p *stubProvider) Connect(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.connects++
	return p.connectErr
}
func (p *stubProvider) Subscribe([]string) (<-chan models.Tick, error) {
	return p.ticks, p.subscribeErr
}
func (p *stubProvider) Close() error { return nil }
func (p *stubProvider) Backfill(context.Context, string, string, int) ([]models.Candle, error) {
	return nil, nil
}
func (p *stubProvider) setErrors(connect, subscribe error) {
	p.mu.Lock()
	p.connectErr, p.subscribeErr = connect, subscribe
	p.mu.Unlock()
}
func (p *stubProvider) connectCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.connects
}

func newTestFailover(t *testing.T, clock *testClock, providers ...Provider) *Failover {
	t.Helper()
	f, err := NewFailover("XAUUSD", 10*time.Second, providers...)
	if err != nil {
		t.Fatalf("NewFailover: %v", err)
	}
	f.now = clock.now
	return f
}

func TestFailoverSwitchesAfterTenSecondsWithoutTick(t *testing.T) {
	clock := &testClock{at: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	first := &stubProvider{name: "p1", ticks: make(chan models.Tick, 4)}
	second := &stubProvider{name: "p2", ticks: make(chan models.Tick, 4)}
	f := newTestFailover(t, clock, first, second)
	f.minActive = 0 // dwell time tested separately

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := f.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	out, err := f.Subscribe([]string{"XAUUSD"})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if f.Name() != "p1" {
		t.Fatalf("expected first provider active, got %q", f.Name())
	}

	first.ticks <- models.Tick{Symbol: "XAUUSD", Time: clock.now().Unix(), Bid: 2650, Ask: 2650.2}
	select {
	case got := <-out:
		if got.Symbol != "XAUUSD" || got.Bid <= 0 {
			t.Fatalf("bad forwarded tick: %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for forwarded tick")
	}

	clock.add(9 * time.Second)
	f.checkStale()
	if f.Name() != "p1" {
		t.Fatalf("must not switch before the 10s staleness threshold: %q", f.Name())
	}
	clock.add(2 * time.Second) // 11s since the last tick
	f.checkStale()
	if f.Name() != "p2" {
		t.Fatalf("expected switch at >10s staleness, active=%q", f.Name())
	}

	// The candle builder keeps one stable channel across the switch.
	select {
	case _, ok := <-out:
		if !ok {
			t.Fatal("output channel was closed during failover")
		}
	default:
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestFailoverSelectionOrderAndMinimumDwell(t *testing.T) {
	clock := &testClock{at: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	first := &stubProvider{name: "p1", ticks: make(chan models.Tick, 4), connectErr: errors.New("down")}
	second := &stubProvider{name: "p2", ticks: make(chan models.Tick, 4), connectErr: errors.New("down"), subscribeErr: errors.New("rejected")}
	third := &stubProvider{name: "p3", ticks: make(chan models.Tick, 4)}
	f := newTestFailover(t, clock, first, second, third) // minActive defaults to 30s

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := f.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := f.Subscribe([]string{"XAUUSD"}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if f.Name() != "p3" {
		t.Fatalf("expected to skip failed p1/p2 and select p3, got %q", f.Name())
	}

	first.setErrors(nil, nil)
	second.setErrors(nil, nil)
	clock.add(11 * time.Second)
	f.checkStale()
	if f.Name() != "p3" {
		t.Fatalf("higher-priority provider probed before minimum dwell: %q", f.Name())
	}
	clock.add(20 * time.Second) // 31s on p3
	f.checkStale()
	if f.Name() != "p1" {
		t.Fatalf("expected retry of highest-priority p1, got %q", f.Name())
	}
	if first.connectCount() < 2 {
		t.Fatalf("p1 should have been retried, connects=%d", first.connectCount())
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestFailoverSwitchesWhenTickChannelCloses(t *testing.T) {
	clock := &testClock{at: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	first := &stubProvider{name: "p1", ticks: make(chan models.Tick, 4)}
	second := &stubProvider{name: "p2", ticks: make(chan models.Tick, 4)}
	f := newTestFailover(t, clock, first, second)
	f.minActive = 0

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := f.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if _, err := f.Subscribe([]string{"XAUUSD"}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	close(first.ticks) // simulate an upstream disconnect
	deadline := time.Now().Add(time.Second)
	for f.Name() != "p2" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if f.Name() != "p2" {
		t.Fatalf("expected immediate switch after channel close, active=%q", f.Name())
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
