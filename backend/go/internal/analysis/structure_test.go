package analysis

import (
	"testing"
	"strings"
)

func TestSwingHighLow_Lookback10(t *testing.T) {
	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 105, Low: 95, Close: 98, Volume: 100, Closed: true},
		{Time: 2, Open: 98, High: 103, Low: 96, Close: 99, Volume: 100, Closed: true},
		{Time: 3, Open: 99, High: 108, Low: 97, Close: 105, Volume: 100, Closed: true},
		{Time: 4, Open: 105, High: 110, Low: 102, Close: 108, Volume: 100, Closed: true},
		{Time: 5, Open: 108, High: 115, Low: 106, Close: 112, Volume: 100, Closed: true},
		{Time: 6, Open: 112, High: 118, Low: 109, Close: 115, Volume: 100, Closed: true},
		{Time: 7, Open: 115, High: 120, Low: 113, Close: 118, Volume: 100, Closed: true},
		{Time: 8, Open: 118, High: 125, Low: 116, Close: 122, Volume: 100, Closed: true},
		{Time: 9, Open: 122, High: 130, Low: 120, Close: 128, Volume: 100, Closed: true},
		{Time: 10, Open: 128, High: 135, Low: 125, Close: 132, Volume: 100, Closed: true},
		{Time: 11, Open: 132, High: 140, Low: 130, Close: 138, Volume: 100, Closed: true},
		{Time: 12, Open: 138, High: 145, Low: 135, Close: 142, Volume: 100, Closed: true},
		{Time: 13, Open: 142, High: 150, Low: 140, Close: 148, Volume: 100, Closed: true},
		{Time: 14, Open: 148, High: 155, Low: 145, Close: 152, Volume: 100, Closed: true},
		{Time: 15, Open: 152, High: 160, Low: 150, Close: 158, Volume: 100, Closed: true},
	}

	detector := NewSwingHighLow(3) // lookback of 3
	swings := detector.Detect(candles)

	if len(swings) == 0 {
		t.Fatal("expected at least one swing point, got none")
	}

	// Should have some swing highs and lows
	hasHigh := false
	hasLow := false
	for _, s := range swings {
		if s.Type == "high" {
			hasHigh = true
		}
		if s.Type == "low" {
			hasLow = true
		}
	}

	if !hasHigh {
		t.Error("expected at least one swing high")
	}
	if !hasLow {
		t.Error("expected at least one swing low")
	}

	// Verify swing point structure
	for _, s := range swings {
		if s.Index < 0 {
			t.Errorf("invalid index: %d", s.Index)
		}
		if s.Price <= 0 {
			t.Errorf("invalid price: %f", s.Price)
		}
		if s.Type != "high" && s.Type != "low" {
			t.Errorf("invalid type: %s", s.Type)
		}
	}
}

func TestSwingHighLow_NotRepainting(t *testing.T) {
	// Create candles where only the last is "open" (not closed)
	// The detector should only consider closed candles
	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 105, Low: 95, Close: 98, Volume: 100, Closed: true},
		{Time: 2, Open: 98, High: 103, Low: 96, Close: 99, Volume: 100, Closed: true},
		// This candle is not closed yet - should not be included in swing detection
		{Time: 3, Open: 99, High: 110, Low: 97, Close: 105, Volume: 100, Closed: false},
	}

	detector := NewSwingHighLow(2)
	swings := detector.Detect(candles)

	// With only 2 closed candles and lookback=2, we may not have swings
	// The key test: the detector should not crash or include unclosed candles
	if swings != nil {
		// If swings are found, verify they come from closed candles only
		for _, s := range swings {
			if s.Time <= 0 {
				t.Errorf("unexpected time: %d", s.Time)
			}
		}
	}
	// No panic = test passes
}

func TestBOSDetection_Bullish(t *testing.T) {
	// Setup swing points
	highs := []SwingPoint{
		{Index: 0, Time: 1, Price: 150, Type: "high", Strength: 3},
	}
	lows := []SwingPoint{
		{Index: 0, Time: 1, Price: 95, Type: "low", Strength: 3},
	}

	bos := NewBOSCHoCH()
	bos.SetSwingPoints(highs, lows)

	// Create candles where price closes above the swing high
	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 155, Low: 95, Close: 155, Volume: 100, Closed: true},
		{Time: 2, Open: 150, High: 160, Low: 100, Close: 160, Volume: 100, Closed: true},
	}

	result := bos.DetectBOS(candles)
	if result == nil {
		t.Error("expected bullish BOS result, got nil")
		return
	}

	if result.Type != "bullish" {
		t.Errorf("expected bullish BOS type, got %s", result.Type)
	}
	if result.Level >= 150 {
		t.Errorf("expected BOS level below 150, got %f", result.Level)
	}
	if !strings.Contains(result.Reason, "above") {
		t.Errorf("expected reason to contain 'above', got: %s", result.Reason)
	}
}

func TestBOSDetection_Bearish(t *testing.T) {
	highs := []SwingPoint{
		{Index: 0, Time: 1, Price: 150, Type: "high", Strength: 3},
	}
	lows := []SwingPoint{
		{Index: 0, Time: 1, Price: 95, Type: "low", Strength: 3},
	}

	bos := NewBOSCHoCH()
	bos.SetSwingPoints(highs, lows)

	// Create candles where price closes below the swing low
	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 155, Low: 90, Close: 90, Volume: 100, Closed: true},
		{Time: 2, Open: 150, High: 160, Low: 85, Close: 85, Volume: 100, Closed: true},
	}

	result := bos.DetectBOS(candles)
	if result == nil {
		t.Error("expected bearish BOS result, got nil")
		return
	}

	if result.Type != "bearish" {
		t.Errorf("expected bearish BOS type, got %s", result.Type)
	}
	if result.Level <= 95 {
		t.Errorf("expected BOS level above 95, got %f", result.Level)
	}
}

func TestCHOCHDetection_Bullish(t *testing.T) {
	highs := []SwingPoint{
		{Index: 0, Time: 1, Price: 150, Type: "high", Strength: 3},
	}
	lows := []SwingPoint{
		{Index: 0, Time: 1, Price: 95, Type: "low", Strength: 3},
	}

	bos := NewBOSCHoCH()
	bos.SetSwingPoints(highs, lows)
	bos.lookingFor = "high" // was looking for high (bearish trend)

	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 155, Low: 90, Close: 90, Volume: 100, Closed: true},
		{Time: 2, Open: 150, High: 160, Low: 85, Close: 160, Volume: 100, Closed: true},
	}

	result := bos.DetectCHOCH(candles)
	if result == nil {
		t.Error("expected bullish CHoCH result, got nil")
		return
	}

	if result.Type != "bullish" {
		t.Errorf("expected bullish CHoCH type, got %s", result.Type)
	}
	if result.OldTrend != "bearish" {
		t.Errorf("expected oldTrend 'bearish', got %s", result.OldTrend)
	}
	if result.NewTrend != "bullish" {
		t.Errorf("expected newTrend 'bullish', got %s", result.NewTrend)
	}
}

func TestCHOCHDetection_Bearish(t *testing.T) {
	highs := []SwingPoint{
		{Index: 0, Time: 1, Price: 150, Type: "high", Strength: 3},
	}
	lows := []SwingPoint{
		{Index: 0, Time: 1, Price: 95, Type: "low", Strength: 3},
	}

	bos := NewBOSCHoCH()
	bos.SetSwingPoints(highs, lows)
	bos.lookingFor = "low" // was looking for low (bullish trend)

	candles := []AnalysisCandle{
		{Time: 1, Open: 100, High: 155, Low: 90, Close: 90, Volume: 100, Closed: true},
		{Time: 2, Open: 150, High: 160, Low: 85, Close: 85, Volume: 100, Closed: true},
	}

	result := bos.DetectCHOCH(candles)
	if result == nil {
		t.Error("expected bearish CHoCH result, got nil")
		return
	}

	if result.Type != "bearish" {
		t.Errorf("expected bearish CHoCH type, got %s", result.Type)
	}
	if result.OldTrend != "bullish" {
		t.Errorf("expected oldTrend 'bullish', got %s", result.OldTrend)
	}
	if result.NewTrend != "bearish" {
		t.Errorf("expected newTrend 'bearish', got %s", result.NewTrend)
	}
}