package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xau-signals/go-backend/internal/metrics"
	"github.com/xau-signals/go-backend/internal/models"
)

// Failover presents an ordered chain of providers as a single Provider. It
// watches the active source and switches when the channel closes or no tick
// arrives within staleAfter. Every switch is logged and counted.
type Failover struct {
	symbol        string
	providers     []Provider
	staleAfter    time.Duration
	minActive     time.Duration
	checkInterval time.Duration

	ticks       chan models.Tick
	ctx         context.Context
	cancel      context.CancelFunc
	symbols     []string
	active      int
	activeSince time.Time
	lastAttempt time.Time
	retryAt     []time.Time
	failures    []int
	lastTick    atomic.Int64
	now         func() time.Time
	started     bool
	once        sync.Once

	mu         sync.RWMutex
	switchMu   sync.Mutex
	pumpCancel context.CancelFunc
	wg         sync.WaitGroup
}

// NewFailover builds a failover chain. The first provider is tried first;
// providers that cannot connect are skipped.
func NewFailover(symbol string, staleAfter time.Duration, providers ...Provider) (*Failover, error) {
	if len(providers) == 0 {
		return nil, errors.New("failover: at least one provider is required")
	}
	if staleAfter <= 0 {
		staleAfter = 10 * time.Second
	}
	checkInterval := staleAfter / 3
	if checkInterval < 100*time.Millisecond {
		checkInterval = 100 * time.Millisecond
	}
	if checkInterval > 5*time.Second {
		checkInterval = 5 * time.Second
	}
	return &Failover{
		symbol: symbol, providers: providers, staleAfter: staleAfter,
		minActive:     30 * time.Second,
		checkInterval: checkInterval, ticks: make(chan models.Tick, 512), active: -1,
		now:     time.Now,
		retryAt: make([]time.Time, len(providers)), failures: make([]int, len(providers)),
	}, nil
}

// newAutoFailover assembles the configured provider chain. Providers without
// credentials are skipped; the free Pyth source is always available.
func newAutoFailover(c Credentials) (Provider, error) {
	order := c.FeedFailoverOrder
	if len(order) == 0 {
		order = []string{"oanda", "pyth", "twelvedata"}
	}
	staleAfter := time.Duration(c.FeedStaleSeconds) * time.Second
	if staleAfter <= 0 {
		staleAfter = 10 * time.Second
	}
	providers := make([]Provider, 0, len(order))
	for _, name := range order {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "twelvedata":
			if c.TwelveDataAPIKey == "" {
				slog.Warn("skipping twelvedata in failover chain: no API key")
				continue
			}
			providers = append(providers, newTwelveData(c))
		case "oanda":
			if c.OandaAPIKey == "" || c.OandaAccountID == "" {
				slog.Warn("skipping oanda in failover chain: missing token or account ID")
				continue
			}
			providers = append(providers, newOanda(c))
		case "pyth":
			providers = append(providers, newPyth(c))
		}
	}
	if len(providers) == 0 {
		return nil, errors.New("auto feed requires at least one configured source: set TWELVEDATA_API_KEY, OANDA_API_TOKEN and OANDA_ACCOUNT_ID, or keep the free pyth source")
	}
	f, err := NewFailover(c.Symbol, staleAfter, providers...)
	if err != nil {
		return nil, err
	}
	if c.FeedMinActiveSeconds > 0 {
		f.minActive = time.Duration(c.FeedMinActiveSeconds) * time.Second
	}
	return f, nil
}

func (f *Failover) Name() string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.active >= 0 && f.active < len(f.providers) {
		return f.providers[f.active].Name()
	}
	if len(f.providers) > 0 {
		return "failover(" + f.providers[0].Name() + ")"
	}
	return "failover"
}

func (f *Failover) setActive(index int) {
	f.mu.Lock()
	f.active = index
	f.activeSince = f.now()
	f.mu.Unlock()
}

func (f *Failover) Connect(ctx context.Context) error {
	if len(f.providers) == 0 {
		return errors.New("failover: no providers configured")
	}
	f.mu.Lock()
	if f.ctx != nil {
		f.mu.Unlock()
		return nil
	}
	f.ctx, f.cancel = context.WithCancel(ctx)
	f.mu.Unlock()
	f.lastTick.Store(f.now().UnixNano())

	for i, p := range f.providers {
		if err := p.Connect(f.ctx); err != nil {
			slog.Warn("feed provider connect failed", "provider", p.Name(), "error", err)
			continue
		}
		f.setActive(i)
		return nil
	}
	return errors.New("failover: no provider could connect")
}

func (f *Failover) Subscribe(symbols []string) (<-chan models.Tick, error) {
	f.mu.Lock()
	if f.ctx == nil {
		f.mu.Unlock()
		return nil, errors.New("failover: Connect must be called before Subscribe")
	}
	if len(symbols) == 0 {
		symbols = []string{f.symbol}
	}
	f.symbols = append([]string(nil), symbols...)
	if f.started {
		active := f.active
		f.mu.Unlock()
		if active < 0 {
			return nil, errors.New("failover: no active provider")
		}
		return f.ticks, nil
	}
	f.started = true
	active := f.active
	f.mu.Unlock()
	if active < 0 {
		return nil, errors.New("failover: no active provider")
	}
	raw, err := f.providers[active].Subscribe(symbols)
	if err != nil {
		return nil, err
	}
	f.startPump(raw)
	f.wg.Add(1)
	go f.watchdog(f.ctx)
	return f.ticks, nil
}

func (f *Failover) startPump(raw <-chan models.Tick) {
	f.mu.Lock()
	if f.pumpCancel != nil {
		f.pumpCancel()
	}
	ctx, cancel := context.WithCancel(f.ctx)
	f.pumpCancel = cancel
	f.mu.Unlock()
	f.wg.Add(1)
	go f.pump(ctx, raw)
}

func (f *Failover) pump(ctx context.Context, raw <-chan models.Tick) {
	defer f.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case t, ok := <-raw:
			if !ok {
				if ctx.Err() == nil {
					f.switchNext("disconnect")
				}
				return
			}
			if ctx.Err() != nil {
				return
			}
			f.lastTick.Store(f.now().UnixNano())
			select {
			case f.ticks <- t:
			case <-ctx.Done():
				return
			}
		}
	}
}

func (f *Failover) watchdog(ctx context.Context) {
	defer f.wg.Done()
	ticker := time.NewTicker(f.checkInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.checkStale()
		}
	}
}

// checkStale evaluates tick age once. It is separate from the watchdog loop
// so tests can advance a fake clock deterministically.
func (f *Failover) checkStale() {
	last := time.Unix(0, f.lastTick.Load())
	if last.IsZero() {
		return
	}
	elapsed := f.now().Sub(last)
	metrics.FeedLastTickAgeSeconds.Set(elapsed.Seconds())
	if elapsed > f.staleAfter {
		f.switchNext("stale")
	}
}

// switchNext connects and subscribes to the next available source. A failed
// attempt advances to the following source; after a full pass the watchdog
// waits another staleAfter before retrying the first one.
func (f *Failover) switchNext(reason string) {
	f.switchMu.Lock()
	defer f.switchMu.Unlock()
	if f.ctx == nil || f.ctx.Err() != nil {
		return
	}
	if reason != "disconnect" && !f.lastAttempt.IsZero() && f.now().Sub(f.lastAttempt) < f.staleAfter {
		return // avoid repeated probing/logging on every watchdog tick
	}
	f.lastAttempt = f.now()
	f.mu.RLock()
	fromIdx, symbols, providers := f.active, append([]string(nil), f.symbols...), f.providers
	activeSince := f.activeSince
	f.mu.RUnlock()
	from := "none"
	if fromIdx >= 0 && fromIdx < len(providers) {
		from = providers[fromIdx].Name()
	}
	// A source that is merely quiet keeps its slot for the minimum dwell time;
	// a dead channel/connection switches immediately. This stops flapping.
	if reason == "stale" && f.minActive > 0 && !activeSince.IsZero() && f.now().Sub(activeSince) < f.minActive {
		return
	}
	start := 0
	if fromIdx >= 0 {
		start = fromIdx + 1
	}
	now := f.now()
	for n := 0; n < len(providers); n++ {
		i := (start + n) % len(providers)
		if i == fromIdx || now.Before(f.retryAt[i]) {
			continue // recently failed source: back off before probing again
		}
		p := providers[i]
		backoff := time.Duration(f.failures[i]+1) * f.staleAfter
		if backoff > 2*time.Minute {
			backoff = 2 * time.Minute
		}
		fail := func(err error, phase string) {
			f.failures[i]++
			f.retryAt[i] = f.now().Add(backoff)
			slog.Warn("feed failover candidate unavailable", "provider", p.Name(),
				"phase", phase, "error", err, "retry_in", backoff.String())
		}
		if err := p.Connect(f.ctx); err != nil {
			fail(err, "connect")
			continue
		}
		raw, err := p.Subscribe(symbols)
		if err != nil {
			fail(err, "subscribe")
			continue
		}
		f.failures[i] = 0
		f.retryAt[i] = time.Time{}
		to := p.Name()
		f.setActive(i)
		f.lastTick.Store(f.now().UnixNano())
		f.startPump(raw)
		slog.Warn("feed failover: switched source", "from", from, "to", to,
			"reason", reason, "stale_after", f.staleAfter.String())
		metrics.FeedFailoversTotal.WithLabelValues(from, to, failoverReasonCategory(reason)).Inc()
		return
	}
	// A later watchdog pass will try again after the stale window / backoff.
	slog.Error("feed failover: no source available", "from", from, "reason", reason)
}

func failoverReasonCategory(reason string) string {
	switch {
	case strings.HasPrefix(reason, "stale"):
		return "stale"
	case reason == "disconnect":
		return "disconnect"
	default:
		return "connect_error"
	}
}

// Backfill tries every source in order and returns the first non-empty result.
func (f *Failover) Backfill(ctx context.Context, symbol, timeframe string, days int) ([]models.Candle, error) {
	var errs []error
	var last []models.Candle
	for _, p := range f.providers {
		candles, err := p.Backfill(ctx, symbol, timeframe, days)
		if err != nil {
			slog.Warn("feed backfill source failed", "provider", p.Name(), "error", err)
			errs = append(errs, fmt.Errorf("%s: %w", p.Name(), err))
			continue
		}
		if len(candles) > 0 {
			return candles, nil
		}
		last = candles
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return last, nil
}

func (f *Failover) Close() error {
	var errs []error
	f.once.Do(func() {
		f.mu.Lock()
		if f.cancel != nil {
			f.cancel()
		}
		if f.pumpCancel != nil {
			f.pumpCancel()
		}
		f.mu.Unlock()
		for _, p := range f.providers {
			if err := p.Close(); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", p.Name(), err))
			}
		}
		f.wg.Wait()
		close(f.ticks)
	})
	return errors.Join(errs...)
}
