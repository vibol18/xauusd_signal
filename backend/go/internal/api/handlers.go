package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xau-signals/go-backend/internal/auth"
	"github.com/xau-signals/go-backend/internal/config"
	"github.com/xau-signals/go-backend/internal/db"
	"github.com/xau-signals/go-backend/internal/engine"
	"github.com/xau-signals/go-backend/internal/models"
)

type server struct{ deps Deps }

func (s *server) queryInt(c *gin.Context, key string, fallback, max int) int {
	raw := c.Query(key)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fallback
	}
	if n > max {
		return max
	}
	return n
}

func (s *server) dbContext(c *gin.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(c.Request.Context(), 5*time.Second)
}

// GET /api/v1/candles
func (s *server) candles(c *gin.Context) {
	tf := strings.ToUpper(strings.TrimSpace(c.Query("timeframe")))
	if tf == "" {
		tf = models.TFM15
	}
	if !models.ValidTimeframe(tf) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported timeframe"})
		return
	}
	symbol := strings.TrimSpace(c.Query("symbol"))
	if symbol == "" {
		symbol = s.deps.Config.Symbol
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	limit := s.queryInt(c, "limit", 200, 5000)
	candles, err := s.deps.DB.GetCandles(ctx, symbol, tf, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "candle lookup failed"})
		return
	}
	c.JSON(http.StatusOK, candles)
}

// GET /api/v1/signals
func (s *server) signals(c *gin.Context) {
	ctx, cancel := s.dbContext(c)
	defer cancel()
	status := strings.ToUpper(strings.TrimSpace(c.Query("status")))
	if status != "" {
		switch status {
		case models.StatusPending, models.StatusOpen, models.StatusTP1, models.StatusTP2, models.StatusTP3,
			models.StatusClosed, models.StatusSL, models.StatusExpired, models.StatusRejected:
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported status"})
			return
		}
	}
	signals, err := s.deps.DB.QuerySignals(ctx, db.SignalQuery{
		Limit:     s.queryInt(c, "limit", 200, 5000),
		Status:    status,
		Timeframe: strings.ToUpper(strings.TrimSpace(c.Query("timeframe"))),
		Direction: strings.ToUpper(strings.TrimSpace(c.Query("direction"))),
		Level:     strings.ToUpper(strings.TrimSpace(c.Query("level"))),
		Mode:      strings.ToLower(strings.TrimSpace(c.Query("mode"))),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "signal lookup failed"})
		return
	}
	c.JSON(http.StatusOK, signals)
}

// GET /api/v1/no-trade
func (s *server) noTrade(c *gin.Context) {
	ctx, cancel := s.dbContext(c)
	defer cancel()
	tf := strings.ToUpper(strings.TrimSpace(c.Query("timeframe")))
	items, err := s.deps.DB.ListNoTradeFiltered(ctx, s.queryInt(c, "limit", 50, 500), tf)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "no-trade lookup failed"})
		return
	}
	c.JSON(http.StatusOK, items)
}

// GET /api/v1/recommendation?timeframe=M15
// Current BUY/SELL/HOLD chart stance per timeframe, derived from the AI engine.
func (s *server) recommendation(c *gin.Context) {
	if s.deps.Engine == nil {
		c.JSON(http.StatusOK, gin.H{"recommendations": []any{}})
		return
	}
	if tf := strings.ToUpper(strings.TrimSpace(c.Query("timeframe"))); tf != "" {
		rec, ok := s.deps.Engine.Recommendation(tf)
		if ok {
			c.JSON(http.StatusOK, rec)
			return
		}
		if s.deps.DB != nil {
			if fallback, found := s.fallbackRecommendation(c, tf); found {
				c.JSON(http.StatusOK, fallback)
				return
			}
		}
		c.JSON(http.StatusNotFound, gin.H{"error": "no recommendation for timeframe yet"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"recommendations": s.deps.Engine.Recommendations()})
}

var mlEnsembleRe = regexp.MustCompile(`(?i)buy\s+([0-9]+(?:\.[0-9]+)?)\s*/\s*sell\s+([0-9]+(?:\.[0-9]+)?)\s*/\s*noTrade\s+([0-9]+(?:\.[0-9]+)?)`)

func mlFromBreakdown(breakdown []models.ConceptScore, fallbackConf, confluence float64) (buy, sell, hold float64) {
	for _, item := range breakdown {
		if item.Concept == "ml.ensemble" {
			if m := mlEnsembleRe.FindStringSubmatch(item.Reason); len(m) == 4 {
				b, err1 := strconv.ParseFloat(m[1], 64)
				s, err2 := strconv.ParseFloat(m[2], 64)
				h, err3 := strconv.ParseFloat(m[3], 64)
				if err1 == nil && err2 == nil && err3 == nil {
					return b, s, h
				}
			}
		}
	}
	if confluence > 0 {
		return fallbackConf, 0, math.Max(0, 100-fallbackConf)
	}
	if confluence < 0 {
		return 0, fallbackConf, math.Max(0, 100-fallbackConf)
	}
	half := fallbackConf / 2
	return half, half, math.Max(0, 100-fallbackConf)
}

func (s *server) attachScanStatus(rec engine.Recommendation, tf string) engine.Recommendation {
	if s.deps.Engine == nil {
		return rec
	}
	st := s.deps.Engine.TimeframeScanStatus(tf)
	if st.LastScanTime > 0 {
		rec.LastScanTime = st.LastScanTime
	}
	rec.LatestCandleTime = st.LatestCandleTime
	rec.ScanLagCandles = st.LagCandles
	rec.ScanStale = st.Stale
	return rec
}

func (s *server) fallbackRecommendation(c *gin.Context, tf string) (engine.Recommendation, bool) {
	ctx, cancel := s.dbContext(c)
	defer cancel()
	minConf, minML := 70.0, 65.0
	if s.deps.Config != nil {
		if s.deps.Config.SignalMinConfluence > 0 {
			minConf = s.deps.Config.SignalMinConfluence
		}
		if s.deps.Config.SignalMinMLConfidence > 0 {
			minML = s.deps.Config.SignalMinMLConfidence
		}
	}
	var bestNT *models.NoTrade
	if items, err := s.deps.DB.ListNoTradeFiltered(ctx, 1, tf); err == nil && len(items) > 0 {
		bestNT = &items[0]
	}
	var bestSig *models.Signal
	if sigs, err := s.deps.DB.ListSignalsFiltered(ctx, 10, "", tf); err == nil {
		for i := range sigs {
			if sigs[i].Status != models.StatusRejected {
				bestSig = &sigs[i]
				break
			}
		}
	}
	if bestSig != nil && (bestNT == nil || bestSig.Time >= bestNT.Time) {
		mlConf := bestSig.ML.Confidence()
		return s.attachScanStatus(engine.Recommendation{
			Symbol:          bestSig.Symbol,
			Timeframe:       tf,
			Action:          bestSig.Direction,
			Confidence:      bestSig.Confidence,
			Confluence:      bestSig.Confluence,
			MLConfidence:    mlConf,
			MinConfluence:   minConf,
			MinMLConfidence: minML,
			MeetsThresholds: math.Abs(bestSig.Confluence) >= minConf && mlConf >= minML,
			Buy:             bestSig.ML.Buy,
			Sell:            bestSig.ML.Sell,
			Hold:            bestSig.ML.NoTrade,
			Reason:          strings.Join(bestSig.Reasons, "; "),
			LastScanTime:    bestSig.Time,
			UpdatedAt:       time.Unix(bestSig.Time, 0).UTC(),
		}, tf), true
	}
	if bestNT != nil {
		reason := ""
		if len(bestNT.Reasons) > 0 {
			reason = bestNT.Reasons[0]
		}
		buy, sell, hold := mlFromBreakdown(bestNT.Breakdown, bestNT.MLConfidence, bestNT.Confluence)
		return s.attachScanStatus(engine.Recommendation{
			Symbol:          bestNT.Symbol,
			Timeframe:       tf,
			Action:          "HOLD",
			Confidence:      math.Max(hold, bestNT.MLConfidence),
			Confluence:      bestNT.Confluence,
			MLConfidence:    bestNT.MLConfidence,
			MinConfluence:   minConf,
			MinMLConfidence: minML,
			MeetsThresholds: false,
			Buy:             buy,
			Sell:            sell,
			Hold:            hold,
			Reason:          reason,
			LastScanTime:    bestNT.Time,
			UpdatedAt:       time.Unix(bestNT.Time, 0).UTC(),
		}, tf), true
	}
	return engine.Recommendation{}, false
}

// GET /api/v1/stats
func (s *server) stats(c *gin.Context) {
	ctx, cancel := s.dbContext(c)
	defer cancel()
	mode := strings.ToLower(strings.TrimSpace(c.Query("mode")))
	if mode == "" {
		mode = "live"
	}
	var costPtr *float64
	if rawCost := strings.TrimSpace(c.Query("costPips")); rawCost != "" {
		if parsed, err := strconv.ParseFloat(rawCost, 64); err == nil && parsed >= 0 && parsed <= 500 {
			costPtr = &parsed
		}
	}
	stats, err := s.deps.DB.GetStatsFiltered(ctx, db.StatsFilter{
		Level:     strings.ToUpper(strings.TrimSpace(c.Query("level"))),
		Mode:      mode,
		Timeframe: strings.ToUpper(strings.TrimSpace(c.Query("timeframe"))),
		CostPips:  costPtr,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "stats lookup failed"})
		return
	}
	c.JSON(http.StatusOK, stats)
}

// GET /api/v1/rejections-summary?days=30
func (s *server) rejectionsSummary(c *gin.Context) {
	ctx, cancel := s.dbContext(c)
	defer cancel()
	days := s.queryInt(c, "days", 30, 365)
	summary, err := s.deps.DB.GetRejectionSummary(ctx, days)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "rejection summary unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"days": days, "rules": summary})
}

// GET /api/v1/calendar
func (s *server) calendar(c *gin.Context) {
	ctx, cancel := s.dbContext(c)
	defer cancel()
	events, err := s.deps.DB.ListEvents(ctx, s.queryInt(c, "limit", 100, 500))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "calendar lookup failed"})
		return
	}
	c.JSON(http.StatusOK, events)
}

// GET /api/v1/settings — public thresholds consumed by the dashboard.
func (s *server) settings(c *gin.Context) {
	cfg := s.deps.Config
	providerName := s.deps.ProviderName
	if s.deps.ProviderNameFn != nil {
		if active := s.deps.ProviderNameFn(); active != "" {
			providerName = active
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"version":               config.Version(),
		"symbol":                cfg.Symbol,
		"timeframes":            cfg.Timeframes,
		"marketDataProvider":    providerName,
		"minConfluence":         cfg.SignalMinConfluence,
		"minMlConfidence":       cfg.SignalMinMLConfidence,
		"newsBlockMinutes":      cfg.NewsBlockMinutes,
		"signalMinConfluence":   cfg.SignalMinConfluence,
		"signalMinMlConfidence": cfg.SignalMinMLConfidence,
		"llmNewsSentiment":      cfg.EnableLLMNewsSentiment,
	})
}

// POST /api/v1/auth/login
func (s *server) login(c *gin.Context) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	if req.Email == "" || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "email and password are required"})
		return
	}
	email := auth.NormalizeEmail(req.Email)
	ok, err := s.deps.Auth.Authenticate(c.Request.Context(), email, req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authentication unavailable"})
		return
	}
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials"})
		return
	}
	role := "viewer"
	if strings.EqualFold(email, s.deps.Config.DashboardUser) {
		role = "admin"
	}
	token, expires, err := s.deps.Auth.Issue(email, role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "token issuance failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token, "expiresAt": expires.UTC().Format(time.RFC3339)})
}

// POST /api/v1/auth/register — creates a viewer account and signs it in.
func (s *server) register(c *gin.Context) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	if err := s.deps.Auth.Register(c.Request.Context(), req.Email, req.Password); err != nil {
		status := http.StatusInternalServerError
		message := "registration unavailable"
		switch {
		case errors.Is(err, auth.ErrSignupDisabled):
			status, message = http.StatusForbidden, "signup is disabled"
		case errors.Is(err, auth.ErrEmailExists):
			status, message = http.StatusConflict, "email already registered"
		case errors.Is(err, auth.ErrInvalidEmail), errors.Is(err, auth.ErrInvalidPassword):
			status, message = http.StatusBadRequest, err.Error()
		}
		c.JSON(status, gin.H{"error": message})
		return
	}
	email := auth.NormalizeEmail(req.Email)
	token, expires, err := s.deps.Auth.Issue(email, "viewer")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "token issuance failed"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"token": token, "expiresAt": expires.UTC().Format(time.RFC3339),
		"user": gin.H{"email": email, "role": "viewer"},
	})
}

// POST /api/v1/auth/hash — JWT protected development helper.
func (s *server) hash(c *gin.Context) {
	var req struct {
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "password is required"})
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "hashing failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"hash": hash})
}

func (s *server) proxyAIPost(c *gin.Context, path string) {
	var req map[string]any
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	body, err := json.Marshal(req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 120*time.Second)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost,
		s.deps.Config.ServerURL()+path, bytes.NewReader(body))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "backtest request failed"})
		return
	}
	upstream.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(upstream)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "analysis service unavailable"})
		return
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "analysis response unreadable"})
		return
	}
	c.Data(resp.StatusCode, "application/json", data)
}

// POST /api/v1/backtest — thin proxy to the Python AI service so the browser
// only ever talks to the Go origin.
func (s *server) backtest(c *gin.Context) {
	s.proxyAIPost(c, "/backtest")
}

// POST /api/v1/backtest-trend — runs 6-month Trend label backtest per timeframe.
func (s *server) backtestTrend(c *gin.Context) {
	s.proxyAIPost(c, "/backtest-trend")
}

// POST /api/v1/push-subscribe — stores a browser Web Push subscription.
func (s *server) pushSubscribe(c *gin.Context) {
	var req struct {
		Endpoint string            `json:"endpoint"`
		Keys     map[string]string `json:"keys"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Endpoint == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "endpoint and keys are required"})
		return
	}
	ctx, cancel := s.dbContext(c)
	defer cancel()
	if err := s.deps.DB.SavePushSubscription(ctx, req.Endpoint, req.Keys["p256dh"], req.Keys["auth"]); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "subscription could not be saved"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "subscribed"})
}
