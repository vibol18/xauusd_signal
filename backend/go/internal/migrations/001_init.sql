-- XAUUSD signal platform schema (MariaDB / XAMPP MySQL)
-- Applied idempotently by the Go backend on startup.

-- Raw ticks -----------------------------------------------------------------
CREATE TABLE IF NOT EXISTS ticks (
    time        DATETIME NOT NULL,
    symbol      VARCHAR(64) NOT NULL,
    bid         DOUBLE PRECISION NOT NULL,
    ask         DOUBLE PRECISION NOT NULL,
    volume      DOUBLE PRECISION
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE INDEX IF NOT EXISTS ticks_symbol_time_idx ON ticks (symbol, time DESC);

-- Candles ------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS candles (
    time        DATETIME NOT NULL,
    symbol      VARCHAR(64) NOT NULL,
    timeframe   VARCHAR(16) NOT NULL,
    open        DOUBLE PRECISION NOT NULL,
    high        DOUBLE PRECISION NOT NULL,
    low         DOUBLE PRECISION NOT NULL,
    close       DOUBLE PRECISION NOT NULL,
    volume      DOUBLE PRECISION NOT NULL DEFAULT 0,
    closed      TINYINT(1) NOT NULL DEFAULT 1,
    UNIQUE (time, symbol, timeframe)
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE INDEX IF NOT EXISTS candles_lookup_idx ON candles (symbol, timeframe, time DESC);

-- Signals ------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS signals (
    id              VARCHAR(64) PRIMARY KEY,
    symbol          VARCHAR(64) NOT NULL,
    direction       VARCHAR(8) NOT NULL CHECK (direction IN ('BUY','SELL')),
    timeframe       VARCHAR(16) NOT NULL,
    entry           DOUBLE PRECISION NOT NULL,
    sl              DOUBLE PRECISION NOT NULL,
    tp1             DOUBLE PRECISION NOT NULL,
    tp2             DOUBLE PRECISION NOT NULL,
    tp3             DOUBLE PRECISION NOT NULL,
    rr              DOUBLE PRECISION NOT NULL,
    confidence      DOUBLE PRECISION NOT NULL,
    confluence      DOUBLE PRECISION NOT NULL,
    session         VARCHAR(32) NOT NULL,
    reasons         JSON NOT NULL DEFAULT ('[]'),
    why_not         JSON NOT NULL DEFAULT ('[]'),
    breakdown       JSON NOT NULL DEFAULT ('[]'),
    ml              JSON NOT NULL DEFAULT ('{}'),
    status          VARCHAR(16) NOT NULL DEFAULT 'OPEN',
    outcome_pips    DOUBLE PRECISION NOT NULL DEFAULT 0,
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    closed_at       DATETIME
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE INDEX IF NOT EXISTS signals_lookup_idx ON signals (created_at DESC, symbol, timeframe);
CREATE INDEX IF NOT EXISTS signals_status_idx ON signals (status);

-- One current result row per signal. The signals table keeps the immutable
-- trade plan; this table is updated tick by tick as TP/SL levels are touched.
CREATE TABLE IF NOT EXISTS signal_results (
    signal_id           VARCHAR(64) PRIMARY KEY REFERENCES signals(id) ON DELETE CASCADE,
    status              VARCHAR(16) NOT NULL DEFAULT 'OPEN'
                        CHECK (status IN ('OPEN','TP1','TP2','TP3','SL','CLOSED','EXPIRED')),
    exit_price          DOUBLE PRECISION,
    outcome_pips        DOUBLE PRECISION NOT NULL DEFAULT 0,
    max_favorable_price DOUBLE PRECISION,
    max_adverse_price   DOUBLE PRECISION,
    tp1_hit_at          DATETIME,
    tp2_hit_at          DATETIME,
    tp3_hit_at          DATETIME,
    sl_hit_at           DATETIME,
    closed_at           DATETIME,
    updated_at          DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE INDEX IF NOT EXISTS signal_results_status_idx ON signal_results (status);
CREATE INDEX IF NOT EXISTS signal_results_updated_idx ON signal_results (updated_at DESC);

-- No-trade decisions (kept for "WHY NOT" history) ---------------------------
CREATE TABLE IF NOT EXISTS no_trade_decisions (
    id              VARCHAR(64) PRIMARY KEY,
    symbol          VARCHAR(64) NOT NULL,
    timeframe       VARCHAR(16) NOT NULL,
    confluence      DOUBLE PRECISION NOT NULL,
    ml_confidence   DOUBLE PRECISION NOT NULL,
    reasons         JSON NOT NULL DEFAULT ('[]'),
    breakdown       JSON NOT NULL DEFAULT ('[]'),
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE INDEX IF NOT EXISTS no_trade_decisions_lookup_idx
    ON no_trade_decisions (created_at DESC, symbol, timeframe);

-- Runtime settings ---------------------------------------------------------
CREATE TABLE IF NOT EXISTS settings (
    `key`       VARCHAR(64) PRIMARY KEY,
    `value`     JSON NOT NULL,
    description VARCHAR(255) NOT NULL DEFAULT '',
    updated_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
INSERT IGNORE INTO settings (`key`, `value`, description) VALUES
    ('signal_min_confluence', '70', 'Minimum weighted confluence score (0-100)'),
    ('signal_min_ml_confidence', '65', 'Minimum ML confidence for the winning class (0-100)'),
    ('news_block_minutes', '30', 'Hard news block window before/after high-impact USD events'),
    ('timeframes', '["M1","M5","M15","H1","H4","D1"]', 'Enabled analysis timeframes');

-- Model versions -----------------------------------------------------------
CREATE TABLE IF NOT EXISTS model_versions (
    version         VARCHAR(64) PRIMARY KEY,
    model_type      VARCHAR(64) NOT NULL,
    path            VARCHAR(512) NOT NULL DEFAULT '',
    metrics         JSON NOT NULL DEFAULT ('{}'),
    features        JSON NOT NULL DEFAULT ('[]'),
    trained_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    is_active       TINYINT(1) NOT NULL DEFAULT 0
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Economic calendar --------------------------------------------------------
CREATE TABLE IF NOT EXISTS economic_events (
    time        DATETIME NOT NULL,
    currency    VARCHAR(16) NOT NULL,
    impact      VARCHAR(16) NOT NULL,
    title       VARCHAR(255) NOT NULL,
    country     VARCHAR(64),
    UNIQUE (time, currency, title)
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE INDEX IF NOT EXISTS economic_events_time_idx ON economic_events (time);

-- Users & alert deliveries -------------------------------------------------
CREATE TABLE IF NOT EXISTS app_users (
    email           VARCHAR(255) PRIMARY KEY,
    password_hash   VARCHAR(255) NOT NULL,
    role            VARCHAR(32) NOT NULL DEFAULT 'viewer',
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE TABLE IF NOT EXISTS alert_deliveries (
    id              BIGINT AUTO_INCREMENT PRIMARY KEY,
    signal_id       VARCHAR(64) NOT NULL,
    channel         VARCHAR(32) NOT NULL,
    recipient       VARCHAR(512) NOT NULL,
    status          VARCHAR(32) NOT NULL,
    `error`         TEXT,
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE INDEX IF NOT EXISTS alert_deliveries_signal_idx ON alert_deliveries (signal_id);

CREATE TABLE IF NOT EXISTS push_subscriptions (
    endpoint    VARCHAR(512) PRIMARY KEY,
    p256dh      VARCHAR(255) NOT NULL,
    auth        VARCHAR(255) NOT NULL,
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
