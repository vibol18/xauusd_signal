package analysis
import "math"

// CandlestickPattern is an interface for all candlestick pattern detectors.
type CandlestickPattern interface {
	GetName() string
	GetConfidence() float64 // 0-100
	GetReason() string
}
// EngulfingPattern represents a bullish or bearish engulfing pattern.
type EngulfingPattern struct {
	Bullish bool     `json:"bullish"`
	Confidence float64 `json:"confidence"`
	Reason string   `json:"reason"`
	Index    int      `json:"-"`
}

// NewEngulfingPattern detects engulfing pattern at the given candle index.
// bullish: true = bullish engulfing, false = bearish engulfing
func NewEngulfingPattern(candles []AnalysisCandle, index int, bullish bool) *EngulfingPattern {
	if index < 1 || index >= len(candles) {
		return nil
	}

	prev := candles[index-1]
	curr := candles[index]

	var pattern *EngulfingPattern

	if bullish {
		// Bullish engulfing: current candle's close > prev open AND
		// current candle's open < prev close AND both are opposite color
		// i.e., prev is bearish, current is bullish
		if prev.Close < prev.Open && // prev was bearish
			curr.Close > curr.Open && // current is bullish
			curr.Open <= prev.Close && // curr opens at/below prev close
			curr.Close >= prev.Open {  // curr closes at/above prev open
			pattern = &EngulfingPattern{
				Bullish: true,
				Confidence: 75,
				Reason: "bullish engulfing pattern detected",
			}
		}
	} else {
		// Bearish engulfing: current candle's close < prev open AND
		// current candle's open > prev close AND prev is bullish, current is bearish
		if prev.Close > prev.Open && // prev was bullish
			curr.Close < curr.Open && // current is bearish
			curr.Open >= prev.Close && // curr opens at/above prev close
			curr.Close <= prev.Open {  // curr closes at/below prev open
			pattern = &EngulfingPattern{
				Bullish: false,
				Confidence: 75,
				Reason: "bearish engulfing pattern detected",
			}
		}
	}

	return pattern
}

// PinBar represents a pin bar (hammer/shooting star) pattern.
type PinBar struct {
	IsBullish  bool     `json:"isBullish"`   // true = hammer, false = shooting star
	Confidence float64  `json:"confidence"`
	Reason     string   `json:"reason"`
	UpperShadowRatio float64 `json:"-"`
	LowerShadowRatio float64 `json:"-"`
	BodyRatio  float64  `json:"-"`
}

// NewPinBar detects a pin bar at the given candle index.
func NewPinBar(candles []AnalysisCandle, index int) *PinBar {
	if index < 0 || index >= len(candles) {
		return nil
	}

	c := candles[index]
	bodyHeight := math.Abs(c.Close - c.Open)
	totalHeight := c.High - c.Low
	if totalHeight == 0 {
		return nil
	}

	upperShadow := c.High - math.Max(c.Open, c.Close)
	lowerShadow := math.Min(c.Open, c.Close) - c.Low

	upperRatio := upperShadow / totalHeight
	lowerRatio := lowerShadow / totalHeight
	bodyRatio := bodyHeight / totalHeight

	var isBullish bool
	var reason string

	// Hammer: lower shadow >= 2x body, upper shadow small
	// Shooting star: upper shadow >= 2x body, lower shadow small

	// Bullish pin bar (hammer): long lower shadow, small body at top, small upper shadow
	if lowerRatio >= 2.0 && upperRatio < 0.5 && bodyRatio < 0.3 {
		isBullish = true
		reason = "bullish pin bar (hammer) detected"
	} else if upperRatio >= 2.0 && lowerRatio < 0.5 && bodyRatio < 0.3 {
		// Bearish pin bar (shooting star)
		isBullish = false
		reason = "bearish pin bar (shooting star) detected"
	} else {
		return nil
	}

	return &PinBar{
		IsBullish:      isBullish,
		Confidence:     70,
		Reason:         reason,
		UpperShadowRatio: upperRatio,
		LowerShadowRatio: lowerRatio,
		BodyRatio:        bodyRatio,
	}
}

// InsideBar represents an inside bar pattern.
type InsideBar struct {
	Inside bool     `json:"inside"` // true if inside bar, false if outside bar
	Confidence float64 `json:"confidence"`
	Reason string   `json:"reason"`
	parentHigh  float64
	parentLow   float64
}

// NewInsideBar detects an inside/outside bar at the given candle index.
// index is the current candle; index-1 is the parent bar.
func NewInsideBar(candles []AnalysisCandle, index int) *InsideBar {
	if index < 1 || index >= len(candles) {
		return nil
	}

	parent := candles[index-1]
	current := candles[index]

	// Inside bar: current range is entirely within parent range
	if current.High <= parent.High && current.Low >= parent.Low {
		return &InsideBar{
			Inside: true,
			Confidence: 60,
			Reason: "inside bar pattern detected",
			parentHigh: parent.High,
			parentLow: parent.Low,
		}
	}

	// Outside bar: current range exceeds parent range
	if current.High > parent.High && current.Low < parent.Low {
		return &InsideBar{
			Inside: false,
			Confidence: 60,
			Reason: "outside bar pattern detected",
			parentHigh: parent.High,
			parentLow: parent.Low,
		}
	}

	return nil
}

// ChartPattern represents a higher-level chart pattern.
type ChartPattern interface {
	GetName() string
	GetConfidence() float64
}

// DoubleTop represents a double top chart pattern.
type DoubleTop struct {
	Price       float64 `json:"price"`
	LeftHigh    float64 `json:"leftHigh"`
	RightHigh   float64 `json:"rightHigh"`
	Confirmation int     `json:"confirmation"` // 0 = not confirmed, 1 = confirmed
	Confidence  float64 `json:"confidence"`
}

// NewDoubleTop attempts to detect a double top pattern from swing highs.
func NewDoubleTop(swingHighs []SwingPoint, confirmationCandle AnalysisCandle) *DoubleTop {
	if len(swingHighs) < 2 {
		return nil
	}

	// Use the two most recent swing highs
	left := swingHighs[len(swingHighs)-2]
	right := swingHighs[len(swingHighs)-1]

	// Check if right swing high is lower than left (indicating weakening)
	// or approximately equal (classic double top)
	confirmation := 0
	if right.Price < left.Price {
		confirmation = 1 // left high is higher than right = potential double top
	}

	return &DoubleTop{
		Price:       right.Price,
		LeftHigh:    left.Price,
		RightHigh:   right.Price,
		Confirmation: confirmation,
		Confidence:  65,
	}
}

// DoubleBottom represents a double bottom chart pattern.
type DoubleBottom struct {
	Price       float64 `json:"price"`
	LeftLow     float64 `json:"leftLow"`
	RightLow    float64 `json:"rightLow"`
	Confirmation int     `json:"confirmation"`
	Confidence  float64 `json:"confidence"`
}

// NewDoubleBottom attempts to detect a double bottom pattern from swing lows.
func NewDoubleBottom(swingLows []SwingPoint, confirmationCandle AnalysisCandle) *DoubleBottom {
	if len(swingLows) < 2 {
		return nil
	}

	// Use the two most recent swing lows
	left := swingLows[len(swingLows)-2]
	right := swingLows[len(swingLows)-1]

	// Check if right swing low is higher than left (indicating weakening)
	// or approximately equal (classic double bottom)
	confirmation := 0
	if right.Price > left.Price {
		confirmation = 1 // left low is lower than right = potential double bottom
	}

	return &DoubleBottom{
		Price:       right.Price,
		LeftLow:     left.Price,
		RightLow:    right.Price,
		Confirmation: confirmation,
		Confidence:  65,
	}
}

// HeadAndShoulders represents a head and shoulders pattern.
type HeadAndShoulders struct {
	LeftShoulderPrice float64 `json:"leftShoulder"`
	HeadPrice         float64 `json:"head"`
	RightShoulderPrice float64 `json:"rightShoulder"`
	Neckline          float64 `json:"neckline"`
	Confirmation      int     `json:"confirmation"` // 0 = not confirmed, 1 = confirmed
	Confidence        float64 `json:"confidence"`
}

// NewHeadAndShoulders attempts to detect H&S from swing points.
func NewHeadAndShoulders(swingHighs []SwingPoint) *HeadAndShoulders {
	if len(swingHighs) < 3 {
		return nil
	}

	// Use three most recent swing highs: left, head, right
	left := swingHighs[len(swingHighs)-3]
	head := swingHighs[len(swingHighs)-2]
	right := swingHighs[len(swingHighs)-1]

	// Calculate neckline as approximately the low between the shoulders
	// For simplicity, use the average of left and right swing lows if available,
	// or just the head price minus some tolerance
	neckline := (left.Price + right.Price) / 2

	confirmation := 0
	if right.Price < left.Price {
		confirmation = 1 // right shoulder lower than left = potential H&S
	}

	return &HeadAndShoulders{
		LeftShoulderPrice: left.Price,
		HeadPrice:         head.Price,
		RightShoulderPrice: right.Price,
		Neckline:          neckline,
		Confirmation:      confirmation,
		Confidence:        70,
	}
}