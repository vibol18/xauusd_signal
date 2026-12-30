package analysis

import (
	"math"

	"github.com/xau-signals/go-backend/internal/models"
)

// TrailFlip represents a confirmed closed-candle trend flip on the stepped ATR trail.
type TrailFlip struct {
	Index     int
	Time      int64
	Direction string
	Entry     float64
	SL        float64
	TP1       float64
	TP2       float64
	TP3       float64
	RR        float64
}

// DetectTrailFlips mirrors frontend computeSteppedAtrTrail (period=10, multiplier=3.0)
// strictly across closed candles (never emitting on an unclosed forming candle).
func DetectTrailFlips(candles []models.Candle, period int, multiplier float64) []TrailFlip {
	if period <= 0 {
		period = 10
	}
	if multiplier <= 0 {
		multiplier = 3.0
	}
	closed := make([]models.Candle, 0, len(candles))
	for _, c := range candles {
		if c.Closed {
			closed = append(closed, c)
		}
	}
	if len(closed) < period+1 {
		return nil
	}
	atr := 0.0
	prevClose := closed[0].Close
	finalUpper := 0.0
	finalLower := 0.0
	trend := 1
	var flips []TrailFlip

	for i, c := range closed {
		tr := math.Max(
			c.High-c.Low,
			math.Max(math.Abs(c.High-prevClose), math.Abs(c.Low-prevClose)),
		)
		if i == 0 {
			atr = tr
		} else {
			atr = (atr*float64(period-1) + tr) / float64(period)
		}
		mid := (c.High + c.Low) / 2.0
		upper := mid + multiplier*atr
		lower := mid - multiplier*atr
		prevTrend := trend
		if finalUpper > 0 && c.Close > finalUpper {
			trend = 1
		} else if finalLower > 0 && c.Close < finalLower {
			trend = -1
		}
		if trend == 1 && lower < finalLower {
			lower = finalLower
		}
		if trend == -1 && upper > finalUpper {
			upper = finalUpper
		}
		finalUpper = upper
		finalLower = lower
		stop := upper
		if trend == 1 {
			stop = lower
		}

		if i >= period && trend != prevTrend {
			dir := "SELL"
			sign := -1.0
			if trend == 1 {
				dir = "BUY"
				sign = 1.0
			}
			risk := math.Max(math.Abs(c.Close-stop), 0.10)
			sl := math.Round((c.Close-sign*risk)*100) / 100
			flips = append(flips, TrailFlip{
				Index:     i,
				Time:      c.Time,
				Direction: dir,
				Entry:     math.Round(c.Close*100) / 100,
				SL:        sl,
				TP1:       math.Round((c.Close+sign*risk)*100) / 100,
				TP2:       math.Round((c.Close+sign*2*risk)*100) / 100,
				TP3:       math.Round((c.Close+sign*3*risk)*100) / 100,
				RR:        1.0,
			})
		}
		prevClose = c.Close
	}
	return flips
}
