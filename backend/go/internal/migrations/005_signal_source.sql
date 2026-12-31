-- Signal provenance/source for dedupe (live/trend/backtest). Idempotent.
ALTER TABLE signals ADD COLUMN IF NOT EXISTS source VARCHAR(16) NOT NULL DEFAULT 'live';
-- Best-effort dedupe: same symbol/timeframe/candle-time/direction/level/source.
CREATE UNIQUE INDEX IF NOT EXISTS signals_dedupe_idx ON signals (symbol, timeframe, created_at, direction, COALESCE(signal_level,''), source);
