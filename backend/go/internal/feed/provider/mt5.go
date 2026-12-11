package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/xau-signals/go-backend/internal/metrics"
	"github.com/xau-signals/go-backend/internal/models"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// MT5 polls an external MetaTrader 5 HTTP bridge for quotes. The bridge is
// expected to return either a tick object, an array of tick objects, or
// {"ticks":[...]} at MT5_BRIDGE_URL. Candles are read from the sibling
// /candles endpoint with ?symbol=&timeframe=&days= query parameters.
//
// TODO(mt5-bridge): the bridge protocol is deployment-specific. This client
// implements the common JSON shapes above; if a deployment uses a different
// envelope, adapt fetchTicks/Backfill to that contract rather than changing
// the feed manager.
type MT5 struct {
	creds    Credentials
	url      string
	candles  string
	client   *http.Client
	ctx      context.Context
	cancel   context.CancelFunc
	ticks    chan models.Tick
	wg       sync.WaitGroup
	once     sync.Once
	mu       sync.Mutex
	lastSeen string
	interval time.Duration
}

func newMT5(c Credentials) *MT5 {
	base := strings.TrimRight(c.MT5BridgeURL, "/")
	ticksURL := base + "/ticks"
	if strings.HasSuffix(base, "/ticks") {
		ticksURL = base
		base = strings.TrimSuffix(base, "/ticks")
	}
	candles := base + "/candles"
	ctx, cancel := context.WithCancel(context.Background())
	return &MT5{
		creds: c, url: ticksURL, candles: candles,
		client: &http.Client{Timeout: 5 * time.Second},
		ctx:    ctx, cancel: cancel, ticks: make(chan models.Tick, 256),
		interval: pollInterval(c.FeedPollIntervalMS, 500),
	}
}

func (m *MT5) Name() string { return "mt5" }

func (m *MT5) Connect(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m.once.Do(func() {
		m.wg.Add(1)
		go m.poll()
	})
	return nil
}

func (m *MT5) poll() {
	defer m.wg.Done()
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	failures := 0
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			ticks, err := m.fetchTicks(m.ctx)
			if err != nil {
				failures++
				if failures == 1 || failures%10 == 0 {
					metrics.FeedReconnectsTotal.WithLabelValues(m.Name()).Inc()
				}
				continue
			}
			failures = 0
			for _, t := range ticks {
				select {
				case m.ticks <- t:
				case <-m.ctx.Done():
					return
				}
			}
		}
	}
}

func (m *MT5) fetchTicks(ctx context.Context) ([]models.Tick, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mt5 bridge HTTP %s", resp.Status)
	}
	var envelope struct {
		Ticks []json.RawMessage `json:"ticks"`
	}
	dec := json.NewDecoder(resp.Body)
	dec.UseNumber()
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, nil
	}
	var ticks []json.RawMessage
	if trimmed[0] == '[' {
		if err := json.Unmarshal(raw, &ticks); err != nil {
			return nil, err
		}
	} else if err := json.Unmarshal(raw, &envelope); err == nil && len(envelope.Ticks) > 0 {
		ticks = envelope.Ticks
	} else {
		ticks = []json.RawMessage{raw}
	}
	out := make([]models.Tick, 0, len(ticks))
	for _, item := range ticks {
		var v struct {
			Symbol string `json:"symbol"`
			Time   any    `json:"time"`
			Bid    any    `json:"bid"`
			Ask    any    `json:"ask"`
			Volume any    `json:"volume"`
		}
		if err := json.Unmarshal(item, &v); err != nil {
			continue
		}
		bid, ok1 := asFloat64(v.Bid)
		ask, ok2 := asFloat64(v.Ask)
		if !ok1 || !ok2 || bid <= 0 || ask <= 0 {
			continue
		}
		symbol := v.Symbol
		if symbol == "" {
			symbol = m.creds.Symbol
		}
		ts := int64(0)
		if n, ok := asFloat64(v.Time); ok {
			ts = int64(millisecondsFromAny(n) / 1000)
		}
		if ts == 0 {
			if s, ok := v.Time.(string); ok {
				ts = unixSecondsFromString(s)
			}
		}
		if ts == 0 {
			ts = time.Now().Unix()
		}
		vol, _ := asFloat64(v.Volume)
		out = append(out, models.Tick{Symbol: symbol, Time: ts, Bid: bid, Ask: ask, Volume: vol})
	}
	// The bridge may repeat the same snapshot on every poll; suppress it.
	m.mu.Lock()
	defer m.mu.Unlock()
	deduped := make([]models.Tick, 0, len(out))
	for _, t := range out {
		key := fmt.Sprintf("%s|%d|%.5f|%.5f", t.Symbol, t.Time, t.Bid, t.Ask)
		if key == m.lastSeen {
			continue
		}
		m.lastSeen = key
		deduped = append(deduped, t)
	}
	return deduped, nil
}

func (m *MT5) Subscribe(symbols []string) (<-chan models.Tick, error) {
	if m.ctx.Err() != nil {
		return nil, m.ctx.Err()
	}
	return m.ticks, nil
}

func (m *MT5) Close() error {
	m.once.Do(func() {})
	m.cancel()
	m.wg.Wait()
	close(m.ticks)
	return nil
}

// Backfill asks the bridge for historical candles. It accepts the canonical
// Candle array or {"candles":[...]} envelope.
func (m *MT5) Backfill(ctx context.Context, symbol, timeframe string, days int) ([]models.Candle, error) {
	if symbol == "" {
		symbol = m.creds.Symbol
	}
	if days <= 0 {
		return []models.Candle{}, nil
	}
	q := url.Values{}
	q.Set("symbol", symbol)
	q.Set("timeframe", timeframe)
	q.Set("days", fmt.Sprint(days))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.candles+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mt5 backfill: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mt5 backfill HTTP %s", resp.Status)
	}
	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	var list []json.RawMessage
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, err
		}
	} else {
		var env struct {
			Candles []json.RawMessage `json:"candles"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return nil, err
		}
		list = env.Candles
	}
	out := make([]models.Candle, 0, len(list))
	for _, item := range list {
		var v struct {
			Symbol    string `json:"symbol"`
			Timeframe string `json:"timeframe"`
			Time      any    `json:"time"`
			Open      any    `json:"open"`
			High      any    `json:"high"`
			Low       any    `json:"low"`
			Close     any    `json:"close"`
			Volume    any    `json:"volume"`
		}
		if err := json.Unmarshal(item, &v); err != nil {
			continue
		}
		ts := int64(0)
		if n, ok := asFloat64(v.Time); ok {
			ts = millisecondsFromAny(n) / 1000
		}
		o, e1 := asFloat64(v.Open)
		h, e2 := asFloat64(v.High)
		l, e3 := asFloat64(v.Low)
		c, e4 := asFloat64(v.Close)
		vol, _ := asFloat64(v.Volume)
		if ts <= 0 || !e1 || !e2 || !e3 || !e4 {
			continue
		}
		out = append(out, models.Candle{
			Symbol: firstNonEmpty(v.Symbol, symbol), Timeframe: firstNonEmpty(v.Timeframe, timeframe),
			Time: ts, Open: o, High: h, Low: l, Close: c, Volume: vol, Closed: true,
		})
	}
	dedupeCandles(out)
	return out, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
