// Command xau-server runs the Go backend of the XAUUSD signal platform.
//
// Usage:
//
//	xau-server                  start the service
//	xau-server hash [password]  print a bcrypt hash (reads stdin if no argument)
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/xau-signals/go-backend/internal/alerts"
	"github.com/xau-signals/go-backend/internal/api"
	"github.com/xau-signals/go-backend/internal/auth"
	"github.com/xau-signals/go-backend/internal/cache"
	"github.com/xau-signals/go-backend/internal/candle"
	"github.com/xau-signals/go-backend/internal/config"
	"github.com/xau-signals/go-backend/internal/db"
	"github.com/xau-signals/go-backend/internal/engine"
	"github.com/xau-signals/go-backend/internal/feed"
	"github.com/xau-signals/go-backend/internal/feed/provider"
	"github.com/xau-signals/go-backend/internal/market"
	"github.com/xau-signals/go-backend/internal/metrics"
	"github.com/xau-signals/go-backend/internal/models"
	"github.com/xau-signals/go-backend/internal/ws"
)

const (
	maxBackfillBars = 500
	startupAttempts = 30
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "hash":
			if err := runHash(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "hash:", err)
				os.Exit(1)
			}
			return
		case "migrate":
			if err := runMigrate(); err != nil {
				fmt.Fprintln(os.Stderr, "migrate:", err)
				os.Exit(1)
			}
			return
		case "help", "-h", "--help":
			fmt.Println("usage: xau-server [hash [password] | migrate]")
			return
		default:
			fmt.Fprintf(os.Stderr, "unknown command %q (try: xau-server hash [password])\n", os.Args[1])
			os.Exit(2)
		}
	}
	if err := run(); err != nil {
		slog.Error("server stopped with error", "error", err)
		os.Exit(1)
	}
}

// runMigrate applies the embedded schema without starting the server.
func runMigrate() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	database, err := db.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer database.Close()
	if err := database.Migrate(ctx); err != nil {
		return err
	}
	fmt.Println("migrations applied")
	return nil
}

// runHash prints a bcrypt hash of the given argument or stdin.
func runHash(args []string) error {
	password := ""
	if len(args) > 0 {
		password = strings.Join(args, " ")
	} else {
		data, err := io.ReadAll(bufio.NewReader(os.Stdin))
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
		password = strings.TrimSpace(string(data))
	}
	if password == "" {
		return errors.New("password must not be empty")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	fmt.Println(hash)
	return nil
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.SlogLevel()})))
	slog.Info("starting xau-server", "provider", cfg.MarketDataProvider, "symbol", cfg.Symbol,
		"timeframes", cfg.Timeframes, "env", cfg.AppEnv)
	slog.Info("TWELVEDATA_API_KEY key loaded", "loaded", cfg.TwelveDataAPIKey != "")
	metrics.Register(nil)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := retryDBUntilReady(ctx, 5*time.Second, func() (*db.DB, error) {
		return db.New(ctx, cfg.DatabaseURL)
	})
	if err != nil {
		return fmt.Errorf("database connection: %w", err)
	}
	defer database.Close()
	if err := database.Migrate(ctx); err != nil {
		return fmt.Errorf("migration: %w", err)
	}
	slog.Info("database ready and migrated")

	redisCache, err := retry(ctx, startupAttempts, 2*time.Second, func() (*cache.Cache, error) {
		return cache.New(ctx, cfg.RedisURL)
	})
	if err != nil {
		return fmt.Errorf("redis connection: %w", err)
	}
	defer redisCache.Close()
	if err := redisCache.EnsureStreamGroup(ctx); err != nil {
		slog.Warn("signal stream group creation failed", "error", err)
	}

	var reportIssue = func(string) {}
	creds := provider.Credentials{
		Symbol: cfg.Symbol, OandaAPIKey: cfg.OandaAPIKey, OandaAccountID: cfg.OandaAccountID,
		OandaEnv: cfg.OandaEnv, OandaAPIURL: cfg.OandaAPIURL, OandaStreamURL: cfg.OandaStreamURL,
		TwelveDataAPIKey: cfg.TwelveDataAPIKey, PythWSURL: cfg.PythWSURL,
		PolygonAPIKey: cfg.PolygonAPIKey, FinnhubAPIKey: cfg.FinnhubAPIKey,
		MT5BridgeURL: cfg.MT5BridgeURL, 		FeedStaleSeconds: cfg.FeedStaleSeconds,
		FeedPollIntervalMS: cfg.FeedPollIntervalMS,
		FeedFailoverOrder: cfg.FeedFailoverOrder, FeedMinActiveSeconds: cfg.FeedMinActiveSeconds,
		OnIssue: func(reason string) { reportIssue(reason) },
	}
	priceProvider, err := provider.New(cfg.MarketDataProvider, creds)
	startupIssue := ""
	if err != nil {
		// Keep the dashboard alive with the keyless real-market feed instead of
		// failing startup when a keyed provider is misconfigured.
		startupIssue = "No data: " + err.Error() + "; using keyless public feed"
		slog.Warn("configured feed unavailable; falling back to public", "error", err)
		priceProvider, err = provider.New("public", creds)
		if err != nil {
			return err
		}
	}

	store := candle.NewStore(cfg.Symbol, 4000)
	builder := candle.New(cfg.Symbol, cfg.Timeframes, store, 256)
	priceGuard := market.New(cfg.Symbol,
		time.Duration(cfg.MarketStaleSeconds)*time.Second, cfg.MarketMaxDriftPct, priceProvider.Name())
	priceGuard.SetCrossCheck(cfg.CrossCheckURL)
	if startupIssue != "" {
		priceGuard.SetIssue(startupIssue)
	}
	reportIssue = priceGuard.SetIssue
	manager := feed.New(cfg, priceProvider, redisCache)
	manager.AddSink(builder)
	manager.AddSink(priceGuard)
	manager.SetTickStore(database)
	go priceGuard.Start(ctx)

	dispatcher := alerts.New(cfg, database)
	hub := ws.NewHub()
	broadcaster := ws.NewRedisBroadcaster(redisCache)
	tracker := engine.NewTracker(database, redisCache, broadcaster)
	if err := tracker.Seed(ctx); err != nil {
		slog.Warn("tracker seed failed", "error", err)
	}
	seedEconomicCalendar(ctx, database)
	analyzer := engine.New(cfg, engine.Deps{
		Store: database, Publisher: redisCache, Alerter: dispatcher,
		Hub: broadcaster, Candles: store, Tracker: tracker,
		PriceGuard: priceGuard, CandleStore: database,
	})
	if items, err := database.ListNoTrade(ctx, 200); err == nil {
		for _, item := range items {
			analyzer.RecordSeededScan(item.Timeframe, item.Time)
		}
	}
	if sigs, err := database.ListSignals(ctx, 100, ""); err == nil {
		for _, s := range sigs {
			analyzer.RecordSeededScan(s.Timeframe, s.Time)
		}
	}

	manager.AddSink(feed.TickSinkFunc(func(tick models.Tick) {
		if err := tracker.OnTick(ctx, tick); err != nil {
			slog.Warn("live tick tracker failed", "error", err)
		}
	}))
	if err := manager.Start(ctx); err != nil {
		return fmt.Errorf("feed start: %w", err)
	}
	go hub.Run(ctx)
	go func() {
		if err := hub.SubscribeRedis(ctx, redisCache); err != nil && ctx.Err() == nil {
			slog.Warn("ws redis subscriber stopped", "error", err)
		}
	}()
	go func() {
		if err := hub.SubscribeTicks(ctx, redisCache); err != nil && ctx.Err() == nil {
			slog.Warn("ws tick subscriber stopped", "error", err)
		}
	}()
	// Push a fresh price snapshot on every tick (coalesced to at most one per
	// PRICE_BROADCAST_MS) plus a slow heartbeat so staleness still propagates
	// when the feed goes quiet.
	priceUpdates := make(chan struct{}, 1)
	manager.AddSink(feed.TickSinkFunc(func(models.Tick) {
		select {
		case priceUpdates <- struct{}{}:
		default:
		}
	}))
	go func() {
		interval := time.Duration(cfg.PriceBroadcastMS) * time.Millisecond
		if interval <= 0 {
			interval = 100 * time.Millisecond
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		broadcast := func() {
			broadcaster.Broadcast(models.WSMessage{Type: "price", Data: priceGuard.Status()})
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-priceUpdates:
				broadcast()
			case <-ticker.C:
				broadcast()
			}
		}
	}()
	go func() {
		if err := builder.Run(ctx, manager.Ticks()); err != nil && ctx.Err() == nil {
			slog.Warn("candle builder stopped", "error", err)
		}
	}()
	go func() {
		if err := analyzer.Run(ctx, builder.Candles()); err != nil && ctx.Err() == nil {
			slog.Warn("analysis engine stopped", "error", err)
		}
	}()
	go backfill(ctx, cfg, manager, builder, database, analyzer)

	router := api.New(api.Deps{
		Config: cfg, DB: database, Cache: redisCache,
		Auth: auth.New(cfg, database), Hub: hub, ProviderName: manager.ProviderName(),
		ProviderNameFn: manager.ProviderName, PriceGuard: priceGuard, Candles: store,
		Engine: analyzer,
	})
	httpServer := &http.Server{
		Addr: cfg.HTTPAddr, Handler: router, ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() {
		slog.Info("HTTP server listening", "addr", cfg.HTTPAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case <-ctx.Done():
		slog.Info("shutdown signal received")
	case err := <-serveErr:
		stop()
		return fmt.Errorf("http server: %w", err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		slog.Warn("graceful HTTP shutdown failed", "error", err)
	}
	if err := manager.Close(); err != nil {
		slog.Warn("feed close failed", "error", err)
	}
	slog.Info("server shut down cleanly")
	return nil
}

// backfill loads historical candles for every timeframe at startup. It is
// asynchronous so the HTTP API becomes available immediately.
func backfill(ctx context.Context, cfg *config.Config, manager *feed.Manager, builder *candle.Builder, database *db.DB, analyzer *engine.Engine) {
	for _, tf := range models.CanonicalTimeframes() {
		if ctx.Err() != nil {
			return
		}
		candles, err := manager.Backfill(ctx, cfg.Symbol, tf, cfg.BackfillDays)
		if err != nil {
			slog.Warn("backfill failed", "timeframe", tf, "error", err)
			continue
		}
		if len(candles) > maxBackfillBars {
			candles = candles[len(candles)-maxBackfillBars:]
		}
		builder.MergeBackfill(candles)
		if len(candles) > 0 {
			writeCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
			if err := database.UpsertCandles(writeCtx, candles); err != nil {
				slog.Warn("backfill persistence failed", "timeframe", tf, "error", err)
			}
			cancel()
		}
		slog.Info("backfill complete", "timeframe", tf, "candles", len(candles))
	}
	if analyzer != nil {
		analyzer.SeedHistoricalTrendSignals(ctx)
		analyzer.CatchUpLatestClosed(ctx)
	}
}

// retryDBUntilReady keeps retrying database connection every interval so the
// backend prints a clear message instead of exiting in a crash loop when MariaDB is stopped.
func retryDBUntilReady(ctx context.Context, interval time.Duration, fn func() (*db.DB, error)) (*db.DB, error) {
	attempt := 0
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		attempt++
		database, err := fn()
		if err == nil {
			return database, nil
		}
		slog.Warn("MariaDB unreachable — check that XAMPP MySQL (or localdb profile) is running; retrying",
			"attempt", attempt, "retryEvery", interval.String(), "error", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(interval):
		}
	}
}

// retry calls fn with exponential backoff until it succeeds, ctx is cancelled
// or attempts are exhausted.
func retry[T any](ctx context.Context, attempts int, initial time.Duration, fn func() (T, error)) (T, error) {
	var zero T
	var lastErr error
	delay := initial
	for i := 1; i <= attempts; i++ {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		value, err := fn()
		if err == nil {
			return value, nil
		}
		lastErr = err
		slog.Warn("connection attempt failed", "attempt", i, "of", attempts, "error", err)
		if i == attempts {
			break
		}
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
		if delay > 10*time.Second {
			delay = 10 * time.Second
		}
	}
	return zero, lastErr
}

// seedEconomicCalendar loads the bundled high-impact event list. It is a
// fallback for deployments without a calendar vendor; replacing the JSON file
// (or inserting events directly) is all that is needed to keep it current.
func seedEconomicCalendar(ctx context.Context, database *db.DB) {
	const path = "config/economic_events.json"
	raw, err := os.ReadFile(path)
	if err != nil {
		slog.Warn("economic calendar seed not found; news filter will have no events", "path", path)
		return
	}
	var events []models.EconomicEvent
	if err := json.Unmarshal(raw, &events); err != nil {
		slog.Warn("economic calendar seed invalid", "error", err)
		return
	}
	inserted := 0
	for _, e := range events {
		if e.Time == 0 || e.Title == "" {
			continue
		}
		if err := database.UpsertEconomicEvent(ctx, e); err != nil {
			slog.Warn("economic event insert failed", "title", e.Title, "error", err)
			continue
		}
		inserted++
	}
	slog.Info("economic calendar seeded", "events", inserted)
}
