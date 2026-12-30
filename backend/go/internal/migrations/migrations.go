// Package migrations exposes the idempotent schema scripts to the Go backend.
// The SQL files live in this package so go:embed can include them in the binary.
package migrations

import _ "embed"

// Init is the original platform schema.
//
//go:embed 001_init.sql
var Init string

// Drawings adds the user chart drawings and saved layout tables.
//
//go:embed 002_drawings.sql
var Drawings string

// SignalLevel adds the signal_level column to signals.
//
//go:embed 003_signal_level.sql
var SignalLevel string

// SignalMode adds is_backtest and composite index to separate live vs backtest signals.
//
//go:embed 004_signal_mode.sql
var SignalMode string

// SQL is the complete, idempotent MariaDB/MySQL schema applied at startup.
var SQL = Init + "\n" + Drawings + "\n" + SignalLevel + "\n" + SignalMode
