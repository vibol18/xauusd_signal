package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xau-signals/go-backend/internal/models"
)

// Public is a keyless, real-market feed using a SINGLE source (Bitfinex tXAUT:USD)
// for live quotes, historical OHLC candles, scanner inputs, and the 6-month backtest.
// Using one source eliminates cross-venue basis jumps between backfill and live ticks.
// No credentials and no synthetic data are involved.
const (
	bitfinexTickerURL  = "https://api-pub.bitfinex.com/v2/ticker/tXAUT:USD"
	bitfinexCandlesURL = "https://api-pub.bitfinex.com/v2/candles/trade:%s:tXAUT:USD/hist"
)

type Public struct {
	creds     Credentials
	symbol    string
	client    *http.Client
	interval  time.Duration
	ticks     chan models.Tick
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	startOnce sync.Once
	closeOnce sync.Once
}

func newPublic(c Credentials) *Public {
	ctx, cancel := context.WithCancel(context.Background())
	interval := pollInterval(c.FeedPollIntervalMS, 2000)
	if interval < 2000*time.Millisecond {
		// Respect Bitfinex public API rate limits (~90 req/min).
		interval = 2000 * time.Millisecond
	}
	return &Public{
		creds:    c,
		symbol:   c.Symbol,
		client:   &http.Client{Timeout: 10 * time.Second},
		interval: interval,
		ticks:    make(chan models.Tick, 256),
		ctx:      ctx,
		cancel:   cancel,
	}
}

func (p *Public) Name() string { return "public" }

func (p *Public) Connect(ctx context.Context) error {
	if p.ctx.Err() != nil {
		return p.ctx.Err()
	}
	p.startOnce.Do(func() {
		p.wg.Add(1)
		go p.loop()
		slog.Info("public feed connected", "live", "bitfinex:tXAUT:USD", "history", "bitfinex:tXAUT:USD")
	})
	return nil
}

func (p *Public) Subscribe(_ []string) (<-chan models.Tick, error) { return p.ticks, nil }

func (p *Public) Close() error {
	var err error
	p.closeOnce.Do(func() {
		p.cancel()
		p.wg.Wait()
		close(p.ticks)
	})
	return err
}

func (p *Public) loop() {
	defer p.wg.Done()
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	if err := p.fetchTick(p.ctx); err != nil {
		slog.Warn("public feed first quote failed", "error", err)
		p.creds.reportIssue("No data: real-market feed unavailable")
	}
	backoff := p.interval
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			if err := p.fetchTick(p.ctx); err != nil {
				slog.Warn("public feed quote failed", "error", err)
				p.creds.reportIssue("No data: real-market feed unavailable")
				select {
				case <-time.After(backoff):
				case <-p.ctx.Done():
					return
				}
				if backoff < 30*time.Second {
					backoff *= 2
				}
			} else {
				backoff = p.interval
				p.creds.reportIssue("")
			}
		}
	}
}

// fetchTick reads Bitfinex tXAUT:USD ticker:
// [BID, BID_SIZE, ASK, ASK_SIZE, DAILY_CHANGE, DAILY_CHANGE_REL, LAST_PRICE, VOLUME, HIGH, LOW]
// Tick timestamp uses the HTTP Date response header so timestamps stay true UTC
// even if the host PC clock is skewed.
func (p *Public) fetchTick(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, bitfinexTickerURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "GoldSignal/1.0")
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return fmt.Errorf("public: bitfinex rate limited (HTTP 429)")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("public: bitfinex HTTP %s", resp.Status)
	}
	var row []float64
	if err := json.NewDecoder(resp.Body).Decode(&row); err != nil {
		return err
	}
	if len(row) < 8 {
		return fmt.Errorf("public: unexpected bitfinex ticker payload len=%d", len(row))
	}
	bid, ask, last := row[0], row[2], row[6]
	if bid <= 0 || ask <= 0 || ask < bid {
		if last > 0 {
			bid, ask = last, last
		} else {
			return fmt.Errorf("public: no usable tXAUT:USD quote returned")
		}
	}
	ts := time.Now().UTC().Unix()
	if dateHdr := strings.TrimSpace(resp.Header.Get("Date")); dateHdr != "" {
		if parsed, parseErr := http.ParseTime(dateHdr); parseErr == nil && !parsed.IsZero() {
			ts = parsed.UTC().Unix()
		}
	}
	tick := models.Tick{
		Symbol: strings.ToUpper(strings.TrimSpace(p.symbol)),
		Time:   ts,
		Bid:    bid,
		Ask:    ask,
		Volume: row[7],
	}
	if tick.Symbol == "" {
		tick.Symbol = defaultSymbol
	}
	select {
	case p.ticks <- tick:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func bitfinexInterval(tf string) (bfxTF string, stepSec int64, aggregateH4 bool, err error) {
	switch strings.ToUpper(strings.TrimSpace(tf)) {
	case models.TFM1:
		return "1m", 60, false, nil
	case models.TFM5:
		return "5m", 300, false, nil
	case models.TFM15:
		return "15m", 900, false, nil
	case models.TFM30:
		return "30m", 1800, false, nil
	case models.TFH1:
		return "1h", 3600, false, nil
	case models.TFH4:
		return "1h", 3600, true, nil
	case models.TFD1:
		return "1D", 86400, false, nil
	default:
		return "", 0, false, fmt.Errorf("public: unsupported timeframe %q", tf)
	}
}

// Backfill fetches real OHLCV candles from Bitfinex tXAUT:USD (the exact same
// market used for live quotes and the 6-month trend backtest).
func (p *Public) Backfill(ctx context.Context, symbol, timeframe string, days int) ([]models.Candle, error) {
	tf := strings.ToUpper(strings.TrimSpace(timeframe))
	bfxTF, stepSec, aggregateH4, err := bitfinexInterval(tf)
	if err != nil {
		return nil, err
	}
	if days <= 0 {
		days = 30
	}
	want := days * 86400 / int(stepSec)
	if aggregateH4 {
		want = days * 24
	}
	if want > 2000 {
		want = 2000
	}
	if want < 60 {
		want = 60
	}
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	if sym == "" {
		sym = defaultSymbol
	}

	// Fetch most recent bars descending (no 'end' bound so host clock skew never hides recent bars).
	limit := want
	if limit > 10000 {
		limit = 10000
	}
	url := fmt.Sprintf(bitfinexCandlesURL, bfxTF) + fmt.Sprintf("?limit=%d&sort=-1", limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "GoldSignal/1.0")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("public: bitfinex rate limited (HTTP 429) for %s", tf)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("public: bitfinex HTTP %s for %s", resp.Status, tf)
	}
	serverNow := time.Now().UTC().Unix()
	if dateHdr := strings.TrimSpace(resp.Header.Get("Date")); dateHdr != "" {
		if parsed, parseErr := http.ParseTime(dateHdr); parseErr == nil && !parsed.IsZero() {
			serverNow = parsed.UTC().Unix()
		}
	}
	var bars [][]float64
	if err := json.NewDecoder(resp.Body).Decode(&bars); err != nil {
		return nil, fmt.Errorf("public: bitfinex decode %s: %w", tf, err)
	}
	if len(bars) == 0 {
		return nil, fmt.Errorf("public: no historical candles returned for %s", tf)
	}

	byTime := make(map[int64]models.Candle, len(bars))
	for _, entry := range bars {
		if len(entry) < 6 {
			continue
		}
		// Bitfinex candle tuple: [MTS, OPEN, CLOSE, HIGH, LOW, VOLUME]
		t := int64(entry[0]) / 1000
		open, closeP, high, low, volume := entry[1], entry[2], entry[3], entry[4], entry[5]
		if closeP <= 0 || high <= 0 || low <= 0 {
			continue
		}
		// Drop the still-forming bar so backfill only persists closed candles.
		if t+stepSec > serverNow {
			continue
		}
		byTime[t] = models.Candle{
			Symbol: sym, Timeframe: tf,
			Time: t, Open: open, High: high, Low: low, Close: closeP,
			Volume: volume, Closed: true,
		}
	}
	out := make([]models.Candle, 0, len(byTime))
	for _, c := range byTime {
		out = append(out, c)
	}
	sortCandles(out)
	if aggregateH4 {
		out = aggregateToH4(out, sym, serverNow)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("public: no closed historical candles returned for %s", tf)
	}
	return out, nil
}

func aggregateToH4(h1 []models.Candle, symbol string, serverNow int64) []models.Candle {
	buckets := make(map[int64]models.Candle)
	for _, c := range h1 {
		b := (c.Time / 14400) * 14400
		existing, ok := buckets[b]
		if !ok {
			buckets[b] = models.Candle{
				Symbol: symbol, Timeframe: models.TFH4,
				Time: b, Open: c.Open, High: c.High, Low: c.Low, Close: c.Close,
				Volume: c.Volume, Closed: true,
			}
		} else {
			if c.High > existing.High {
				existing.High = c.High
			}
			if c.Low < existing.Low {
				existing.Low = c.Low
			}
			existing.Close = c.Close
			existing.Volume += c.Volume
			buckets[b] = existing
		}
	}
	keys := make([]int64, 0, len(buckets))
	for k := range buckets {
		if k+14400 <= serverNow {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	out := make([]models.Candle, 0, len(keys))
	for _, k := range keys {
		out = append(out, buckets[k])
	}
	return out
}
