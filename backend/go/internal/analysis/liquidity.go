package analysis

import (
	"fmt"
	"math"
	"strings"
)

// EqualHighsLows detects Equal Highs (EQH) and Equal Lows (EQL).
// EQH: multiple swing highs at approximately the same price level
// EQL: multiple swing lows at approximately the same price level
type EqualHighsLows struct {
	swingHighs []SwingPoint
	swingLows  []SwingPoint
	priceTolerance float64 // price % tolerance for "equal" classification
}

// NewEqualHighsLows creates a new EQH/EQL detector.
func NewEqualHighsLows(tolerance float64) *EqualHighsLows {
	if tolerance <= 0 {
		tolerance = 0.001 // 0.1% default
	}
	return &EqualHighsLows{
		priceTolerance: tolerance,
	}
}

// SetSwingPoints sets the swing points to analyze.
func (e *EqualHighsLows) SetSwingPoints(highs, lows []SwingPoint) {
	e.swingHighs = highs
	e.swingLows = lows
}

// DetectEQH finds equal highs among the swing highs.
// Groups swing highs that are within tolerance of each other.
func (e *EqualHighsLows) DetectEQH() []EQHResult {
	if len(e.swingHighs) < 2 {
		return nil
	}

	type highGroup struct {
		price float64
		indices []int
	}

	groups := make(map[float64]*highGroup)

	for _, sh := range e.swingHighs {
		// Find or create a group at this price (within tolerance)
		added := false
		for price, group := range groups {
			if math.Abs(sh.Price-price) <= price*e.priceTolerance {
				group.indices = append(group.indices, sh.Index)
				added = true
				break
			}
		}
		if !added {
			groups[sh.Price] = &highGroup{
				price: sh.Price,
				indices: []int{sh.Index},
			}
		}
	}

	// Filter groups that have 2+ swings at the same price (EQH)
	var results []EQHResult
	for price, group := range groups {
		if len(group.indices) >= 2 {
			results = append(results, EQHResult{
				Price:    price,
				Count:    len(group.indices),
				SwingIndices: group.indices,
				Tolerance: e.priceTolerance,
			})
		}
	}

	if len(results) == 0 {
		return nil
	}
	return results
}

// DetectEQL finds equal lows among the swing lows.
func (e *EqualHighsLows) DetectEQL() []EQLResult {
	if len(e.swingLows) < 2 {
		return nil
	}

	type lowGroup struct {
		price float64
		indices []int
	}

	groups := make(map[float64]*lowGroup)

	for _, sl := range e.swingLows {
		added := false
		for price, group := range groups {
			if math.Abs(sl.Price-price) <= price*e.priceTolerance {
				group.indices = append(group.indices, sl.Index)
				added = true
				break
			}
		}
		if !added {
			groups[sl.Price] = &lowGroup{
				price: sl.Price,
				indices: []int{sl.Index},
			}
		}
	}

	// Filter groups that have 2+ swings at the same price (EQL)
	var results []EQLResult
	for price, group := range groups {
		if len(group.indices) >= 2 {
			results = append(results, EQLResult{
				Price:    price,
				Count:    len(group.indices),
				SwingIndices: group.indices,
				Tolerance: e.priceTolerance,
			})
		}
	}

	if len(results) == 0 {
		return nil
	}
	return results
}

// EQHResult represents an Equal Highs detection result.
type EQHResult struct {
	Price       float64 `json:"price"`
	Count       int     `json:"count"`
	Tolerance   float64 `json:"tolerance"`
	SwingIndices []int  `json:"swingIndices"`
}

// EQLResult represents an Equal Lows detection result.
type EQLResult struct {
	Price       float64 `json:"price"`
	Count       int     `json:"count"`
	Tolerance   float64 `json:"tolerance"`
	SwingIndices []int  `json:"swingIndices"`
}

// PDHPDL represents Primary Daily High/Low levels.
// In a multi-timeframe context, these are the daily pivot high/low levels.
type PDHPDL struct {
	PDH float64 `json:"pdh"` // Primary Daily High
	PDL float64 `json:"pdl"` // Primary Daily Low
	Time int64   `json:"time"` // when the daily level was established
}

// PWHPWL represents Primary Weekly High/Low levels.
type PWHPWL struct {
	PWH float64 `json:"pwh"` // Primary Weekly High
	PWL float64 `json:"pwl"` // Primary Weekly Low
	Time int64   `json:"time"` // when the weekly level was established
}

// LiquiditySweep represents a liquidity sweep (stop hunt) event.
// A sweep occurs when price breaks beyond a swing level (high or low)
// through the wick, then closes back inside the level, indicating
// stop-location hunting by market makers.
type LiquiditySweep struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"` // "buy_sweep" | "sell_sweep"
	Level       float64   `json:"level"` // the swing high/low price level
	SweepPrice  float64   `json:"sweepPrice"` // the price where the wick broke through
	SweepTime   int64     `json:"sweepTime"` // when the sweep occurred
	ClosePrice  float64   `json:"closePrice"` // the price after the sweep, back inside
	CloseTime   int64     `json:"closeTime"` // when the candle closed inside
	Direction   string    `json:"direction"` // "long" or "short"
	Strength    float64   `json:"strength"` // 0-100
	WasHunted   bool      `json:"wasHunted"` // whether price returned to hunt stops
}

// NewLiquiditySweep creates a liquidity sweep detection.
// sweepLevel: the swing high/low level being tested
// sweepPrice: the wick price that broke the level
// closePrice: the price that closed back inside
func NewLiquiditySweep(swingLevel, sweepPrice, closePrice float64, sweepTime, closeTime int64, direction string) *LiquiditySweep {
	sweepType := "sell_sweep"
	if direction == "long" || strings.Contains(direction, "buy") {
		sweepType = "buy_sweep"
	}

	return &LiquiditySweep{
		ID:          generateSweepID(swingLevel, sweepTime),
		Type:        sweepType,
		Level:       swingLevel,
		SweepPrice:  sweepPrice,
		ClosePrice:  closePrice,
		SweepTime:   sweepTime,
		CloseTime:   closeTime,
		Direction:   direction,
		Strength:    75,
		WasHunted:   false,
	}
}

// GetDirection returns "long" for buy sweeps, "short" for sell sweeps.
func (ls *LiquiditySweep) GetDirection() string {
	return ls.Direction
}

// IsBuySweep returns true if this is a buy (bullish) sweep.
func (ls *LiquiditySweep) IsBuySweep() bool {
	return ls.Type == "buy_sweep"
}

// IsSellSweep returns true if this is a sell (bearish) sweep.
func (ls *LiquiditySweep) IsSellSweep() bool {
	return ls.Type == "sell_sweep"
}

func generateSweepID(level float64, ts int64) string {
	return fmt.Sprintf("sweep-%.2f-%d", level, ts)
}