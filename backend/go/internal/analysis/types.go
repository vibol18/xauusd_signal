package analysis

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
}

// Timeframe identifiers.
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

// SMCConcepts are the signal concepts the confluence engine scores.
type SMCConcepts string

const (
	ConceptSwingHigh     SMCConcepts = "SWING_HIGH"
	ConceptSwingLow      SMCConcepts = "SWING_LOW"
	ConceptBOS           SMCConcepts = "BOS"
	ConceptCHOCH         SMCConcepts = "CHOCH"
	ConceptMSS           SMCConcepts = "MSS"
	ConceptBullishOB     SMCConcepts = "BULLISH_ORDER_BLOCK"
	ConceptBearishOB     SMCConcepts = "BEARISH_ORDER_BLOCK"
	ConceptBullishFVG    SMCConcepts = "BULLISH_FVG"
	ConceptBearishFVG    SMCConcepts = "BEARISH_FVG"
	ConceptLiquiditySweep SMCConcepts = "LIQUIDITY_SWEEP"
	ConceptEQH           SMCConcepts = "EQH"
	ConceptEQL           SMCConcepts = "EQL"
	ConceptPDH           SMCConcepts = "PDH"
	ConceptPDL           SMCConcepts = "PDL"
	ConceptPWH           SMCConcepts = "PWH"
	ConceptPWL           SMCConcepts = "PWL"
	ConceptPMH           SMCConcepts = "PMH"
	ConceptPML           SMCConcepts = "PML"
)

// ZoneType is the type of SMC zone.
type ZoneType string

const (
	ZoneOB        ZoneType = "OB"
	ZoneBreaker   ZoneType = "Breaker"
	ZoneFVG       ZoneType = "FVG"
	ZoneTypeBullishFVG ZoneType = "BULLISH_FVG"
	ZoneTypeBearishFVG ZoneType = "BEARISH_FVG"
	ZoneTypeBullishOB  ZoneType = "BULLISH_OB"
	ZoneTypeBearishOB  ZoneType = "BEARISH_OB"
	ZoneEQH       ZoneType = "EQH"
	ZoneEQL       ZoneType = "EQL"
	ZonePDH       ZoneType = "PDH"
	ZonePDL       ZoneType = "PDL"
	ZonePWH       ZoneType = "PWH"
	ZonePWL       ZoneType = "PWL"
	ZonePMH       ZoneType = "PMH"
	ZonePML       ZoneType = "PML"
)

// Zone represents an SMC zone with its mitigation state.
type Zone struct {
	ID        string     `json:"id"`
	Type      ZoneType   `json:"type"`
	Direction string     `json:"direction"` // "bullish" | "bearish"
	PriceRange [2]float64 `json:"priceRange"` // [low, high]
	TimeRange [2]int64  `json:"timeRange"`  // [openTime, closeTime] Unix seconds
	Status      ZoneStatus `json:"status"`     // "active" | "mitigated" | "invalidated"
	Strength    float64    `json:"strength"`   // 0-100
}

// ZoneStatus is the mitigation state of a zone.
type ZoneStatus string

const (
	ZoneActive    ZoneStatus = "active"
	ZoneMitigated ZoneStatus = "mitigated"
	ZoneInvalidated ZoneStatus = "invalidated"
)

// ConceptScore is one scored analysis concept. Score is -100..+100.
type ConceptScore struct {
	Concept SMCConcepts `json:"concept"`
	Score   float64     `json:"score"`
	Reason  string      `json:"reason"`
}