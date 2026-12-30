// Package models defines the canonical wire contract shared by the Go backend,
// the Python AI service and the browser. JSON tags are authoritative and must
// match docs/ARCHITECTURE.md exactly (camelCase).
package models

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Timeframe identifiers used everywhere on the wire.
const (
	TFM1  = "M1"
	TFM5  = "M5"
	TFM15 = "M15"
	TFM30 = "M30"
	TFH1  = "H1"
	TFH4  = "H4"
	TFD1  = "D1"
)

var allTimeframes = []string{TFM1, TFM5, TFM15, TFM30, TFH1, TFH4, TFD1}

// Signal lifecycle statuses.
const (
	StatusOpen     = "OPEN"
	StatusTP1      = "TP1"
	StatusTP2      = "TP2"
	StatusTP3      = "TP3"
	StatusClosed   = "CLOSED"
	StatusSL       = "SL"
	StatusExpired  = "EXPIRED"
	StatusRejected = "REJECTED"
	StatusPending  = "PENDING"
	StatusNoTrade  = "NO_TRADE"

	LevelStrong = "STRONG"
	LevelTrend  = "TREND"
)

// PipUnitsPerPriceUnit documents the pip convention used for outcome_pips:
// for XAUUSD one 1.00 price move equals 100 pips (1 pip = 0.01 price unit).
// This matches the common retail gold convention and the AI service.
const PipUnitsPerPriceUnit = 100.0

// Candle is an OHLCV bar. Time is the bucket OPEN time in Unix seconds (UTC).
type Candle struct {
	Symbol    string  `json:"symbol"`
	Timeframe string  `json:"timeframe"`
	Time      int64   `json:"time"`
	Open      float64 `json:"open"`
	High      float64 `json:"high"`
	Low       float64 `json:"low"`
	Close     float64 `json:"close"`
	Volume    float64 `json:"volume"`
	Closed    bool    `json:"closed"`
}

// Tick is a raw market quote. Time is Unix seconds (UTC).
type Tick struct {
	Symbol string  `json:"symbol"`
	Time   int64   `json:"time"`
	Bid    float64 `json:"bid"`
	Ask    float64 `json:"ask"`
	Volume float64 `json:"volume,omitempty"`
}

// Mid returns the midpoint between bid and ask.
func (t Tick) Mid() float64 { return (t.Bid + t.Ask) / 2 }

// ConceptScore is one scored analysis concept. Score is -100..+100.
type ConceptScore struct {
	Concept string  `json:"concept"`
	Score   float64 `json:"score"`
	Reason  string  `json:"reason"`
}

// MLResult is the ensemble model output.
type MLResult struct {
	Buy          float64 `json:"buy"`
	Sell         float64 `json:"sell"`
	NoTrade      float64 `json:"noTrade"`
	ModelVersion string  `json:"modelVersion"`
}

// Direction returns the winning ML class.
func (m MLResult) Direction() string {
	if m.Sell > m.Buy && m.Sell > m.NoTrade {
		return "SELL"
	}
	if m.Buy > m.Sell && m.Buy > m.NoTrade {
		return "BUY"
	}
	return "NONE"
}

// Confidence returns the winning class confidence (0..100).
func (m MLResult) Confidence() float64 {
	v := m.Buy
	if m.Sell > v {
		v = m.Sell
	}
	if m.NoTrade > v {
		v = m.NoTrade
	}
	return v
}

// Signal is a trade signal produced by the AI service and tracked by Go.
type Signal struct {
	ID          string         `json:"id"`
	Symbol      string         `json:"symbol"`
	Direction   string         `json:"direction"`
	Timeframe   string         `json:"timeframe"`
	Time        int64          `json:"time"`
	Entry       float64        `json:"entry"`
	SL          float64        `json:"sl"`
	TP1         float64        `json:"tp1"`
	TP2         float64        `json:"tp2"`
	TP3         float64        `json:"tp3"`
	RR          float64        `json:"rr"`
	Confidence  float64        `json:"confidence"`
	Confluence  float64        `json:"confluence"`
	SignalLevel string         `json:"signalLevel"` // STRONG, MEDIUM, EARLY, TREND
	Session     string         `json:"session"`
	Reasons     []string       `json:"reasons"`
	WhyNot      []string       `json:"whyNot"`
	Breakdown   []ConceptScore `json:"breakdown"`
	ML          MLResult       `json:"ml"`
	Status      string         `json:"status"`
	OutcomePips float64        `json:"outcomePips"`
	IsBacktest  bool           `json:"isBacktest"`
	ClosedAt    int64          `json:"closedAt,omitempty"`
}

// RuleRejectionCount counts rejected setups by normalized rule over a rolling window.
type RuleRejectionCount struct {
	Rule  string `json:"rule"`
	Count int64  `json:"count"`
}

// NoTrade explains why a candle did not produce a signal.
type NoTrade struct {
	ID           string         `json:"id"`
	Symbol       string         `json:"symbol"`
	Timeframe    string         `json:"timeframe"`
	Time         int64          `json:"time"`
	Confluence   float64        `json:"confluence"`
	MLConfidence float64        `json:"mlConfidence"`
	Reasons      []string       `json:"reasons"`
	Breakdown    []ConceptScore `json:"breakdown"`
}

// WSMessage is the envelope of every WebSocket frame.
// Data holds a Candle, Tick, Signal, NoTrade or a heartbeat object.
type WSMessage struct {
	Type string `json:"type"`
	Data any    `json:"data"`
	TS   int64  `json:"ts"` // Unix milliseconds.
}

// StatBucket is one aggregated slice of the stats response (by timeframe,
// session or concept).
type StatBucket struct {
	Signals   int64   `json:"signals"`
	Wins      int64   `json:"wins"`
	WinRate   float64 `json:"winRate"`
	TotalPips float64 `json:"totalPips"`
	AvgRR     float64 `json:"avgRR"`
}

// EquityPoint is one point of the cumulative pips equity curve.
type EquityPoint struct {
	Time   int64   `json:"time"`
	Equity float64 `json:"equity"`
}

// WinLossPoint is one closed signal in the win/loss history.
type WinLossPoint struct {
	Time   int64   `json:"time"`
	Pips   float64 `json:"pips"`
	Result string  `json:"result"`
}

// DirectionStats summarizes BUY or SELL performance independently (including spread & slippage).
type DirectionStats struct {
	Trades          int64   `json:"trades"`
	Wins            int64   `json:"wins"`
	Losses          int64   `json:"losses"`
	WinRate         float64 `json:"winRate"`
	ProfitFactor    float64 `json:"profitFactor"`
	MaxDrawdownPips float64 `json:"maxDrawdownPips"`
	TotalPips       float64 `json:"totalPips"`
	AvgRR           float64 `json:"avgRR"`
}

// Stats is the GET /api/v1/stats response.
type Stats struct {
	TotalSignals       int64                     `json:"totalSignals"`
	ClosedSignals      int64                     `json:"closedSignals"`
	OpenSignals        int64                     `json:"openSignals"`
	Wins               int64                     `json:"wins"`
	Losses             int64                     `json:"losses"`
	WinRate            float64                   `json:"winRate"`
	ProfitFactor       float64                   `json:"profitFactor"`
	AvgRR              float64                   `json:"avgRR"`
	MaxDrawdown        float64                   `json:"maxDrawdown"`
	MaxDrawdownPips    float64                   `json:"maxDrawdownPips"`
	TotalPips          float64                   `json:"totalPips"`
	SpreadSlippagePips float64                   `json:"spreadSlippagePips"`
	EquityCurve        []EquityPoint             `json:"equityCurve"`
	WinLossHistory     []WinLossPoint            `json:"winLossHistory"`
	ByDirection        map[string]DirectionStats `json:"byDirection"`
	ByTimeframe        map[string]StatBucket     `json:"byTimeframe"`
	BySession          map[string]StatBucket     `json:"bySession"`
	ByConcept          map[string]StatBucket     `json:"byConcept"`
}

// EconomicEvent is an economic calendar entry.
type EconomicEvent struct {
	Time     int64  `json:"time"`
	Currency string `json:"currency"`
	Impact   string `json:"impact"`
	Title    string `json:"title"`
	Country  string `json:"country,omitempty"`
}

// IsBuy reports whether the signal is a long.
func (s Signal) IsBuy() bool { return strings.EqualFold(s.Direction, "BUY") }

// IsActive reports whether the signal can still enter or hit SL/TP levels.
func (s Signal) IsActive() bool {
	switch s.Status {
	case StatusPending, StatusOpen, StatusTP1, StatusTP2, StatusTP3:
		return true
	default:
		return false
	}
}

// IsTerminal reports whether the signal lifecycle is complete.
func (s Signal) IsTerminal() bool { return !s.IsActive() }

// ReachedTP returns the highest TP tier (0..3) touched by the candle range.
// It assumes no SL hit; callers must check SL first so candles that hit both
// levels are resolved conservatively (SL wins). Works for BUY and SELL.
func (s Signal) ReachedTP(low, high float64) int {
	tier := 0
	if s.IsBuy() {
		if high >= s.TP3 {
			tier = 3
		} else if high >= s.TP2 {
			tier = 2
		} else if high >= s.TP1 {
			tier = 1
		}
		return tier
	}
	if low <= s.TP3 {
		tier = 3
	} else if low <= s.TP2 {
		tier = 2
	} else if low <= s.TP1 {
		tier = 1
	}
	return tier
}

// HitSL reports whether the candle range touched the stop loss.
func (s Signal) HitSL(low, high float64) bool {
	if s.IsBuy() {
		return low <= s.SL
	}
	return high >= s.SL
}

// Pips converts a price delta into pips in the trade's favour.
// XAUUSD convention: 1.00 price unit = 100 pips (see PipUnitsPerPriceUnit).
func (s Signal) Pips(exitPrice float64) float64 {
	delta := exitPrice - s.Entry
	if !s.IsBuy() {
		delta = -delta
	}
	return delta * PipUnitsPerPriceUnit
}

// Validate checks that a signal from the AI service is structurally usable.
func (s Signal) Validate() error {
	if s.ID == "" {
		return fmt.Errorf("signal id is empty")
	}
	if s.Direction != "BUY" && s.Direction != "SELL" {
		return fmt.Errorf("signal direction %q is not BUY or SELL", s.Direction)
	}
	if s.Entry <= 0 || s.SL <= 0 || s.TP1 <= 0 || s.TP2 <= 0 || s.TP3 <= 0 {
		return fmt.Errorf("signal prices must be positive")
	}
	if s.IsBuy() && !(s.SL < s.Entry && s.Entry < s.TP1 && s.TP1 <= s.TP2 && s.TP2 <= s.TP3) {
		return fmt.Errorf("BUY signal levels are inconsistent")
	}
	if !s.IsBuy() && !(s.SL > s.Entry && s.Entry > s.TP1 && s.TP1 >= s.TP2 && s.TP2 >= s.TP3) {
		return fmt.Errorf("SELL signal levels are inconsistent")
	}
	if s.Confidence < 0 || s.Confidence > 100 || math.Abs(s.Confluence) > 100 {
		return fmt.Errorf("signal confidence/confluence must be within 0..100")
	}
	return nil
}

// CanonicalTimeframes returns the seven supported timeframes in fixed order.
func CanonicalTimeframes() []string {
	out := make([]string, len(allTimeframes))
	copy(out, allTimeframes)
	return out
}

// ValidTimeframe reports whether tf is one of the supported timeframes.
func ValidTimeframe(tf string) bool {
	for _, t := range allTimeframes {
		if strings.EqualFold(strings.TrimSpace(tf), t) {
			return true
		}
	}
	return false
}

// TimeframeDuration returns the bucket duration for a supported timeframe.
func TimeframeDuration(tf string) (time.Duration, error) {
	switch strings.ToUpper(strings.TrimSpace(tf)) {
	case TFM1:
		return time.Minute, nil
	case TFM5:
		return 5 * time.Minute, nil
	case TFM15:
		return 15 * time.Minute, nil
	case TFM30:
		return 30 * time.Minute, nil
	case TFH1:
		return time.Hour, nil
	case TFH4:
		return 4 * time.Hour, nil
	case TFD1:
		return 24 * time.Hour, nil
	default:
		return 0, fmt.Errorf("unsupported timeframe %q", tf)
	}
}

// BucketStart returns the aligned UTC open time (Unix seconds) of the bucket
// containing unixSec. Alignment is absolute (epoch-based), so buckets are
// identical across processes and restarts.
func BucketStart(unixSec int64, tf string) (int64, error) {
	d, err := TimeframeDuration(tf)
	if err != nil {
		return 0, err
	}
	step := int64(d / time.Second)
	if unixSec < 0 {
		// Floor division for pre-epoch timestamps.
		return ((unixSec+1)/step - 1) * step, nil
	}
	return (unixSec / step) * step, nil
}
