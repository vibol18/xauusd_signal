package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/xau-signals/go-backend/internal/models"
)

// Pyth streams free XAUUSD reference prices from Polymarket's legacy RTDS
// WebSocket. The equity_prices topic carries Pyth-sourced prices; no key is
// required. RTDS uses a text "PING" heartbeat instead of WebSocket pings.
type Pyth struct {
	creds  Credentials
	stream *streamer
}

func newPyth(c Credentials) *Pyth {
	wsURL := strings.TrimSpace(c.PythWSURL)
	if wsURL == "" {
		wsURL = "wss://ws-live-data.polymarket.com"
	}
	symbol := pythSymbol(c.Symbol)
	if symbol == "" {
		symbol = "XAUUSD"
	}
	p := &Pyth{creds: c}
	subscribe := func(conn *websocket.Conn) error {
		return conn.WriteJSON(map[string]any{
			"action": "subscribe",
			"subscriptions": []map[string]any{
				{"topic": "equity_prices", "type": "update", "filters": symbol},
			},
		})
	}
	p.stream = newStreamer("pyth", wsURL, nil, subscribe, p.parse)
	p.stream.pingEvery = 5 * time.Second
	p.stream.pingText = "PING"
	return p
}

// pythSymbol normalises XAUUSD / XAU/USD / xauusd to the RTDS symbol.
func pythSymbol(symbol string) string {
	s := strings.ToUpper(strings.TrimSpace(symbol))
	s = strings.ReplaceAll(s, "/", "")
	s = strings.ReplaceAll(s, "_", "")
	return s
}

type pythFrame struct {
	Topic     string `json:"topic"`
	Type      string `json:"type"`
	Timestamp any    `json:"timestamp"`
	Time      any    `json:"time"`
	Symbol    string `json:"symbol"`
	Payload   struct {
		Symbol    string `json:"symbol"`
		Value     any    `json:"value"`
		Price     any    `json:"price"`
		Bid       any    `json:"bid"`
		Ask       any    `json:"ask"`
		Timestamp any    `json:"timestamp"`
	} `json:"payload"`
}

func (p *Pyth) parse(raw []byte) ([]models.Tick, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "PONG" {
		return nil, true
	}
	var frame pythFrame
	if err := json.Unmarshal(raw, &frame); err != nil {
		return nil, true
	}
	if !strings.EqualFold(frame.Topic, "equity_prices") {
		return nil, true
	}
	if frame.Type != "" && !strings.EqualFold(frame.Type, "update") {
		return nil, true
	}
	symbol := pythSymbol(frame.Payload.Symbol)
	if symbol == "" {
		symbol = pythSymbol(frame.Symbol)
	}
	wanted := pythSymbol(p.creds.Symbol)
	if wanted == "" {
		wanted = "XAUUSD"
	}
	if symbol == "" || !strings.EqualFold(symbol, wanted) {
		return nil, true
	}
	rawPrice := frame.Payload.Value
	if rawPrice == nil {
		rawPrice = frame.Payload.Price
	}
	price, ok := asFloat64(rawPrice)
	if !ok || price <= 0 {
		return nil, true
	}
	ts := frame.Payload.Timestamp
	if ts == nil {
		ts = frame.Timestamp
	}
	if ts == nil {
		ts = frame.Time
	}
	tsMillis := millisecondsFromAny(ts)
	if tsMillis == 0 {
		if s, ok := ts.(string); ok {
			tsMillis = millisecondsFromAny(unixSecondsFromString(s)) * 1000
		}
	}
	bid, bidOK := asFloat64(frame.Payload.Bid)
	ask, askOK := asFloat64(frame.Payload.Ask)
	tick, valid := spreadQuote(symbol, float64(tsMillis), price)
	if !valid {
		return nil, true
	}
	if bidOK && askOK && bid > 0 && ask >= bid {
		tick.Bid, tick.Ask = bid, ask
	}
	return []models.Tick{tick}, false
}

func (p *Pyth) Name() string { return "pyth" }

func (p *Pyth) Connect(ctx context.Context) error { return p.stream.connect() }

func (p *Pyth) Subscribe(symbols []string) (<-chan models.Tick, error) {
	return p.stream.subscribeTicks()
}

func (p *Pyth) Close() error { return p.stream.close() }

// Backfill is not offered by the RTDS equity price stream. Other providers in
// the failover chain supply historical candles.
func (p *Pyth) Backfill(ctx context.Context, symbol, timeframe string, days int) ([]models.Candle, error) {
	return nil, fmt.Errorf("pyth: historical candles are not available from the RTDS equity price stream")
}
