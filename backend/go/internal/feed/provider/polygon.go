package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/xau-signals/go-backend/internal/models"
)

// Polygon consumes the Forex WebSocket stream and the aggregates (REST) API.
type Polygon struct {
	creds  Credentials
	stream *streamer
}

func newPolygon(c Credentials) *Polygon {
	p := &Polygon{creds: c}
	channel := polygonTicker(c.Symbol)
	subscribe := func(conn *websocket.Conn) error {
		if err := conn.WriteJSON(map[string]any{"action": "auth", "params": c.PolygonAPIKey}); err != nil {
			return err
		}
		// Give the server a moment to process auth before subscribing.
		time.Sleep(150 * time.Millisecond)
		return conn.WriteJSON(map[string]any{"action": "subscribe", "params": channel})
	}
	p.stream = newStreamer("polygon", "wss://socket.polygon.io/forex", nil, subscribe, p.parse)
	return p
}

func polygonTicker(symbol string) string {
	s := strings.TrimSpace(symbol)
	if strings.HasPrefix(strings.ToUpper(s), "C:") {
		return s
	}
	if len(s) == 6 {
		return "C:" + s[:3] + "/" + s[3:]
	}
	return "C:" + s
}

func (p *Polygon) parse(raw []byte) ([]models.Tick, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed[0] != '[' {
		return nil, true // status/control frames are objects
	}
	var events []struct {
		Event  string `json:"ev"`
		Symbol string `json:"sym"`
		Bid    any    `json:"b"`
		Ask    any    `json:"a"`
		Price  any    `json:"p"`
		Time   any    `json:"t"`
	}
	if err := json.Unmarshal(raw, &events); err != nil {
		return nil, true
	}
	out := make([]models.Tick, 0, len(events))
	for _, e := range events {
		if e.Event == "" || strings.EqualFold(e.Event, "status") {
			continue
		}
		bid, bok := asFloat64(e.Bid)
		ask, aok := asFloat64(e.Ask)
		price, pok := asFloat64(e.Price)
		if !pok {
			price = (bid + ask) / 2
		}
		if !pok && (!bok || !aok) {
			continue
		}
		if !bok || !aok {
			tick, ok := spreadQuote(e.Symbol, float64(millisecondsFromAny(e.Time)), price)
			if ok {
				out = append(out, tick)
			}
			continue
		}
		out = append(out, models.Tick{
			Symbol: e.Symbol, Time: int64(millisecondsFromAny(e.Time) / 1000),
			Bid: bid, Ask: ask, Volume: 1,
		})
	}
	return out, false
}

func (p *Polygon) Name() string { return "polygon" }

func (p *Polygon) Connect(ctx context.Context) error { return p.stream.connect() }

func (p *Polygon) Subscribe(symbols []string) (<-chan models.Tick, error) {
	return p.stream.subscribeTicks()
}

func (p *Polygon) Close() error { return p.stream.close() }

// Backfill pages through v2 aggregates in 30-day windows.
func (p *Polygon) Backfill(ctx context.Context, symbol, timeframe string, days int) ([]models.Candle, error) {
	multiplier, unit, err := polygonAggregate(timeframe)
	if err != nil {
		return nil, err
	}
	if symbol == "" {
		symbol = p.creds.Symbol
	}
	if days <= 0 {
		return []models.Candle{}, nil
	}
	end := time.Now().UTC()
	limit := end.AddDate(0, 0, -days)
	out := make([]models.Candle, 0)
	for end.After(limit) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		start := end.Add(-30 * 24 * time.Hour)
		if start.Before(limit) {
			start = limit
		}
		q := url.Values{}
		q.Set("adjusted", "true")
		q.Set("sort", "asc")
		q.Set("limit", "50000")
		q.Set("apiKey", p.creds.PolygonAPIKey)
		path := fmt.Sprintf("https://api.polygon.io/v2/aggs/ticker/%s/range/%d/%s/%d/%d?%s",
			url.PathEscape(polygonTicker(symbol)), multiplier, unit,
			start.UnixMilli(), end.UnixMilli(), q.Encode())
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		var body struct {
			Status  string `json:"status"`
			Results []struct {
				Open      any `json:"o"`
				High      any `json:"h"`
				Low       any `json:"l"`
				Close     any `json:"c"`
				Volume    any `json:"v"`
				Timestamp any `json:"t"`
			} `json:"results"`
		}
		if err := doJSON(ctx, req, &body); err != nil {
			return nil, fmt.Errorf("polygon backfill: %w", err)
		}
		for _, r := range body.Results {
			ts := int64(millisecondsFromAny(r.Timestamp) / 1000)
			o, e1 := asFloat64(r.Open)
			h, e2 := asFloat64(r.High)
			l, e3 := asFloat64(r.Low)
			c, e4 := asFloat64(r.Close)
			vol, _ := asFloat64(r.Volume)
			if ts > 0 && e1 && e2 && e3 && e4 {
				out = append(out, models.Candle{
					Symbol: symbol, Timeframe: timeframe, Time: ts,
					Open: o, High: h, Low: l, Close: c, Volume: vol, Closed: true,
				})
			}
		}
		end = start.Add(-time.Millisecond)
	}
	dedupeCandles(out)
	return out, nil
}

func polygonAggregate(tf string) (int, string, error) {
	switch strings.ToUpper(tf) {
	case models.TFM1:
		return 1, "minute", nil
	case models.TFM5:
		return 5, "minute", nil
	case models.TFM15:
		return 15, "minute", nil
	case models.TFM30:
		return 30, "minute", nil
	case models.TFH1:
		return 1, "hour", nil
	case models.TFH4:
		return 4, "hour", nil
	case models.TFD1:
		return 1, "day", nil
	default:
		return 0, "", fmt.Errorf("polygon: unsupported timeframe %q", tf)
	}
}
