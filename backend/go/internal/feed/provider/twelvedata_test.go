package provider

import (
	"encoding/json"
	"testing"
	"time"
)

func TestParseTwelveDataCandlesConvertsStringsAndSortsOldestFirst(t *testing.T) {
	const response = `{
		"status":"ok",
		"values":[
			{"datetime":"2026-11-30 00:15:00","open":"2652.50","high":"2654.00","low":"2651.25","close":"2653.75","volume":"12"},
			{"datetime":"2026-11-30 00:00:00","open":"2650.00","high":"2653.00","low":"2649.50","close":"2652.50","volume":"8"}
		]
	}`
	var body struct {
		Values []twelveDataValue `json:"values"`
	}
	if err := json.Unmarshal([]byte(response), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	got := parseTwelveDataCandles(body.Values, "XAUUSD", "M15")
	if len(got) != 2 {
		t.Fatalf("expected 2 candles, got %d", len(got))
	}
	first, second := got[0], got[1]
	if first.Time >= second.Time {
		t.Fatalf("candles must be oldest-first: %d then %d", first.Time, second.Time)
	}
	if want := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC).Unix(); first.Time != want {
		t.Fatalf("first candle time = %d, want %d", first.Time, want)
	}
	if first.Open != 2650 || first.High != 2653 || first.Low != 2649.5 || first.Close != 2652.5 || first.Volume != 8 {
		t.Fatalf("first candle string fields were not converted: %+v", first)
	}
	if second.Open != 2652.5 || second.Close != 2653.75 || second.Volume != 12 {
		t.Fatalf("second candle string fields were not converted: %+v", second)
	}
}

func TestTwelveSymbolNormalizesXAUUSD(t *testing.T) {
	if got := twelveSymbol("XAUUSD"); got != "XAU/USD" {
		t.Fatalf("twelveSymbol(XAUUSD) = %q, want XAU/USD", got)
	}
}
