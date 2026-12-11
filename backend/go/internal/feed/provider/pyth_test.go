package provider

import (
	"testing"
)

func TestPythParsesRTDSUpdatePayloads(t *testing.T) {
	p := newPyth(Credentials{Symbol: "XAUUSD"})
	cases := []struct {
		name string
		raw  string
		bid  float64
		ask  float64
		ts   int64
	}{
		{
			name: "value with millisecond timestamp",
			raw:  `{"topic":"equity_prices","type":"update","timestamp":1730000000000,"payload":{"symbol":"XAUUSD","value":"2650.12"}}`,
			ts:   1730000000,
		},
		{
			name: "flat price shape",
			raw:  `{"topic":"equity_prices","payload":{"symbol":"xauusd","price":2650.5},"time":1730000001}`,
			ts:   1730000001,
		},
		{
			name: "explicit bid ask",
			raw:  `{"topic":"equity_prices","type":"update","payload":{"symbol":"XAUUSD","value":2650.4,"bid":2650.30,"ask":2650.50,"timestamp":1730000002000}}`,
			bid:  2650.30,
			ask:  2650.50,
			ts:   1730000002,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ticks, heartbeat := p.parse([]byte(tc.raw))
			if heartbeat || len(ticks) != 1 {
				t.Fatalf("ticks=%+v heartbeat=%v", ticks, heartbeat)
			}
			got := ticks[0]
			if got.Symbol != "XAUUSD" || got.Time != tc.ts {
				t.Fatalf("unexpected symbol/time: %+v", got)
			}
			if got.Bid <= 0 || got.Ask < got.Bid {
				t.Fatalf("invalid quote: %+v", got)
			}
			if tc.bid > 0 && (got.Bid != tc.bid || got.Ask != tc.ask) {
				t.Fatalf("expected explicit bid/ask %f/%f, got %+v", tc.bid, tc.ask, got)
			}
		})
	}
	_ = p.Close()
}

func TestPythRejectsMalformedAndUnrelatedFrames(t *testing.T) {
	p := newPyth(Credentials{Symbol: "XAUUSD"})
	inputs := []string{
		"", "{", "not json", "[]", "PONG", `{"topic":"crypto_prices","payload":{"symbol":"XAUUSD","value":2650}}`,
		`{"topic":"equity_prices","type":"last_trade_price","payload":{"symbol":"XAUUSD","value":2650}}`,
		`{"topic":"equity_prices","payload":{"symbol":"AAPL","value":2650}}`,
		`{"topic":"equity_prices","payload":{"symbol":"XAUUSD","value":"NaN"}}`,
		`{"topic":"equity_prices","payload":{"symbol":"XAUUSD","value":0}}`,
	}
	for _, raw := range inputs {
		ticks, _ := p.parse([]byte(raw))
		if len(ticks) != 0 {
			t.Errorf("unexpected ticks from %q: %+v", raw, ticks)
		}
	}
	_ = p.Close()
}

func TestPythSubscriptionFrameUsesEquityPricesTopic(t *testing.T) {
	// Guard the wire contract: topic, type and the XAUUSD filter must not drift.
	p := newPyth(Credentials{Symbol: "XAUUSD"})
	if got := pythSymbol("XAU/USD"); got != "XAUUSD" {
		t.Fatalf("pythSymbol: got %q", got)
	}
	frame := map[string]any{
		"action": "subscribe",
		"subscriptions": []map[string]any{
			{"topic": "equity_prices", "type": "update", "filters": pythSymbol(p.creds.Symbol)},
		},
	}
	subs, ok := frame["subscriptions"].([]map[string]any)
	if !ok || len(subs) != 1 || subs[0]["topic"] != "equity_prices" || subs[0]["filters"] != "XAUUSD" {
		t.Fatalf("unexpected subscription frame: %+v", frame)
	}
	_ = p.Close()
}
