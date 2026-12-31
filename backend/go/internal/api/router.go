// Package api exposes the documented HTTP routes and WebSocket endpoint.
package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/xau-signals/go-backend/internal/auth"
	"github.com/xau-signals/go-backend/internal/cache"
	"github.com/xau-signals/go-backend/internal/candle"
	"github.com/xau-signals/go-backend/internal/config"
	"github.com/xau-signals/go-backend/internal/db"
	"github.com/xau-signals/go-backend/internal/engine"
	"github.com/xau-signals/go-backend/internal/market"
	"github.com/xau-signals/go-backend/internal/ws"
)

// Deps contains the collaborators needed by the HTTP layer.
type Deps struct {
	Config         *config.Config
	DB             *db.DB
	Cache          *cache.Cache
	Auth           *auth.Authenticator
	Hub            *ws.Hub
	ProviderName   string
	ProviderNameFn func() string
	PriceGuard     *market.Guard
	Candles        *candle.Store
	Engine         *engine.Engine
}

// New builds the fully configured Gin engine.
func New(d Deps) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery(), requestID(), cors(d.Config.CORSOrigin), rateLimit(100, time.Minute))
	s := &server{deps: d}

	r.GET("/health", s.health)
	if d.Config.MetricsEnabled {
		r.GET("/metrics", gin.WrapH(promhttp.Handler()))
	}
	r.GET("/ws", d.Hub.Handler())

	v1 := r.Group("/api/v1")
	{
		v1.GET("/candles", s.candles)
		v1.GET("/signals", s.signals)
		v1.GET("/no-trade", s.noTrade)
		v1.GET("/rejections-summary", s.rejectionsSummary)
		v1.GET("/recommendation", s.recommendation)
		v1.GET("/stats", s.stats)
		v1.GET("/calendar", s.calendar)
		v1.GET("/settings", s.settings)
		v1.POST("/auth/login", s.login)
		v1.POST("/auth/register", s.register)
		v1.POST("/auth/hash", d.Auth.Middleware(), s.hash)
		v1.POST("/backtest", d.Auth.Middleware(), s.backtest)
		v1.POST("/backtest-trend", s.backtestTrend)
		v1.POST("/push-subscribe", s.pushSubscribe)

		// User chart drawings and saved layouts (JWT protected, owner-scoped).
		drawings := v1.Group("/drawings", d.Auth.Middleware())
		{
			drawings.GET("", s.listDrawings)
			drawings.POST("", s.saveDrawing)
			drawings.POST("/bulk", s.bulkSaveDrawings)
			drawings.GET("/export", s.exportDrawings)
			drawings.POST("/import", s.importDrawings)
			drawings.PUT("/:id", s.updateDrawing)
			drawings.DELETE("/:id", s.deleteDrawing)
		}
		layouts := v1.Group("/layouts", d.Auth.Middleware())
		{
			layouts.GET("", s.listLayouts)
			layouts.POST("", s.saveLayout)
			layouts.PUT("/:id", s.saveLayout)
			layouts.DELETE("/:id", s.deleteLayout)
		}
	}
	return r
}

func requestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader("X-Request-ID")
		if id == "" {
			id = uuid.NewString()
		}
		c.Header("X-Request-ID", id)
		c.Set("requestID", id)
		c.Next()
	}
}

// cors implements configurable CORS with preflight handling.
func cors(origin string) gin.HandlerFunc {
	allowed := origin
	if allowed == "" {
		allowed = "*"
	}
	return func(c *gin.Context) {
		reqOrigin := c.GetHeader("Origin")
		if allowed == "*" {
			c.Header("Access-Control-Allow-Origin", "*")
		} else if reqOrigin != "" && originMatches(allowed, reqOrigin) {
			c.Header("Access-Control-Allow-Origin", reqOrigin)
			c.Header("Vary", "Origin")
		}
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func originMatches(allowed, origin string) bool {
	for _, o := range strings.Split(allowed, ",") {
		if strings.TrimSpace(o) == "*" || strings.TrimSpace(o) == origin {
			return true
		}
	}
	return false
}

// token bucket rate limiter: 100 requests per IP per minute.
func rateLimit(limit int, window time.Duration) gin.HandlerFunc {
	type bucket struct {
		mu     sync.Mutex
		tokens float64
		last   time.Time
	}
	var buckets sync.Map
	refill := float64(limit) / window.Seconds()
	return func(c *gin.Context) {
		ip := c.ClientIP()
		now := time.Now()
		value, _ := buckets.LoadOrStore(ip, &bucket{tokens: float64(limit), last: now})
		b := value.(*bucket)
		b.mu.Lock()
		b.tokens += now.Sub(b.last).Seconds() * refill
		if b.tokens > float64(limit) {
			b.tokens = float64(limit)
		}
		b.last = now
		allowed := b.tokens >= 1
		if allowed {
			b.tokens--
		}
		b.mu.Unlock()
		if !allowed {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "rate limit exceeded"})
			return
		}
		c.Next()
	}
}

// health checks are deliberately best-effort for the AI service so that a
// transient AI failure does not make the backend container look dead.
func (s *server) health(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	checks := map[string]string{"db": "ok", "redis": "ok", "ai": "ok"}
	code := http.StatusOK
	if err := s.deps.DB.Ping(ctx); err != nil {
		checks["db"] = err.Error()
		code = http.StatusServiceUnavailable
	}
	if err := s.deps.Cache.Ping(ctx); err != nil {
		checks["redis"] = err.Error()
		code = http.StatusServiceUnavailable
	}
	aiCtx, aiCancel := context.WithTimeout(ctx, 2*time.Second)
	defer aiCancel()
	req, err := http.NewRequestWithContext(aiCtx, http.MethodGet, s.deps.Config.ServerURL()+"/health", nil)
	if err == nil {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			checks["ai"] = err.Error()
		} else {
			resp.Body.Close()
			if resp.StatusCode >= 400 {
				checks["ai"] = resp.Status
			}
		}
	} else {
		checks["ai"] = err.Error()
	}
	status := "ok"
	if code != http.StatusOK || checks["ai"] != "ok" {
		status = "degraded"
	}
	marketData := market.Status{
		Symbol: s.deps.Config.Symbol, State: "connecting", Healthy: false,
		Reason: "No data: backend offline",
	}
	if s.deps.PriceGuard != nil {
		marketData = s.deps.PriceGuard.Status()
	}
	providerName := s.deps.ProviderName
	if s.deps.ProviderNameFn != nil {
		if active := s.deps.ProviderNameFn(); active != "" {
			providerName = active
		}
	}
	bars := gin.H{}
	if s.deps.Candles != nil {
		for _, tf := range s.deps.Config.Timeframes {
			bars[tf] = len(s.deps.Candles.Recent(tf, 5000))
		}
	}
	// Engine status and heartbeat
	engineStatus := "stopped"
	engineLastRun := "--:--"
	engineBuyScore := 0
	engineSellScore := 0
	var scanStatus []engine.TimeframeScanStatus
	staleScanWarnings := []string{}
	if s.deps.Engine != nil {
		snap := s.deps.Engine.Snapshot()
		if snap.Running {
			engineStatus = "running"
		}
		if !snap.LastRun.IsZero() {
			engineLastRun = snap.LastRun.UTC().Format("15:04") + " UTC"
		}
		engineBuyScore = int(snap.BuyScore)
		engineSellScore = int(snap.SellScore)
		scanStatus = s.deps.Engine.ScanStatus()
		for _, st := range scanStatus {
			if st.Stale {
				staleScanWarnings = append(staleScanWarnings, st.Timeframe)
			}
		}
	}

	c.JSON(code, gin.H{
		"status":           status,
		"version":          config.Version(),
		"startedAt":        config.StartedAt(),
		"checks":           checks,
		"service":          "go-backend",
		"provider":         providerName,
		"dataSource":       "bitfinex:tXAUT:USD",
		"providerStatus":   marketData.State,
		"lastTickTime":     marketData.UpdatedAt,
		"lastPrice":        marketData.Price,
		"barsByTf":         bars,
		"barsLoadedPerTimeframe": bars,
		"marketData":       marketData,
		"engine":           engineStatus,
		"lastRun":          engineLastRun,
		"buyScore":         engineBuyScore,
		"sellScore":        engineSellScore,
		"scanStatus":       scanStatus,
		"staleScanWarnings": staleScanWarnings,
	})
}
