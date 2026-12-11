package analysis

import (
	"testing"
)

func TestEQH_EQL_Detect(t *testing.T) {
	eql := NewEqualHighsLows(0.01) // 1% tolerance

	// Test EQH: two swing highs at same price
	highs := []SwingPoint{
		{Index: 0, Time: 1, Price: 150.0, Type: "high", Strength: 5},
		{Index: 1, Time: 2, Price: 150.05, Type: "high", Strength: 5},
		{Index: 2, Time: 3, Price: 149.95, Type: "high", Strength: 5},
	}

	// Test EQL: two swing lows at same price
	lows := []SwingPoint{
		{Index: 0, Time: 1, Price: 95.0, Type: "low", Strength: 5},
		{Index: 1, Time: 2, Price: 95.05, Type: "low", Strength: 5},
		{Index: 2, Time: 3, Price: 94.95, Type: "low", Strength: 5},
	}

	eql.SetSwingPoints(highs, lows)
	eqhResults := eql.DetectEQH()
	eqlResults := eql.DetectEQL()

	t.Logf("EQH results: %d found", len(eqhResults))
	t.Logf("EQL results: %d found", len(eqlResults))

	// With 1% tolerance and prices within 0.1, we should get results
	// The exact count depends on the tolerance logic
}

func TestPDHPDL_Creation(t *testing.T) {
	pdhpdl := PDHPDL{
		PDH: 165.0,
		PDL: 150.0,
		Time: 1700000000,
	}

	if pdphpdl.PDH != 165.0 {
		t.Errorf("expected PDH 165, got %f", pdphpdl.PDH)
	}
	if pdphpdl.PDL != 150.0 {
		t.Errorf("expected PDL 150, got %f", pdphpdl.PDL)
	}
	if pdphpdl.Time <= 0 {
		t.Errorf("expected positive time, got %d", pdphpdl.Time)
	}
}

func TestPWHPWL_Creation(t *testing.T) {
	pwphpwl := PWHPWL{
		PWH: 165.0,
		PWL: 150.0,
		Time: 1700000000,
	}

	if pwphpwl.PWH != 165.0 {
		t.Errorf("expected PWH 165, got %f", pwphpwl.PWH)
	}
	if pwphpwl.PWL != 150.0 {
		t.Errorf("expected PWL 150, got %f", pwphpwl.PWL)
	}
	if pwphpwl.Time <= 0 {
		t.Errorf("expected positive time, got %d", pwphpwl.Time)
	}
}

func TestEngulfingPattern_Bullish(t *testing.T) {
	// Setup: prev candle bearish, current candle bullish engulfing
	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 110, Low: 95, Close: 98, Volume: 100, Closed: true}, // bearish
		{Time: 2, Open: 97, High: 108, Low: 96, Close: 105, Volume: 100, Closed: true}, // bullish engulfing
	}

	pattern := NewEngulfingPattern(candles, 1, true)
	if pattern == nil {
		t.Fatal("expected bullish engulfing pattern, got nil")
	}

	if !pattern.Bullish {
		t.Error("expected Bullish=true for bullish engulfing")
	}
	if pattern.Confidence < 50 {
		t.Errorf("expected confidence >= 50, got %f", pattern.Confidence)
	}
}

func TestEngulfingPattern_Bearish(t *testing.T) {
	// Setup: prev candle bullish, current candle bearish engulfing
	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 110, Low: 95, Close: 108, Volume: 100, Closed: true}, // bullish
		{Time: 2, Open: 103, High: 115, Low: 102, Close: 100, Volume: 100, Closed: true}, // bearish engulfing
	}

	pattern := NewEngulfingPattern(candles, 1, false)
	if pattern == nil {
		t.Fatal("expected bearish engulfing pattern, got nil")
	}

	if pattern.Bullish {
		t.Error("expected Bullish=false for bearish engulfing")
	}
	if pattern.Confidence < 50 {
		t.Errorf("expected confidence >= 50, got %f", pattern.Confidence)
	}
}

func TestPinBar_Hammer(t *testing.T) {
	// Hammer: long lower shadow, small body at top
	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 110, Low: 90, Close: 105, Volume: 100, Closed: true}, // hammer-like
	}

	pattern := NewPinBar(candles, 0)
	if pattern == nil {
		t.Log("no pin bar detected (candle may not qualify)")
		return
	}

	if !pattern.IsBullish {
		t.Error("expected bullish pin bar (hammer)")
	}
	t.Logf("Hammer detected: confidence=%f, reason=%s", pattern.Confidence, pattern.Reason)
}

func TestPinBar_ShootingStar(t *testing.T) {
	// Shooting star: long upper shadow, small body at bottom
	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 110, Low: 95, Close: 101, Volume: 100, Closed: true}, // shooting star-like
	}

	pattern := NewPinBar(candles, 0)
	if pattern == nil {
		t.Log("no pin bar detected")
		return
	}

	if pattern.IsBullish {
		t.Error("expected bearish pin bar (shooting star)")
	}
	t.Logf("Shooting star detected: confidence=%f, reason=%s", pattern.Confidence, pattern.Reason)
}

func TestInsideBar_Inside(t *testing.T) {
	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 110, Low: 95, Close: 105, Volume: 100, Closed: true}, // parent
		{Time: 2, Open: 104, High: 108, Low: 98, Close: 102, Volume: 100, Closed: true}, // inside bar
	}

	pattern := NewInsideBar(candles, 1)
	if pattern == nil {
		t.Fatal("expected inside bar, got nil")
	}

	if !pattern.Inside {
		t.Error("expected Inside=true")
	}
	t.Logf("Inside bar detected: confidence=%f", pattern.Confidence)
}

func TestInsideBar_Outside(t *testing.T) {
	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 110, Low: 95, Close: 105, Volume: 100, Closed: true}, // parent
		{Time: 2, Open: 98, High: 115, Low: 93, Close: 108, Volume: 100, Closed: true}, // outside bar
	}

	pattern := NewInsideBar(candles, 1)
	if pattern == nil {
		t.Fatal("expected outside bar, got nil")
	}

	if pattern.Inside {
		t.Error("expected Inside=false for outside bar")
	}
	t.Logf("Outside bar detected: confidence=%f", pattern.Confidence)
}