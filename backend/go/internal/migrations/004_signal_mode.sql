-- Track live vs backtest signals cleanly without polluting live performance metrics.
ALTER TABLE signals ADD COLUMN IF NOT EXISTS is_backtest TINYINT(1) NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS signals_mode_idx ON signals (is_backtest, signal_level, timeframe, created_at DESC);
