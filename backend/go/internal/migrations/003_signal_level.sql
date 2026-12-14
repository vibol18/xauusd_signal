-- Persist signalLevel on the signals table (idempotent).
ALTER TABLE signals ADD COLUMN IF NOT EXISTS signal_level VARCHAR(16) NOT NULL DEFAULT 'STRONG';
