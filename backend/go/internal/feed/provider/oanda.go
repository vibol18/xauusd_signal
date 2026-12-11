package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/xau-signals/go-backend/internal/models"
)

// Oanda streams live pricing from the OANDA v3 Pricing Stream API and
// backfills candles from the v3 Instruments Candles REST endpoint.
type Oanda struct {
	creds    Credentials
	stream   *streamer
	restBase string
}

func newOanda(c Credentials) *Oanda {
	if c.OandaEnv == "" {
		c.OandaEnv = "practice"
	}
	// OANDA v20 practice/live endpoints (the /v3 path is correct for v20).
	base := "https://api-fxpractice.oanda.com"
	streamHost := "wss://stream-fxpractice.oanda.com"
	if strings.EqualFold(c.OandaEnv, "live") {
		base = "https://api-fxtrade.oanda.com"
		streamHost = "wss://stream-fxtrade.oanda.com"
	}
	if c.OandaAPIURL != "" {
		base = strings.TrimRight(c.OandaAPIURL, "/")
	}
	o := &Oanda{creds: c, restBase: base}
	account := url.PathEscape(c.OandaAccountID)
	streamURL := strings.TrimRight(c.OandaStreamURL, "/")
	if streamURL == "" {
		q := url.Values{}
		q.Set("instruments", oandaInstrument(c.Symbol))
		streamURL = fmt.Sprintf("%s/v3/accounts/%s/pricing/stream?%s", streamHost, account, q.Encode())
	}
	headers := http.Header{"Authorization": []string{"Bearer " + c.OandaAPIKey}}
	o.stream = newStreamer("oanda", streamURL, headers, nil, o.parse)
	return o
}

// oandaMessage is the subset of a pricing frame we consume.
type oandaMessage struct {
	Type       string `json:"type"`
	Time       string `json:"time"`
	Instrument string `json:"instrument"`
	Bids       []struct {
		Price string `json:"price"`
	} `json:"bids"`
	Asks []struct {
		Price string `json:"price"`
	} `json:"asks"`
	CloseoutBid string `json:"closeoutBid"`
	CloseoutAsk string `json:"closeoutAsk"`
}

func (o *Oanda) parse(raw []byte) ([]models.Tick, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, true
	}
	var msgs []oandaMessage
	if trimmed[0] == '[' {
		if err := json.Unmarshal(raw, &msgs); err != nil {
			return nil, true
		}
	} else {
		var one oandaMessage
		if err := json.Unmarshal(raw, &one); err != nil {
			return nil, true
		}
		msgs = []oandaMessage{one}
	}
	wanted := oandaInstrument(o.creds.Symbol)
	out := make([]models.Tick, 0, len(msgs))
	for _, m := range msgs {
		if m.Type == "HEARTBEAT" || m.Type == "" {
			continue
		}
		if m.Instrument != "" && !strings.EqualFold(m.Instrument, wanted) {
			continue
		}
		bid, ask := m.CloseoutBid, m.CloseoutAsk
		if len(m.Bids) > 0 {
			bid = m.Bids[0].Price
		}
		if len(m.Asks) > 0 {
			ask = m.Asks[0].Price
		}
		b, err1 := strconvFloat(bid)
		a, err2 := strconvFloat(ask)
		if err1 != nil || err2 != nil || b <= 0 || a <= 0 {
			continue
		}
		out = append(out, models.Tick{
			Symbol: o.creds.Symbol, Time: unixSecondsFromString(m.Time),
			Bid: b, Ask: a, Volume: 1,
		})
	}
	return out, false
}

func strconvFloat(s string) (float64, error) {
	if s == "" {
		return 0, fmt.Errorf("empty price")
	}
	return strconv.ParseFloat(strings.TrimSpace(s), 64)
}

func oandaInstrument(symbol string) string {
	s := strings.ToUpper(strings.TrimSpace(symbol))
	if strings.Contains(s, "_") {
		return s
	}
	if len(s) == 6 {
		return s[:3] + "_" + s[3:]
	}
	return s
}

func (o *Oanda) Name() string { return "oanda" }

func (o *Oanda) Connect(ctx context.Context) error { return o.stream.connect() }

func (o *Oanda) Subscribe(symbols []string) (<-chan models.Tick, error) {
	return o.stream.subscribeTicks()
}

func (o *Oanda) Close() error { return o.stream.close() }

// Backfill pages through the OANDA candles endpoint (max 5000 bars per page).
func (o *Oanda) Backfill(ctx context.Context, symbol, timeframe string, days int) ([]models.Candle, error) {
	if symbol == "" {
		symbol = o.creds.Symbol
	}
	granularity, ok := oandaGranularity(timeframe)
	if !ok {
		return nil, fmt.Errorf("oanda: unsupported timeframe %q", timeframe)
	}
	if days <= 0 {
		return []models.Candle{}, nil
	}
	from := time.Now().UTC().AddDate(0, 0, -days)
	to := time.Now().UTC()
	out := make([]models.Candle, 0)
	for page := 0; page < 40; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		q := url.Values{}
		q.Set("granularity", granularity)
		q.Set("count", "5000")
		q.Set("from", from.Format(time.RFC3339))
		q.Set("to", to.Format(time.RFC3339))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			fmt.Sprintf("%s/v3/instruments/%s/candles?%s", o.restBase, url.PathEscape(oandaInstrument(symbol)), q.Encode()), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+o.creds.OandaAPIKey)
		var body struct {
			Candles []struct {
				Time     string `json:"time"`
				Open     string `json:"open"`
				High     string `json:"high"`
				Low      string `json:"low"`
				Close    string `json:"close"`
				Volume   any    `json:"volume"`
				Complete bool   `json:"complete"`
			} `json:"candles"`
		}
		if err := doJSON(ctx, req, &body); err != nil {
			return nil, fmt.Errorf("oanda backfill: %w", err)
		}
		if len(body.Candles) == 0 {
			break
		}
		for _, c := range body.Candles {
			ts := unixSecondsFromString(c.Time)
			if ts == 0 {
				continue
			}
			o, e := strconvFloat(c.Open)
			h, e2 := strconvFloat(c.High)
			l, e3 := strconvFloat(c.Low)
			cl, e4 := strconvFloat(c.Close)
			if e != nil || e2 != nil || e3 != nil || e4 != nil {
				continue
			}
			vol, _ := asFloat64(c.Volume)
			out = append(out, models.Candle{
				Symbol: symbol, Timeframe: timeframe, Time: ts,
				Open: o, High: h, Low: l, Close: cl, Volume: vol, Closed: c.Complete,
			})
		}
		first := unixSecondsFromString(body.Candles[0].Time)
		if len(body.Candles) < 5000 || first <= from.Unix() || first >= to.Unix() {
			break
		}
		// Next page ends just before the oldest bar already fetched.
		to = time.Unix(first-1, 0).UTC()
	}
	dedupeCandles(out)
	return out, nil
}

func oandaGranularity(tf string) (string, bool) {
	switch strings.ToUpper(tf) {
	case models.TFM1:
		return "M1", true
	case models.TFM5:
		return "M5", true
	case models.TFM15:
		return "M15", true
	case models.TFM30:
		return "M30", true
	case models.TFH1:
		return "H1", true
	case models.TFH4:
		return "H4", true
	case models.TFD1:
		return "D", true
	default:
		return "", false
	}
}

// dedupeCandles keeps the last entry for each (time,symbol,timeframe) and
// returns bars in ascending order.
func dedupeCandles(in []models.Candle) []models.Candle {
	seen := make(map[string]int, len(in))
	out := make([]models.Candle, 0, len(in))
	for _, c := range in {
		key := fmt.Sprintf("%d|%s|%s", c.Time, c.Symbol, c.Timeframe)
		if i, ok := seen[key]; ok {
			out[i] = c
			continue
		}
		seen[key] = len(out)
		out = append(out, c)
	}
	sortCandles(out)
	return out
}
