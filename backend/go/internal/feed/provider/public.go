package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/xau-signals/go-backend/internal/models"
)

// Public is a keyless, real-market feed. Live two-sided quotes come from
// Swissquote's public XAU/USD BBO feed (spot gold). Historical OHLC comes from
// Kraken's public PAXG/USD series (a gold-backed token that tracks spot gold).
// No credentials and no synthetic data are involved.
const (
	swissquoteURL = "https://forex-data-feed.swissquote.com/public-quotes/bboquotes/instrument/XAU/USD"
	krakenOHLCURL = "https://api.kraken.com/0/public/OHLC"
	krakenPair    = "PAXGUSD"
)

type Public struct {
	creds    Credentials
	symbol   string
	client   *http.Client
	interval time.Duration
	ticks    chan models.Tick
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	startOnce sync.Once
	closeOnce sync.Once
}

func newPublic(c Credentials) *Public {
	ctx, cancel := context.WithCancel(context.Background())
	return &Public{
		creds:    c,
		symbol:   c.Symbol,
		client:   &http.Client{Timeout: 10 * time.Second},
		interval: pollInterval(c.FeedPollIntervalMS, 1000),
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
		slog.Info("public feed connected", "live", "swissquote", "history", "kraken:"+krakenPair)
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

type swissquoteRow struct {
	SpreadProfilePrices []struct {
		SpreadProfile string  `json:"spreadProfile"`
		Bid           float64 `json:"bid"`
		Ask           float64 `json:"ask"`
	} `json:"spreadProfilePrices"`
	TS int64 `json:"ts"`
}

func (p *Public) fetchTick(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, swissquoteURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	var rows []swissquoteRow
	if err := doJSON(ctx, req, &rows); err != nil {
		return err
	}
	for _, row := range rows {
		var bid, ask float64
		for _, quote := range row.SpreadProfilePrices {
			if strings.EqualFold(quote.SpreadProfile, "prime") {
				bid, ask = quote.Bid, quote.Ask
				break
			}
			if bid == 0 && quote.Bid > 0 {
				bid, ask = quote.Bid, quote.Ask
			}
		}
		if bid <= 0 || ask <= bid {
			continue
		}
		ts := row.TS
		if ts <= 0 {
			ts = time.Now().UnixMilli()
		}
		tick := models.Tick{
			Symbol: strings.ToUpper(strings.TrimSpace(p.symbol)),
			Time:   ts / 1000,
			Bid:    bid,
			Ask:    ask,
			Volume: 1,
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
	return fmt.Errorf("public: no usable XAU/USD quote returned")
}

func krakenInterval(tf string) (int64, error) {
	switch strings.ToUpper(strings.TrimSpace(tf)) {
	case models.TFM1:
		return 1, nil
	case models.TFM5:
		return 5, nil
	case models.TFM15:
		return 15, nil
	case models.TFM30:
		return 30, nil
	case models.TFH1:
		return 60, nil
	case models.TFH4:
		return 240, nil
	case models.TFD1:
		return 1440, nil
	default:
		return 0, fmt.Errorf("public: unsupported timeframe %q", tf)
	}
}

// Backfill fetches real OHLC bars from Kraken. Kraken returns at most 720 bars
// per call, so the request is paged forward until `days` of history (capped at
// 2000 bars) has been collected or the current time is reached.
func (p *Public) Backfill(ctx context.Context, symbol, timeframe string, days int) ([]models.Candle, error) {
	minutes, err := krakenInterval(timeframe)
	if err != nil {
		return nil, err
	}
	if days <= 0 {
		days = 30
	}
	step := minutes * 60
	want := days * 86400 / int(step)
	if want > 2000 {
		want = 2000
	}
	if want < 1 {
		want = 1
	}
	now := time.Now().Unix()
	since := now - int64(want)*step
	if since < 0 {
		since = 0
	}

	byTime := make(map[int64]models.Candle)
	for len(byTime) < want {
		url := fmt.Sprintf("%s?pair=%s&interval=%d&since=%d", krakenOHLCURL, krakenPair, minutes, since)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		var response struct {
			Error  []any                     `json:"error"`
			Result map[string]json.RawMessage `json:"result"`
		}
		if err := doJSON(ctx, req, &response); err != nil {
			return nil, err
		}
		if len(response.Error) > 0 {
			return nil, fmt.Errorf("public: kraken: %v", response.Error)
		}
		raw, ok := response.Result[krakenPair]
		if !ok {
			return nil, fmt.Errorf("public: kraken: missing %s OHLC data", krakenPair)
		}
		var bars [][]any
		if err := json.Unmarshal(raw, &bars); err != nil {
			return nil, fmt.Errorf("public: kraken: invalid %s OHLC data: %w", krakenPair, err)
		}
		if len(bars) == 0 {
			break
		}
		next := since
		for _, bar := range bars {
			if len(bar) < 6 {
				continue
			}
			ts, ok := asFloat64(bar[0])
			if !ok {
				continue
			}
			open, okO := asFloat64(bar[1])
			high, okH := asFloat64(bar[2])
			low, okL := asFloat64(bar[3])
			closeP, okC := asFloat64(bar[4])
			if !okO || !okH || !okL || !okC || closeP <= 0 {
				continue
			}
			volume := 0.0
			if len(bar) > 7 {
				volume, _ = asFloat64(bar[7])
			}
			t := int64(ts)
			byTime[t] = models.Candle{
				Symbol: strings.ToUpper(strings.TrimSpace(symbol)), Timeframe: strings.ToUpper(timeframe),
				Time: t, Open: open, High: high, Low: low, Close: closeP,
				Volume: volume, Closed: true,
			}
			if t >= next {
				next = t + step
			}
		}
		if next <= since || next > now {
			break
		}
		since = next
	}
	out := make([]models.Candle, 0, len(byTime))
	for _, c := range byTime {
		out = append(out, c)
	}
	sortCandles(out)
	if len(out) > want {
		out = out[len(out)-want:]
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("public: no historical candles returned for %s", timeframe)
	}
	return out, nil
}
