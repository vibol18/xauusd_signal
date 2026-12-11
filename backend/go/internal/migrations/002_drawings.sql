-- User chart drawings + saved layouts (MariaDB / XAMPP MySQL).
-- Drawings are anchored in chart coordinates (time, price) so they survive
-- zoom, scroll, resize and timeframe changes.

CREATE TABLE IF NOT EXISTS drawings (
    id              CHAR(36) PRIMARY KEY,
    user_id         VARCHAR(255) NOT NULL,
    symbol          VARCHAR(32) NOT NULL,
    tool_type       VARCHAR(48) NOT NULL,
    points          JSON NOT NULL DEFAULT ('[]'),
    style           JSON NOT NULL DEFAULT ('{}'),
    text            VARCHAR(2000) NOT NULL DEFAULT '',
    timeframe_scope VARCHAR(255) NOT NULL DEFAULT 'all',
    locked          TINYINT(1) NOT NULL DEFAULT 0,
    visible         TINYINT(1) NOT NULL DEFAULT 1,
    z_index         INT NOT NULL DEFAULT 0,
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at      DATETIME NULL
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE INDEX IF NOT EXISTS drawings_user_symbol_idx ON drawings (user_id, symbol);
CREATE INDEX IF NOT EXISTS drawings_updated_idx ON drawings (user_id, symbol, updated_at DESC);

CREATE TABLE IF NOT EXISTS chart_layouts (
    id          CHAR(36) PRIMARY KEY,
    user_id     VARCHAR(255) NOT NULL,
    symbol      VARCHAR(32) NOT NULL,
    name        VARCHAR(120) NOT NULL,
    config      JSON NOT NULL DEFAULT ('{}'),
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at  DATETIME NULL
) DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
CREATE INDEX IF NOT EXISTS chart_layouts_user_symbol_idx ON chart_layouts (user_id, symbol);
