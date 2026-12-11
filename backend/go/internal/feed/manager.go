// Package feed wires the selected market data provider to the candle builder,
// Redis PubSub and (optionally) batched tick persistence.
package feed

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/xau-signals/go-backend/internal/cache"
	"github.com/xau-signals/go-backend/internal/config"
	"github.com/xau-signals/go-backend/internal/feed/provider"
	"github.com/xau-signals/go-backend/internal/metrics"
	"github.com/xau-signals/go-backend/internal/models"
)

// TickSink receives every raw tick (typically the candle builder).
type TickSink interface {
	OnTick(models.Tick)
}

// TickSinkFunc adapts a function to TickSink.
type TickSinkFunc func(models.Tick)

func (f TickSinkFunc) OnTick(t models.Tick) { f(t) }

// TickStore persists raw ticks in batches.
type TickStore interface {
	InsertTicks(ctx context.Context, ticks []models.Tick) error
}

// Manager owns the provider lifecycle and fans ticks out to all sinks.
type Manager struct {
	cfg      *config.Config
	provider provider.Provider
	history  provider.Provider
	cache    *cache.Cache

	mu    sync.Mutex
	sinks []TickSink
	store TickStore

	ticks chan models.Tick
	once  sync.Once
	done  chan struct{}
}

// New builds a manager around the already-configured provider. Keeping that
// instance preserves callbacks and runtime options installed by the caller.
func New(cfg *config.Config, p provider.Provider, c *cache.Cache) *Manager {
	creds := credentialsFromConfig(cfg)
	// Twelve Data is the history/backfill source whenever a key is configured,
	// independent of which provider currently supplies live ticks.
	var history provider.Provider
	if creds.TwelveDataAPIKey != "" {
		if td, err := provider.New("twelvedata", creds); err == nil {
			history = td
		}
	}
	return &Manager{
		cfg: cfg, provider: p, history: history, cache: c,
		ticks: make(chan models.Tick, 512), done: make(chan struct{}),
	}
}

func credentialsFromConfig(cfg *config.Config) provider.Credentials {
	return provider.Credentials{
		Symbol:      cfg.Symbol,
		OandaAPIKey: cfg.OandaAPIKey, OandaAccountID: cfg.OandaAccountID, OandaEnv: cfg.OandaEnv,
		OandaAPIURL: cfg.OandaAPIURL, OandaStreamURL: cfg.OandaStreamURL,
		TwelveDataAPIKey: cfg.TwelveDataAPIKey, PythWSURL: cfg.PythWSURL,
		PolygonAPIKey: cfg.PolygonAPIKey, FinnhubAPIKey: cfg.FinnhubAPIKey,
		MT5BridgeURL:     cfg.MT5BridgeURL,
		FeedStaleSeconds: cfg.FeedStaleSeconds, FeedMinActiveSeconds: cfg.FeedMinActiveSeconds,
		FeedPollIntervalMS: cfg.FeedPollIntervalMS, FeedFailoverOrder: cfg.FeedFailoverOrder,
	}
}

// AddSink registers a tick consumer before Start is called.
func (m *Manager) AddSink(s TickSink) {
	if s == nil {
		return
	}
	m.mu.Lock()
	m.sinks = append(m.sinks, s)
	m.mu.Unlock()
}

// SetTickStore enables batched persistence of raw ticks.
func (m *Manager) SetTickStore(s TickStore) { m.store = s }

// Ticks exposes a copy of the stream for additional consumers.
func (m *Manager) Ticks() <-chan models.Tick { return m.ticks }

// ProviderName returns the active provider name for metrics and settings.
func (m *Manager) ProviderName() string {
	if m.provider == nil {
		return ""
	}
	return m.provider.Name()
}

// Start connects to the provider and begins the fan-out loop.
func (m *Manager) Start(ctx context.Context) error {
	if m.provider == nil {
		return fmt.Errorf("feed: no provider configured")
	}
	if err := m.provider.Connect(ctx); err != nil {
		return fmt.Errorf("feed: connect: %w", err)
	}
	raw, err := m.provider.Subscribe([]string{m.cfg.Symbol})
	if err != nil {
		return fmt.Errorf("feed: subscribe: %w", err)
	}
	go m.loop(ctx, raw)
	return nil
}

func (m *Manager) loop(ctx context.Context, raw <-chan models.Tick) {
	defer close(m.done)
	interval := time.Duration(m.cfg.TickBatchFlushMS) * time.Millisecond
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	pending := make([]models.Tick, 0, 256)
	flush := func() {
		if len(pending) == 0 || m.store == nil {
			pending = pending[:0]
			return
		}
		batch := append([]models.Tick(nil), pending...)
		pending = pending[:0]
		flushCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := m.store.InsertTicks(flushCtx, batch); err != nil {
			slog.Warn("tick batch insert failed", "count", len(batch), "error", err)
		}
		cancel()
	}
	for {
		select {
		case <-ctx.Done():
			flush()
			return
		case t, ok := <-raw:
			if !ok {
				flush()
				return
			}
			metrics.TicksTotal.Inc()
			if m.cache != nil {
				if err := m.cache.Publish(ctx, cache.ChannelTicks, t); err != nil {
					slog.Warn("tick publish failed", "error", err)
				}
			}
			m.mu.Lock()
			sinks := append([]TickSink(nil), m.sinks...)
			m.mu.Unlock()
			for _, sink := range sinks {
				sink.OnTick(t)
			}
			select {
			case m.ticks <- t:
			case <-ctx.Done():
				flush()
				return
			}
			pending = append(pending, t)
			if len(pending) >= 256 {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

// Backfill delegates historical data retrieval to the active provider.
func (m *Manager) Backfill(ctx context.Context, symbol, timeframe string, days int) ([]models.Candle, error) {
	if m.provider == nil {
		return nil, fmt.Errorf("feed: no provider configured")
	}
	if m.history != nil {
		return m.history.Backfill(ctx, symbol, timeframe, days)
	}
	return m.provider.Backfill(ctx, symbol, timeframe, days)
}

// Close stops the provider and waits for the fan-out loop to finish.
func (m *Manager) Close() error {
	var err error
	m.once.Do(func() {
		if m.provider != nil {
			err = m.provider.Close()
		}
		select {
		case <-m.done:
		case <-time.After(2 * time.Second):
			slog.Warn("feed fan-out did not stop within 2s")
		}
		// m.ticks is intentionally left open: consumers stop via context, and
		// closing here could race with an in-flight send from the loop.
	})
	return err
}
