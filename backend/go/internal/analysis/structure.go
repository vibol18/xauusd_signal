package analysis

import (
	"math"
)

// SwingHighLow detects Swing Highs and Swing Lowes using a configurable lookback.
// A Swing High at index i is where candle i has the highest High over the lookback window.
// A Swing Low at index i is where candle i has the lowest Low over the lookback window.
// Only closed candles are considered (repainting prevention).
type SwingHighLow struct {
	Lookback int
	candles  []AnalysisCandle
	swings   []SwingPoint
}

// SwingPoint represents a detected swing high or low.
type SwingPoint struct {
	Index    int     `json:"index"`    // index in candle array
	Time     int64   `json:"time"`
	Price    float64 `json:"price"`    // the swing price (High for high, Low for low)
	Type     string  `json:"type"`     // "high" | "low"
	Strength int     `json:"strength"` // lookback used
}

// NewSwingHighLow creates a new detector with the given lookback period.
func NewSwingHighLow(lookback int) *SwingHighLow {
	if lookback < 1 {
		lookback = 10 // default
	}
	return &SwingHighLow{
		Lookback: lookback,
	}
}

// Detect swings through all closed candles.
// This must be called whenever new candles arrive (only closed ones).
func (s *SwingHighLow) Detect(candles []AnalysisCandle) []SwingPoint {
	s.candles = candles
	s.swingPoints = nil

	// Need at least lookback*2 + 1 candles to have a meaningful swing
	minNeeded := s.Lookback*2 + 1
	if len(candles) < minNeeded {
		return nil
	}

	s.swingPoints = make([]SwingPoint, 0)

	// Detect swing highs and lows starting from index Lookback to len-1-Lookback
	// The first and last Lookback candles can't be swings because we need lookback on both sides
	for i := s.Lookback; i < len(candles)-s.Lookback; i++ {
		isHigh := true
		isLow := true

		// Check if candle i is a Swing High
		// Candle i must have the highest High over the window [i-Lookback, i+Lookback]
		for j := i - s.Lookback; j <= i+s.Lookback; j++ {
			if j == i {
				continue
			}
			if candles[j].High > candles[i].High {
				isHigh = false
				break
			}
			if candles[j].Low < candles[i].Low {
				isLow = false
				break
			}
		}

		if isHigh {
			s.swingPoints = append(s.swingPoints, SwingPoint{
				Index:    i,
				Time:     candles[i].Time,
				Price:    candles[i].High,
				Type:     "high",
				Strength: s.Lookback,
			})
		}

		if isLow {
			s.swingPoints = append(s.swingPoints, SwingPoint{
				Index:    i,
				Time:     candles[i].Time,
				Price:    candles[i].Low,
				Type:     "low",
				Strength: s.Lookback,
			})
		}
	}

	return s.swingPoints
}

// Get returns the detected swing points.
func (s *SwingHighLow) Get() []SwingPoint {
	return s.swingPoints
}

// BOSCHoCH detects Break of Structure (BOS) and Change of Character (CHOCH)
// using the swing points from the SwingHighLow detector.
// BOS: price breaks beyond a recent swing high/low using close price.
// CHoCH: price breaks beyond a swing and closes on the other side, indicating trend change.
// MSS: Market Structure Shift (synonym for CHoCH in some frameworks).
type BOSCHoCH struct {
	swingHighs  []SwingPoint
	swingLows   []SwingPoint
	lookingFor  string // "high" or "low" - current trend direction
}

// NewBOSCHoCH creates a new BOS/CHOCH detector.
func NewBOSCHoCH() *BOSCHoCH {
	return &BOSCHoCH{}
}

// SetSwingPoints sets the swing points from the SwingHighLow detector.
func (b *BOSCHoCH) SetSwingPoints(highs, lows []SwingPoint) {
	b.swingHighs = highs
	b.swingLows = lows
}

// DetectBOS detects Break of Structure.
// A BOS occurs when price closes beyond a recent swing level.
func (b *BOSCHoCH) DetectBOS(candles []AnalysisCandle) *BOSResult {
	if len(b.swingHighs) == 0 || len(b.swingLows) == 0 {
		return nil
	}

	// Use the most recent swings
	recentHigh := b.swingHighs[len(b.swingHighs)-1]
	recentLow := b.swingLows[len(b.swingLows)-1]

	result := &BOSResult{}

	// Check for bullish BOS: price closes above recent swing high
	if candles[len(candles)-1].Close > recentHigh.Price {
		result.Type = "bullish"
		result.Level = recentHigh.Price
		result.Time = candles[len(candles)-1].Time
		result.Strength = recentHigh.Index
		result.Reason = "price closed above recent swing high"
		b.lookingFor = "low" // now looking for swing low to complete structure
		return result
	}

	// Check for bearish BOS: price closes below recent swing low
	if candles[len(candles)-1].Close < recentLow.Price {
		result.Type = "bearish"
		result.Level = recentLow.Price
		result.Time = candles[len(candles)-1].Time
		result.Strength = recentLow.Index
		result.Reason = "price closed below recent swing low"
		b.lookingFor = "high" // now looking for swing high to complete structure
		return result
	}

	return nil
}

// DetectCHOCH detects Change of Character.
// A CHoCH occurs when price breaks a swing level AND closes on the opposite side,
// indicating a potential trend reversal.
func (b *BOSCHoCH) DetectCHOCH(candles []AnalysisCandle) *CHOCHResult {
	if len(b.swingHighs) == 0 || len(b.swingLows) == 0 {
		return nil
	}

	latestCandle := candles[len(candles)-1]

	// Check for bullish CHoCH: was looking for low, price closes above recent swing high
	if b.lookingFor == "high" && latestCandle.Close > b.swingHighs[len(b.swingHighs)-1].Price {
		return &CHOCHResult{
			Type:      "bullish",
			OldTrend:  "bearish",
			NewTrend:  "bullish",
			Time:      latestCandle.Time,
			Price:     latestCandle.Close,
			SwingHigh: b.swingHighs[len(b.swingHighs)-1],
		}
	}

	// Check for bearish CHoCH: was looking for high, price closes below recent swing low
	if b.lookingFor == "low" && latestCandle.Close < b.swingLows[len(b.swingLows)-1].Price {
		return &CHOCHResult{
			Type:      "bearish",
			OldTrend:  "bullish",
			NewTrend:  "bearish",
			Time:      latestCandle.Time,
			Price:     latestCandle.Close,
			SwingLow:  b.swingLows[len(b.swingLows)-1],
		}
	}

	return nil
}

// BOSResult represents a Break of Structure event.
type BOSResult struct {
	Type      string  `json:"type"`     // "bullish" | "bearish"
	Level     float64 `json:"level"`    // the swing price level
	Time      int64   `json:"time"`
	Strength  int     `json:"strength"`
	Reason    string  `json:"reason"`
}

// CHoCHResult represents a Change of Character event.
type CHoCHResult struct {
	Type       string      `json:"type"`      // "bullish" | "bearish"
	OldTrend   string      `json:"oldTrend"`  // "bullish" | "bearish"
	NewTrend   string      `json:"newTrend"`
	Time       int64       `json:"time"`
	Price      float64     `json:"price"`
	SwingHigh  SwingPoint  `json:"swingHigh"` // optional
	SwingLow   SwingPoint  `json:"swingLow"`  // optional
}