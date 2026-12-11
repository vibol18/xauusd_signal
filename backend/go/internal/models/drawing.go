package models

// DrawingPoint is one anchor of a chart drawing in chart coordinates.
// Time is Unix seconds (candle bucket open time); Price is the Y value.
// Drawings are always stored in these coordinates, never in pixels, so they
// stay anchored across zoom, scroll, resize and timeframe changes.
type DrawingPoint struct {
	Time  int64   `json:"time"`
	Price float64 `json:"price"`
}

// Drawing is a persisted user drawing on a symbol's chart.
type Drawing struct {
	ID             string         `json:"id"`
	UserID         string         `json:"userId,omitempty"`
	Symbol         string         `json:"symbol"`
	ToolType       string         `json:"toolType"`
	Points         []DrawingPoint `json:"points"`
	Style          map[string]any `json:"style"`
	Text           string         `json:"text"`
	TimeframeScope string         `json:"timeframeScope"` // "all" or CSV of timeframes
	Locked         bool           `json:"locked"`
	Visible        bool           `json:"visible"`
	ZIndex         int            `json:"zIndex"`
	CreatedAt      int64          `json:"createdAt"`
	UpdatedAt      int64          `json:"updatedAt"`
	DeletedAt      int64          `json:"deletedAt,omitempty"`
}

// ChartLayout is a named saved chart preset (visibility, overlays, timeframe).
type ChartLayout struct {
	ID        string         `json:"id"`
	UserID    string         `json:"userId,omitempty"`
	Symbol    string         `json:"symbol"`
	Name      string         `json:"name"`
	Config    map[string]any `json:"config"`
	CreatedAt int64          `json:"createdAt"`
	UpdatedAt int64          `json:"updatedAt"`
}

// DrawingToolTypes is the canonical allow-list of persisted tool identifiers.
// It is intentionally the full planned set so the backend never needs a change
// when the frontend enables additional tools.
var DrawingToolTypes = map[string]struct{}{
	"trendLine": {}, "ray": {}, "extendedLine": {}, "horizontalLine": {},
	"horizontalRay": {}, "verticalLine": {}, "crossLine": {},
	"parallelChannel": {}, "regressionTrend": {}, "pitchfork": {},
	"fibRetracement": {}, "fibExtension": {}, "fibChannel": {}, "fibTimeZone": {},
	"fibFan": {}, "fibCircles": {},
	"gannFan": {}, "gannBox": {},
	"xabcd": {}, "cypher": {}, "abcd": {}, "trianglePattern": {},
	"threeDrives": {}, "headShoulders": {}, "elliottImpulse": {}, "elliottCorrection": {},
	"longPosition": {}, "shortPosition": {}, "priceRange": {}, "dateRange": {},
	"datePriceRange": {}, "projection": {},
	"rectangle": {}, "rotatedRectangle": {}, "ellipse": {}, "triangle": {},
	"arc": {}, "path": {}, "polyline": {},
	"brush": {}, "highlighter": {},
	"text": {}, "note": {}, "callout": {}, "priceLabel": {}, "arrowMarker": {}, "flag": {},
	"ruler": {}, "measure": {},
}

// ValidDrawingTool reports whether a tool type may be persisted.
func ValidDrawingTool(tool string) bool {
	_, ok := DrawingToolTypes[tool]
	return ok
}
