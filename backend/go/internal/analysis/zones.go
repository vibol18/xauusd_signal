package analysis

import (
	"fmt"
	"math"
)

var _ = math.Abs

// OrderBlock represents a detected Order Block with mitigation state.
type OrderBlock struct {
	ID        string     `json:"id"`
	Type      ZoneType   `json:"type"`
	Direction string     `json:"direction"` // "bullish" | "bearish"
	PriceRange [2]float64 `json:"priceRange"` // [low, high]
	TimeRange [2]int64   `json:"timeRange"`  // [openTime, closeTime]
	Status      ZoneStatus `json:"status"`     // "active" | "mitigated" | "invalidated"
	Strength    float64    `json:"strength"`   // 0-100
	MitigationPrice float64 `json:"-"` // price at which OB was mitigated
}

// NewOrderBlock creates a new bullish or bearish order block.
// direction: "bullish" means bearish candle before impulse (supports long)
//           "bearish" means bullish candle before impulse (resists short)
func NewOrderBlock(direction string, obCandle AnalysisCandle, impulseStartIdx int) *OrderBlock {
	obType := ZoneType(direction)
	if direction == "bullish" {
		obType = ZoneTypeBullishFVG
	} else if direction == "bearish" {
		obType = ZoneTypeBearishFVG
	}
	priceRange := [2]float64{}
	timeRange := [2]int64{}

	if direction == "bullish" {
		// Bullish OB: the candle BEFORE the impulse move was a bearish (down) candle
		// The OB is the range of that bearish candle [low, open] typically
		// But commonly: OB is [low, close] of the opposite candle
		priceRange[0] = obCandle.Low
		priceRange[1] = obCandle.Open // typically the open of the bearish candle
		if obCandle.Close < obCandle.Open {
			// bearish candle: use close as lower bound
			priceRange[1] = obCandle.Close
		}
		timeRange[0] = obCandle.Time
		timeRange[1] = obCandle.Time // single candle duration
	} else {
		// Bearish OB: the candle BEFORE the impulse move was a bullish (up) candle
		// OB is the range of that bullish candle [open, high] typically
		priceRange[0] = obCandle.Open
		priceRange[1] = obCandle.High
		if obCandle.Close > obCandle.Open {
			// bullish candle: use close as upper bound
			priceRange[1] = obCandle.Close
		}
		timeRange[0] = obCandle.Time
		timeRange[1] = obCandle.Time
	}

	return &OrderBlock{
		ID:        generateOBID(direction, obCandle.Time),
		Type:      obType,
		Direction: direction,
		PriceRange: priceRange,
		TimeRange: timeRange,
		Status:    ZoneActive,
		Strength:  80, // default strength
	}
}

// FairValueGap represents a detected FVG (Fair Value Gap).
type FairValueGap struct {
	ID        string     `json:"id"`
	Type      ZoneType   `json:"type"`
	Direction string     `json:"direction"` // "bullish" | "bearish"
	PriceRange [2]float64 `json:"priceRange"` // the gap range [low, high]
	TimeRange [2]int64   `json:"timeRange"`  // [startTime, endTime]
	Status      ZoneStatus `json:"status"`     // "active" | "mitigated" | "invalidated"
	Strength    float64    `json:"strength"`   // 0-100
}

// NewBullishFVG creates a bullish FVG from a three-candle pattern:
// Candle 1 (left): bearish
// Candle 2 (middle): the gap - highest high / lowest low
// Candle 3 (right): bullish
// The gap is between candle 1's low and candle 3's high (or vice versa depending on definition)
func NewBullishFVG(c1, c2, c3 AnalysisCandle) *FairValueGap {
	// Bullish FVG: candle1 (bearish) low > candle3 (bullish) high is NOT the pattern
	// Correct bullish FVG: candle1 (bearish) close > candle3 (bullish) open creates a gap
	// The gap is the empty space between candle1's low and candle3's high
	// Standard definition: FVG = [c1.low, c3.high] where c1.low > c3.high (for bearish->bullish gap)
	// Actually: Bullish FVG forms when a bearish candle is followed by a bullish candle,
	// leaving a gap where the low of the bearish candle is ABOVE the high of the bullish candle.
	// Wait, let me use the standard SMC definition:
	// Bullish FVG: c1 (bearish) low > c3 (bullish) high -> gap between c3.high and c1.low
	// Actually the common definition:
	// - If c1.close > c3.open, there's a bullish FVG at [c3.open, c1.close]
	// - Or more commonly: FVG = [c1.low, c3.high] with c1.low > c3.high (gap exists)
	
	// Let's use: bullish FVG occurs when c1 (bearish) has low above c3 (bullish) high
	// The gap is [c3.high, c1.low] - this is the unfilled area
	
	var gapLow, gapHigh float64
	
	// Standard definition: bullish FVG when c1 (bearish) low > c3 (bullish) high
	if c1.Low > c3.High {
		gapLow = c3.High
		gapHigh = c1.Low
	} else if c1.Close > c3.Open {
		// Mini gap using closes/opens
		gapLow = c3.Open
		gapHigh = c1.Close
	} else {
		return nil // no valid FVG
	}

	return &FairValueGap{
		ID:        generateFVGID("bullish", c1.Time, c3.Time),
		Type:      ZoneTypeBullishFVG,
		Direction: "bullish",
		PriceRange: [2]float64{gapLow, gapHigh},
		TimeRange: [2]int64{c1.Time, c3.Time},
		Status:    ZoneActive,
		Strength:  70,
	}
}

// NewBearishFVG creates a bearish FVG from a three-candle pattern:
// Candle 1 (left): bullish
// Candle 2 (middle): the gap
// Candle 3 (right): bearish
func NewBearishFVG(c1, c2, c3 AnalysisCandle) *FairValueGap {
	// Bearish FVG: c1 (bullish) high < c3 (bearish) low -> gap between c3.low and c1.high
	var gapLow, gapHigh float64
	
	if c1.High < c3.Low {
		gapLow = c1.High
		gapHigh = c3.Low
	} else if c1.Close < c3.Open {
		gapLow = c1.Close
		gapHigh = c3.Open
	} else {
		return nil // no valid FVG
	}

	return &FairValueGap{
		ID:        generateFVGID("bearish", c1.Time, c3.Time),
		Type:      ZoneTypeBearishFVG,
		Direction: "bearish",
		PriceRange: [2]float64{gapLow, gapHigh},
		TimeRange: [2]int64{c1.Time, c3.Time},
		Status:    ZoneActive,
		Strength:  70,
	}
}

// BreakerBlock represents a Breaker Order Block.
// When a bullish OB is mitigated (price returns to OB and breaks below it),
// the OB becomes a Breaker OB (now acting as resistance).
// Similarly for bearish OB -> Breaker.
type BreakerBlock struct {
	OrderBlock // embed OB fields
	BreakerPrice float64 `json:"breakerPrice"` // price at which the OB was invalidated/breached
	BreakerTime  int64   `json:"breakerTime"`  // when the breach occurred
}

// ZoneEntity is a generic interface for all zone types.
type ZoneEntity interface {
	GetID() string
	GetType() ZoneType
	GetDirection() string
	GetPriceRange() [2]float64
	GetStatus() ZoneStatus
	SetStatus(ZoneStatus)
	GetStrength() float64
}

// ZoneCollection manages a collection of zones with status tracking.
type ZoneCollection struct {
	zones      map[string]*OrderBlock // keyed by ID
	fvgs       map[string]*FairValueGap
	breakerOb  map[string]*BreakerBlock
}

// NewZoneCollection creates a new zone collection.
func NewZoneCollection() *ZoneCollection {
	return &ZoneCollection{
		zones:      make(map[string]*OrderBlock),
		fvgs:       make(map[string]*FairValueGap),
		breakerOb:  make(map[string]*BreakerBlock),
	}
}

// AddOB adds an order block to the collection, checking for conflicts.
func (z *ZoneCollection) AddOB(ob *OrderBlock) {
	// Check if a zone with same ID already exists
	if _, exists := z.zones[ob.ID]; exists {
		return // already exists
	}
	z.zones[ob.ID] = ob
}

// GetActiveOBs returns all active (unmitigated) order blocks.
func (z *ZoneCollection) GetActiveOBs() []*OrderBlock {
	var active []*OrderBlock
	for _, ob := range z.zones {
		if ob.Status == ZoneActive {
			active = append(active, ob)
		}
	}
	return active
}

// MitigateOB marks an order block as mitigated at the given price.
func (z *ZoneCollection) MitigateOB(obID string, mitigationPrice float64) {
	if ob, exists := z.zones[obID]; exists {
		ob.Status = ZoneMitigated
		ob.MitigationPrice = mitigationPrice
		// Convert to Breaker OB if price breaks through
		// (this is handled by the engine logic)
	}
}

// AddFVG adds a fair value gap to the collection.
func (z *ZoneCollection) AddFVG(fvg *FairValueGap) {
	if _, exists := z.fvgs[fvg.ID]; exists {
		return
	}
	z.fvgs[fvg.ID] = fvg
}

// GetActiveFVGs returns all active (unmitigated) fair value gaps.
func (z *ZoneCollection) GetActiveFVGs() []*FairValueGap {
	var active []*FairValueGap
	for _, fvg := range z.fvgs {
		if fvg.Status == ZoneActive {
			active = append(active, fvg)
		}
	}
	return active
}

// MitigateFVG marks an FVG as mitigated at the given price.
func (z *ZoneCollection) MitigateFVG(fvgID string, mitigationPrice float64) {
	if fvg, exists := z.fvgs[fvgID]; exists {
		fvg.Status = ZoneMitigated
	}
}

// AddBreakerOB adds a breaker order block.
func (z *ZoneCollection) AddBreakerOB(breaker *BreakerBlock) {
	z.breakerOb[breaker.ID] = breaker
}

// MitigateOB marks this order block as mitigated at the given price.
func (ob *OrderBlock) MitigateOB(mitigationPrice float64) {
	ob.Status = ZoneMitigated
	ob.MitigationPrice = mitigationPrice
}

func generateOBID(direction string, ts int64) string {
	return fmt.Sprintf("ob-%s-%d", direction, ts)
}

func generateFVGID(direction string, t1, t2 int64) string {
	return fmt.Sprintf("fvg-%s-%d-%d", direction, t1, t2)
}

// GetActiveBreakerOBs returns all active breaker order blocks.
func (z *ZoneCollection) GetActiveBreakerOBs() []*BreakerBlock {
	var active []*BreakerBlock
	for _, ob := range z.breakerOb {
		active = append(active, ob)
	}
	return active
}