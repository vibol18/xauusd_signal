package provider

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xau-signals/go-backend/internal/models"
)

func decodeJSON(resp *http.Response, dst any) error {
	dec := json.NewDecoder(io.LimitReader(resp.Body, 16<<20))
	dec.UseNumber()
	return dec.Decode(dst)
}

func readBodySnippet(resp *http.Response) string {
	b, err := io.ReadAll(io.LimitReader(resp.Body, 512))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// asFloat64 tolerates values encoded as JSON strings (common in broker APIs)
// and json.Number values produced by dec.UseNumber.
func asFloat64(v any) (float64, bool) {
	var f float64
	var ok bool
	switch x := v.(type) {
	case float64:
		f, ok = x, true
	case json.Number:
		n, err := x.Float64()
		f, ok = n, err == nil
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		f, ok = n, err == nil
	case int:
		f, ok = float64(x), true
	case int64:
		f, ok = float64(x), true
	default:
		return 0, false
	}
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// spreadQuote derives a two-sided quote from a single price. All single-price
// feeds (Twelve Data, Finnhub, Polygon trades) use this helper.
func spreadQuote(symbol string, tsMillis, price float64) (models.Tick, bool) {
	if price <= 0 {
		return models.Tick{}, false
	}
	half := price * 0.000015 // ~1.5 pips total spread at gold prices
	if half < 0.05 {
		half = 0.05
	}
	return models.Tick{
		Symbol: symbol,
		Time:   int64(tsMillis / 1000),
		Bid:    price - half,
		Ask:    price + half,
		Volume: 1,
	}, true
}

func sortCandles(c []models.Candle) {
	sort.SliceStable(c, func(i, j int) bool { return c[i].Time < c[j].Time })
}

// aggregateCandles rolls finer bars into coarser aligned buckets (used when an
// upstream REST API lacks native support for a requested timeframe).
func aggregateCandles(in []models.Candle, tf string, closed bool) ([]models.Candle, error) {
	buckets := map[int64]*models.Candle{}
	for _, c := range in {
		start, err := models.BucketStart(c.Time, tf)
		if err != nil {
			return nil, err
		}
		b, ok := buckets[start]
		if !ok {
			buckets[start] = &models.Candle{
				Symbol: c.Symbol, Timeframe: tf, Time: start,
				Open: c.Open, High: c.High, Low: c.Low, Close: c.Close,
				Volume: c.Volume, Closed: closed,
			}
			continue
		}
		if c.High > b.High {
			b.High = c.High
		}
		if c.Low < b.Low {
			b.Low = c.Low
		}
		b.Close = c.Close
		b.Volume += c.Volume
	}
	out := make([]models.Candle, 0, len(buckets))
	for _, b := range buckets {
		out = append(out, *b)
	}
	sortCandles(out)
	return out, nil
}

// millisecondsFromAny accepts seconds or milliseconds and returns milliseconds.
func millisecondsFromAny(v any) int64 {
	f, ok := asFloat64(v)
	if !ok {
		return 0
	}
	if f < 1e11 {
		return int64(f * 1000)
	}
	return int64(f)
}

func unixSecondsFromString(s string) int64 {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		// Some feeds use space-separated UTC timestamps.
		t, err = time.Parse("2006-01-02 15:04:05", s)
	}
	if err != nil {
		return 0
	}
	return t.Unix()
}

// parseDatetime handles the timestamp formats used by REST candle APIs.
func parseDatetime(s string) int64 {
	for _, layout := range []string{
		time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02", "2006-01-02T15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix()
		}
	}
	if f, ok := asFloat64(s); ok {
		return millisecondsFromAny(f) / 1000
	}
	return 0
}
