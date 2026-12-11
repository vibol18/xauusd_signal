// Package types defines the shared type definitions for the analysis engine.
// These mirror the backend Candle struct but are used specifically for analysis.

package types // NOTE: In Go, each file typically has its own package; we'll use specific names per module

// AnalysisCandle is an OHLCV bar used by the analysis engine.
// Time is the bucket OPEN time in Unix seconds (UTC).
type AnalysisCandle struct {
	Time      int64   `json:"time"`
	Open      float64 `json:"open"`
	High      float64 `json:"high"`
	Low       float64 `json:"low"`
	Close     float64 `json:"close"`
	Volume    float64 `json:"volume"`
	Closed    bool    `json:"closed"`
	Index     int     `json:"-"`, // internal index in candle array
	Lookback  int     `json:"-"`, // how many candles this represents
}