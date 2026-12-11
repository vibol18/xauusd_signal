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

// Finnhub consumes trade prints from the WebSocket API and falls back to the
// stock/candle REST endpoint for history.
//
// TODO(finnhub): Finnhub is primarily an equities feed. XAUUSD coverage depends
// on the plan; if the upstream returns s!="ok" the backfill simply yields an
// empty series and the public or Twelve Data feed can be selected instead.
type Finnhub struct {
	creds  Credentials
	stream *streamer
}

func newFinnhub(c Credentials) *Finnhub {
	f := &Finnhub{creds: c}
	streamURL := fmt.Sprintf("wss://ws.finnhub.io?token=%s", url.QueryEscape(c.FinnhubAPIKey))
	symbol := strings.TrimSpace(c.Symbol)
	subscribe := func(conn *websocket.Conn) error {
		return conn.WriteJSON(map[string]any{"type": "subscribe", "symbol": symbol})
	}
	f.stream = newStreamer("finnhub", streamURL, nil, subscribe, f.parse)
	return f
}

func (f *Finnhub) parse(raw []byte) ([]models.Tick, bool) {
	var m struct {
		Type string `json:"type"`
		Data []struct {
			Symbol string `json:"s"`
			Price  any    `json:"p"`
			Time   any    `json:"t"`
			Volume any    `json:"v"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, true
	}
	if !strings.EqualFold(m.Type, "trade") || len(m.Data) == 0 {
		return nil, true
	}
	out := make([]models.Tick, 0, len(m.Data))
	for _, d := range m.Data {
		price, ok1 := asFloat64(d.Price)
		vol, ok2 := asFloat64(d.Volume)
		if !ok1 || !ok2 {
			continue
		}
		symbol := d.Symbol
		if symbol == "" {
			symbol = f.creds.Symbol
		}
		tick, ok := spreadQuote(symbol, float64(millisecondsFromAny(d.Time)), price)
		if ok {
			tick.Volume = vol
			out = append(out, tick)
		}
	}
	return out, false
}

func (f *Finnhub) Name() string { return "finnhub" }

func (f *Finnhub) Connect(ctx context.Context) error { return f.stream.connect() }

func (f *Finnhub) Subscribe(symbols []string) (<-chan models.Tick, error) {
	return f.stream.subscribeTicks()
}

func (f *Finnhub) Close() error { return f.stream.close() }

// Backfill requests 1-minute or 1-hour bars and aggregates H4 locally when
// necessary (Finnhub has no native 4h resolution).
func (f *Finnhub) Backfill(ctx context.Context, symbol, timeframe string, days int) ([]models.Candle, error) {
	resolution, aggregate, err := finnhubResolution(timeframe)
	if err != nil {
		return nil, err
	}
	if symbol == "" {
		symbol = f.creds.Symbol
	}
	if days <= 0 {
		return []models.Candle{}, nil
	}
	step, err := models.TimeframeDuration(timeframe)
	if err != nil {
		return nil, err
	}
	// At most 5000 bars per request; keep windows safely below that.
	window := time.Duration(5000) * step
	if window > 30*24*time.Hour {
		window = 30 * 24 * time.Hour
	}
	end := time.Now().UTC()
	limit := end.AddDate(0, 0, -days)
	out := make([]models.Candle, 0)
	for end.After(limit) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		start := end.Add(-window)
		if start.Before(limit) {
			start = limit
		}
		q := url.Values{}
		q.Set("symbol", strings.TrimSpace(symbol))
		q.Set("resolution", resolution)
		q.Set("from", fmt.Sprint(start.Unix()))
		q.Set("to", fmt.Sprint(end.Unix()))
		q.Set("token", f.creds.FinnhubAPIKey)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			"https://finnhub.io/api/v1/stock/candle?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		var body struct {
			Status string    `json:"s"`
			T      []int64   `json:"t"`
			O      []float64 `json:"o"`
			H      []float64 `json:"h"`
			L      []float64 `json:"l"`
			C      []float64 `json:"c"`
			V      []float64 `json:"v"`
		}
		if err := doJSON(ctx, req, &body); err != nil {
			return nil, fmt.Errorf("finnhub backfill: %w", err)
		}
		n := len(body.T)
		for _, size := range []int{len(body.O), len(body.H), len(body.L), len(body.C), len(body.V)} {
			if size < n {
				n = size
			}
		}
		for i := 0; i < n; i++ {
			out = append(out, models.Candle{
				Symbol: symbol, Timeframe: timeframe, Time: body.T[i],
				Open: body.O[i], High: body.H[i], Low: body.L[i], Close: body.C[i],
				Volume: body.V[i], Closed: true,
			})
		}
		end = start.Add(-time.Second)
	}
	if aggregate {
		base, err := aggregateCandles(out, timeframe, true)
		if err != nil {
			return nil, err
		}
		out = base
	}
	dedupeCandles(out)
	return out, nil
}

func finnhubResolution(tf string) (string, bool, error) {
	switch strings.ToUpper(tf) {
	case models.TFM1:
		return "1", false, nil
	case models.TFM5:
		return "5", false, nil
	case models.TFM15:
		return "15", false, nil
	case models.TFM30:
		return "30", false, nil
	case models.TFH1, models.TFH4:
		return "60", strings.EqualFold(tf, models.TFH4), nil
	case models.TFD1:
		return "D", false, nil
	default:
		return "", false, fmt.Errorf("finnhub: unsupported timeframe %q", tf)
	}
}
