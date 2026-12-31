// Package config loads all runtime settings from environment variables.
// Every variable present in the repository's .env.example is represented here
// with a production-sensible default.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// BuildVersion identifies the compiled server build (overridable via -ldflags or BUILD_VERSION).
var BuildVersion = "1.0.0"
var startedAt = time.Now().UTC().Format(time.RFC3339)

// StartedAt returns the UTC startup timestamp of this process.
func StartedAt() string {
	return startedAt
}

// Version returns the active build/reload stamp (base+git_sha@started_at).
func Version() string {
	if v := strings.TrimSpace(os.Getenv("BUILD_VERSION")); v != "" {
		return v
	}
	sha := strings.TrimSpace(os.Getenv("GIT_SHA"))
	if sha == "" {
		sha = "dev"
	}
	return fmt.Sprintf("%s+%s@%s", BuildVersion, sha, startedAt)
}

// Config is the complete runtime configuration of the backend.
type Config struct {
	// Storage and service wiring.
	DatabaseURL  string
	RedisURL     string
	AIServiceURL string
	HTTPAddr     string
	AppEnv       string

	// Market data.
	MarketDataProvider   string
	Symbol               string
	Timeframes           []string
	BackfillDays         int
	TickBatchFlushMS     int
	FeedStaleSeconds     int
	FeedMinActiveSeconds int
	FeedPollIntervalMS   int
	PriceBroadcastMS     int
	FeedFailoverOrder    []string
	MarketStaleSeconds   int
	MarketMaxDriftPct    float64
	CrossCheckURL        string

	// Provider credentials (only the selected provider needs its key).
	OandaAPIKey      string
	OandaAccountID   string
	OandaEnv         string
	OandaAPIURL      string
	OandaStreamURL   string
	TwelveDataAPIKey string
	PythWSURL        string
	PolygonAPIKey    string
	FinnhubAPIKey    string
	MT5BridgeURL     string

	// Analysis thresholds and signal quality controls.
	SignalMinConfluence     float64
	SignalMinMLConfidence   float64
	SignalConfluenceLevel   string `json:"signalConfluenceLevel"`   // STRONG, MEDIUM, EARLY, WATCH
	SignalMLConfidenceLevel string `json:"signalMLConfidenceLevel"` // STRONG, MEDIUM, EARLY, WATCH
	SessionFilter           string `json:"sessionFilter"`           // "none" | "london" | "new_york" | "asian" | "london_new_york_asian"
	NewsBlockMinutes        int
	NewsWarnMinutes         int
	AnalysisTimeframes      []string
	SignalCooldownMinutes   int
	SignalMaxAgeMinutes     int

	// Optional LLM news sentiment (owned by the AI service, mirrored here).
	EnableLLMNewsSentiment bool
	LLMAPIKey              string
	LLMAPIURL              string
	LLMModel               string
	AIAutoRetrain          bool
	RetrainCron            string
	ConceptWeightsJSON     string

	// Security.
	JWTSecret             string
	JWTTTLHours           int
	DashboardUser         string
	DashboardPasswordHash string
	EnableSignup          bool

	// Alert channels.
	TelegramBotToken       string
	TelegramChatID         string
	DiscordWebhookURL      string
	SMTPHost               string
	SMTPPort               int
	SMTPUser               string
	SMTPPass               string
	SMTPFrom               string
	AlertEmailTo           string
	LineChannelAccessToken string
	LineUserID             string
	WebPushVAPIDPublic     string
	WebPushVAPIDPrivate    string
	WebPushEndpoint        string

	// Operations.
	LogLevel       string
	MetricsEnabled bool
	CORSOrigin     string
}

// Load reads configuration from the environment and validates it.
func Load() (*Config, error) {
	c := &Config{
		DatabaseURL:            get("DATABASE_URL", derivedDatabaseURL()),
		RedisURL:               get("REDIS_URL", "redis://redis:6379/0"),
		AIServiceURL:           get("AI_SERVICE_URL", "http://python-ai:8000"),
		HTTPAddr:               get("HTTP_ADDR", ":8080"),
		AppEnv:                 strings.ToLower(get("APP_ENV", "development")),
		MarketDataProvider:     strings.ToLower(get("MARKET_DATA_PROVIDER", "twelvedata")),
		Symbol:                 strings.ToUpper(get("SYMBOL", "XAUUSD")),
		Timeframes:             parseCSV(get("TIMEFRAMES", "M1,M5,M15,M30,H1,H4,D1")),
		BackfillDays:           getInt("BACKFILL_DAYS", 30),
		TickBatchFlushMS:       getInt("TICK_BATCH_FLUSH_MS", 200),
		FeedStaleSeconds:       getInt("FEED_STALE_SECONDS", 10),
		FeedMinActiveSeconds:   getInt("FEED_MIN_ACTIVE_SECONDS", 30),
		FeedPollIntervalMS:     getInt("FEED_POLL_INTERVAL_MS", 1000),
		PriceBroadcastMS:       getInt("PRICE_BROADCAST_MS", 100),
		FeedFailoverOrder:      parseCSV(get("FEED_FAILOVER_ORDER", "twelvedata,oanda,pyth")),
		MarketStaleSeconds:     getInt("MARKET_STALE_SECONDS", 30),
		MarketMaxDriftPct:      getFloat("MARKET_MAX_DRIFT_PCT", 1.5),
		CrossCheckURL:          get("PRICE_CROSS_CHECK_URL", ""),
		OandaAPIKey:            getFirst("OANDA_API_TOKEN", "OANDA_API_KEY"),
		OandaAccountID:         get("OANDA_ACCOUNT_ID", ""),
		OandaEnv:               strings.ToLower(get("OANDA_ENV", "practice")),
		OandaAPIURL:            get("OANDA_API_URL", ""),
		OandaStreamURL:         get("OANDA_STREAM_URL", ""),
		TwelveDataAPIKey:       getFirst("TWELVEDATA_API_KEY", "TWELVE_DATA_API_KEY"),
		PythWSURL:              get("PYTH_WS_URL", ""),
		PolygonAPIKey:          get("POLYGON_API_KEY", ""),
		FinnhubAPIKey:          get("FINNHUB_API_KEY", ""),
		MT5BridgeURL:           get("MT5_BRIDGE_URL", ""),
		SignalMinConfluence:     getFloat("SIGNAL_MIN_CONFLUENCE", 70),
		SignalMinMLConfidence:   getFloat("SIGNAL_MIN_ML_CONFIDENCE", 65),
		SignalConfluenceLevel:   get("SIGNAL_CONFLUENCE_LEVEL", "STRONG"),
		SignalMLConfidenceLevel: get("SIGNAL_ML_CONFIDENCE_LEVEL", "STRONG"),
		SessionFilter:           strings.ToLower(get("SESSION_FILTER", "none")),
		NewsBlockMinutes:        getInt("NEWS_BLOCK_MINUTES", 30),
		NewsWarnMinutes:        getInt("NEWS_WARN_MINUTES", 120),
		AnalysisTimeframes:     parseCSV(get("ANALYSIS_TIMEFRAMES", "M15,H1,H4")),
		SignalCooldownMinutes:  getInt("SIGNAL_COOLDOWN_MINUTES", 15),
		SignalMaxAgeMinutes:    getInt("SIGNAL_MAX_AGE_MINUTES", 240),
		EnableLLMNewsSentiment: getBool("ENABLE_LLM_NEWS_SENTIMENT", false),
		LLMAPIKey:              get("LLM_API_KEY", ""),
		LLMAPIURL:              get("LLM_API_URL", "https://api.openai.com/v1/chat/completions"),
		LLMModel:               get("LLM_MODEL", "gpt-4o-mini"),
		AIAutoRetrain:          getBool("AI_AUTO_RETRAIN", true),
		RetrainCron:            get("RETRAIN_CRON", "0 3 * * 1"),
		ConceptWeightsJSON:     get("CONCEPT_WEIGHTS_JSON", ""),
		JWTSecret:              get("JWT_SECRET", "replace-with-a-long-random-secret"),
		JWTTTLHours:            getInt("JWT_TTL_HOURS", 24),
		DashboardUser:          get("DASHBOARD_USER", "admin"),
		DashboardPasswordHash:  get("DASHBOARD_PASSWORD_HASH", ""),
		EnableSignup:           getBool("ENABLE_SIGNUP", true),
		TelegramBotToken:       get("TELEGRAM_BOT_TOKEN", ""),
		TelegramChatID:         get("TELEGRAM_CHAT_ID", ""),
		DiscordWebhookURL:      get("DISCORD_WEBHOOK_URL", ""),
		SMTPHost:               get("SMTP_HOST", ""),
		SMTPPort:               getInt("SMTP_PORT", 587),
		SMTPUser:               get("SMTP_USER", ""),
		SMTPPass:               get("SMTP_PASS", ""),
		SMTPFrom:               get("SMTP_FROM", ""),
		AlertEmailTo:           get("ALERT_EMAIL_TO", ""),
		LineChannelAccessToken: get("LINE_CHANNEL_ACCESS_TOKEN", ""),
		LineUserID:             get("LINE_USER_ID", ""),
		WebPushVAPIDPublic:     get("WEB_PUSH_VAPID_PUBLIC", ""),
		WebPushVAPIDPrivate:    get("WEB_PUSH_VAPID_PRIVATE", ""),
		WebPushEndpoint:        get("WEB_PUSH_ENDPOINT", ""),
		LogLevel:               strings.ToLower(get("LOG_LEVEL", "info")),
		MetricsEnabled:         getBool("METRICS_ENABLED", true),
		CORSOrigin:             get("CORS_ORIGIN", "*"),
	}
	if _, explicit := os.LookupEnv("ANALYSIS_TIMEFRAMES"); !explicit {
		c.AnalysisTimeframes = defaultAnalysisTimeframes(c.Timeframes)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// defaultAnalysisTimeframes keeps M1, M5, M15, H1 and H4 active so fast
// closed-candle signals and higher-timeframe setups are both scanned immediately.
func defaultAnalysisTimeframes(timeframes []string) []string {
	preferred := map[string]struct{}{"M1": {}, "M5": {}, "M15": {}, "H1": {}, "H4": {}}
	out := make([]string, 0, len(preferred))
	for _, tf := range timeframes {
		if _, ok := preferred[tf]; ok {
			out = append(out, tf)
		}
	}
	if len(out) == 0 {
		return append([]string(nil), timeframes...)
	}
	return out
}

// Validate rejects unsafe or inconsistent settings, with stricter rules in
// production (APP_ENV=production).
func (c *Config) Validate() error {
	var errs []error
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if c.RedisURL == "" {
		errs = append(errs, errors.New("REDIS_URL is required"))
	}
	if c.AIServiceURL == "" {
		errs = append(errs, errors.New("AI_SERVICE_URL is required"))
	}
	if c.Symbol == "" {
		errs = append(errs, errors.New("SYMBOL is required"))
	}
	if len(c.Timeframes) == 0 {
		errs = append(errs, errors.New("TIMEFRAMES must contain at least one timeframe"))
	}
	for _, tf := range c.Timeframes {
		if _, err := timeframeSeconds(tf); err != nil {
			errs = append(errs, fmt.Errorf("TIMEFRAMES: %w", err))
		}
	}
	if c.BackfillDays < 0 || c.BackfillDays > 3650 {
		errs = append(errs, errors.New("BACKFILL_DAYS must be between 0 and 3650"))
	}
	if c.TickBatchFlushMS < 0 {
		errs = append(errs, errors.New("TICK_BATCH_FLUSH_MS must be >= 0"))
	}
	if c.FeedStaleSeconds < 2 || c.FeedStaleSeconds > 300 {
		errs = append(errs, errors.New("FEED_STALE_SECONDS must be between 2 and 300"))
	}
	if c.FeedMinActiveSeconds < 0 || c.FeedMinActiveSeconds > 300 {
		errs = append(errs, errors.New("FEED_MIN_ACTIVE_SECONDS must be between 0 and 300"))
	}
	if c.FeedPollIntervalMS < 100 || c.FeedPollIntervalMS > 60000 {
		errs = append(errs, errors.New("FEED_POLL_INTERVAL_MS must be between 100 and 60000"))
	}
	if c.PriceBroadcastMS < 0 || c.PriceBroadcastMS > 5000 {
		errs = append(errs, errors.New("PRICE_BROADCAST_MS must be between 0 and 5000"))
	}
	if c.MarketStaleSeconds < 15 || c.MarketStaleSeconds > 300 {
		errs = append(errs, errors.New("MARKET_STALE_SECONDS must be between 15 and 300"))
	}
	if c.MarketMaxDriftPct <= 0 || c.MarketMaxDriftPct > 10 {
		errs = append(errs, errors.New("MARKET_MAX_DRIFT_PCT must be between 0 and 10"))
	}
	switch c.MarketDataProvider {
	case "auto", "public", "keyless", "oanda", "twelvedata", "pyth", "finnhub", "polygon", "mt5":
	default:
		errs = append(errs, fmt.Errorf("MARKET_DATA_PROVIDER: unsupported provider %q", c.MarketDataProvider))
	}
	if len(c.FeedFailoverOrder) == 0 {
		errs = append(errs, errors.New("FEED_FAILOVER_ORDER must contain at least one provider"))
	}
	for _, name := range c.FeedFailoverOrder {
		switch strings.ToLower(name) {
		case "twelvedata", "oanda", "pyth":
		default:
			errs = append(errs, fmt.Errorf("FEED_FAILOVER_ORDER: unsupported provider %q (want twelvedata, oanda or pyth)", name))
		}
	}
	if c.SignalMinConfluence < 0 || c.SignalMinConfluence > 100 {
		errs = append(errs, errors.New("SIGNAL_MIN_CONFLUENCE must be between 0 and 100"))
	}
	if c.SignalMinMLConfidence < 0 || c.SignalMinMLConfidence > 100 {
		errs = append(errs, errors.New("SIGNAL_MIN_ML_CONFIDENCE must be between 0 and 100"))
	}
	validLevels := map[string]bool{"STRONG": true, "MEDIUM": true, "EARLY": true, "WATCH": true}
	if !validLevels[c.SignalConfluenceLevel] {
		errs = append(errs, errors.New("SIGNAL_CONFLUENCE_LEVEL must be one of STRONG, MEDIUM, EARLY, WATCH"))
	}
	if !validLevels[c.SignalMLConfidenceLevel] {
		errs = append(errs, errors.New("SIGNAL_ML_CONFIDENCE_LEVEL must be one of STRONG, MEDIUM, EARLY, WATCH"))
	}
	validSessions := map[string]bool{"none": true, "london": true, "new_york": true, "asian": true, "london_new_york_asian": true}
	if !validSessions[c.SessionFilter] {
		errs = append(errs, errors.New("SESSION_FILTER must be one of: none, london, new_york, asian, london_new_york_asian"))
	}
	if c.NewsBlockMinutes < 0 || c.NewsWarnMinutes < 0 {
		errs = append(errs, errors.New("news window minutes must be >= 0"))
	}
	if len(c.AnalysisTimeframes) == 0 {
		errs = append(errs, errors.New("ANALYSIS_TIMEFRAMES must contain at least one timeframe"))
	}
	for _, tf := range c.AnalysisTimeframes {
		if _, err := timeframeSeconds(tf); err != nil {
			errs = append(errs, fmt.Errorf("ANALYSIS_TIMEFRAMES: %w", err))
			continue
		}
		configured := false
		for _, candidate := range c.Timeframes {
			if strings.EqualFold(tf, candidate) {
				configured = true
				break
			}
		}
		if !configured {
			errs = append(errs, fmt.Errorf("ANALYSIS_TIMEFRAMES: %q is not in TIMEFRAMES", tf))
		}
	}
	if c.SignalCooldownMinutes < 0 || c.SignalCooldownMinutes > 360 {
		errs = append(errs, errors.New("SIGNAL_COOLDOWN_MINUTES must be between 0 and 360"))
	}
	if c.SignalMaxAgeMinutes < 0 || c.SignalMaxAgeMinutes > 10080 {
		errs = append(errs, errors.New("SIGNAL_MAX_AGE_MINUTES must be between 0 and 10080"))
	}
	if c.JWTTTLHours <= 0 {
		errs = append(errs, errors.New("JWT_TTL_HOURS must be > 0"))
	}
	if c.SMTPPort <= 0 || c.SMTPPort > 65535 {
		errs = append(errs, errors.New("SMTP_PORT is invalid"))
	}
	switch c.OandaEnv {
	case "practice", "live":
	default:
		errs = append(errs, errors.New("OANDA_ENV must be practice or live"))
	}
	switch c.AppEnv {
	case "development", "test", "staging", "production":
	default:
		errs = append(errs, errors.New("APP_ENV must be development, test, staging or production"))
	}
	if c.AppEnv == "production" {
		if c.JWTSecret == "" || strings.Contains(strings.ToLower(c.JWTSecret), "replace-with") || len(c.JWTSecret) < 32 {
			errs = append(errs, errors.New("JWT_SECRET must be a long random value in production"))
		}
		if c.DashboardPasswordHash == "" {
			errs = append(errs, errors.New("DASHBOARD_PASSWORD_HASH is required in production"))
		}
		if strings.Contains(c.DatabaseURL, "change-me") || strings.Contains(c.DatabaseURL, "xau_secret") {
			errs = append(errs, errors.New("DATABASE_URL must use a non-default password in production"))
		}
		oandaReady := c.OandaAPIKey != "" && c.OandaAccountID != ""
		if c.MarketDataProvider == "auto" && !oandaReady && c.TwelveDataAPIKey == "" {
			errs = append(errs, errors.New("MARKET_DATA_PROVIDER=auto requires OANDA_API_TOKEN/OANDA_ACCOUNT_ID or TWELVEDATA_API_KEY in production"))
		}
	}
	return errors.Join(errs...)
}

// SlogLevel maps LOG_LEVEL to a slog.Level. Unknown values fall back to info.
func (c *Config) SlogLevel() slog.Level {
	switch c.LogLevel {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// ServerURL returns the AI service base URL without a trailing slash.
func (c *Config) ServerURL() string { return strings.TrimRight(c.AIServiceURL, "/") }

func timeframeSeconds(tf string) (int64, error) {
	switch strings.ToUpper(strings.TrimSpace(tf)) {
	case "M1":
		return 60, nil
	case "M5":
		return 300, nil
	case "M15":
		return 900, nil
	case "M30":
		return 1800, nil
	case "H1":
		return 3600, nil
	case "H4":
		return 14400, nil
	case "D1":
		return 86400, nil
	default:
		return 0, fmt.Errorf("unsupported timeframe %q (want M1, M5, M15, M30, H1, H4 or D1)", tf)
	}
}

func derivedDatabaseURL() string {
	user := getFirst("MYSQL_USER", get("POSTGRES_USER", "xau"))
	pass := getFirst("MYSQL_PASSWORD", get("POSTGRES_PASSWORD", "xau_secret"))
	dbname := getFirst("MYSQL_DATABASE", get("POSTGRES_DB", "xau_signals"))
	port := getFirst("MYSQL_PORT", get("POSTGRES_PORT", "3306"))
	host := getFirst("MYSQL_HOST", get("POSTGRES_HOST", "127.0.0.1"))
	return fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&loc=UTC&charset=utf8mb4&multiStatements=true",
		user, pass, host, port, dbname)
}

// getFirst returns the first non-empty environment variable, allowing both
// current and legacy provider key names to coexist during migration.
func getFirst(key, fallbackKey string) string {
	if v := get(key, ""); v != "" {
		return v
	}
	return get(fallbackKey, "")
}

func get(key, fallback string) string {
	v, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	// Compose .env files allow inline comments; defensively strip them.
	if i := strings.Index(v, " #"); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

func getInt(key string, fallback int) int {
	v := get(key, "")
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func getFloat(key string, fallback float64) float64 {
	v := get(key, "")
	if v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fallback
	}
	return f
}

func getBool(key string, fallback bool) bool {
	v := strings.ToLower(get(key, ""))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func parseCSV(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
