// Package candle aggregates raw ticks into OHLCV candles for every configured
// timeframe using epoch-aligned UTC bucket boundaries.
package candle

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/xau-signals/go-backend/internal/metrics"
	"github.com/xau-signals/go-backend/internal/models"
)

// Store keeps a bounded, deduplicated ring of closed candles per timeframe.
// It is the fast source used by the engine when building /analyze requests.
type Store struct {
	mu       sync.RWMutex
	symbol   string
	maxPerTF int
	candles  map[string][]models.Candle
}

// NewStore creates an empty store keeping at most maxPerTF bars per timeframe.
func NewStore(symbol string, maxPerTF int) *Store {
	if maxPerTF <= 0 {
		maxPerTF = 2000
	}
	return &Store{
		symbol: symbol, maxPerTF: maxPerTF,
		candles: make(map[string][]models.Candle),
	}
}

// Add inserts one closed candle, replacing any bar with the same key.
func (s *Store) Add(c models.Candle) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.candles[c.Timeframe]
	i := sort.Search(len(list), func(i int) bool { return list[i].Time >= c.Time })
	if i < len(list) && list[i].Time == c.Time {
		list[i] = c
	} else {
		list = append(list, models.Candle{})
		copy(list[i+1:], list[i:])
		list[i] = c
	}
	if len(list) > s.maxPerTF {
		list = list[len(list)-s.maxPerTF:]
	}
	s.candles[c.Timeframe] = list
}

// MergeBackfill inserts historical candles and deduplicates by
// (time, symbol, timeframe), keeping the last value seen.
func (s *Store) MergeBackfill(candles []models.Candle) {
	if len(candles) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	type key struct {
		time   int64
		tf     string
		symbol string
	}
	merged := make(map[key]models.Candle)
	for _, list := range s.candles {
		for _, c := range list {
			merged[key{c.Time, c.Timeframe, c.Symbol}] = c
		}
	}
	for _, c := range candles {
		if s.symbol != "" && c.Symbol != "" && c.Symbol != s.symbol {
			continue
		}
		merged[key{c.Time, c.Timeframe, c.Symbol}] = c
	}
	for k := range merged {
		delete(s.candles, k.tf)
	}
	for k, c := range merged {
		s.candles[k.tf] = append(s.candles[k.tf], c)
	}
	for tf, list := range s.candles {
		sort.Slice(list, func(i, j int) bool { return list[i].Time < list[j].Time })
		if len(list) > s.maxPerTF {
			list = list[len(list)-s.maxPerTF:]
		}
		s.candles[tf] = list
	}
}

// Recent returns up to n most recent closed candles, oldest first.
func (s *Store) Recent(tf string, n int) []models.Candle {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := s.candles[tf]
	if n <= 0 || n > len(list) {
		n = len(list)
	}
	if n == 0 {
		return []models.Candle{}
	}
	out := make([]models.Candle, n)
	copy(out, list[len(list)-n:])
	return out
}

// Last returns the most recent closed candle for a timeframe.
func (s *Store) Last(tf string) (models.Candle, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := s.candles[tf]
	if len(list) == 0 {
		return models.Candle{}, false
	}
	return list[len(list)-1], true
}

// Builder turns ticks into closed candles for all configured timeframes.
type Builder struct {
	symbol          string
	timeframes      []string
	store           *Store
	out             chan models.Candle
	mu              sync.Mutex
	partial         map[string]models.Candle
	lastPrice       map[string]float64 // per timeframe last accepted price
	maxPriceChange  float64            // max price change ratio (ATR multiples)
}

// New creates a builder. Emitted candles are delivered on Candles().
func New(symbol string, timeframes []string, store *Store, outBuffer int) *Builder {
	if symbol == "" {
		symbol = "XAUUSD"
	}
	if store == nil {
		store = NewStore(symbol, 2000)
	}
	if outBuffer <= 0 {
		outBuffer = 64
	}
	tfCopy := append([]string(nil), timeframes...)
	// Default max price change: 5x the M15 ATR as a rough guardrail.
	mpc := 5.0
	return &Builder{
		symbol:         symbol, timeframes: tfCopy, store: store,
		out:            make(chan models.Candle, outBuffer), partial: make(map[string]models.Candle),
		lastPrice:      make(map[string]float64),
		maxPriceChange: mpc,
	}
}

// Candles is the stream of closed candles.
func (b *Builder) Candles() <-chan models.Candle { return b.out }

// Store exposes the in-memory candle history.
func (b *Builder) Store() *Store { return b.store }

// OnTick updates the partial candle of every timeframe and emits any bucket
// that has just closed. Late ticks belonging to already-closed buckets are
// ignored rather than corrupting history. Obvious bad ticks (e.g. API spikes)
// are filtered by comparing the price change to the max allowed ratio.
func (b *Builder) OnTick(t models.Tick) {
	if b.symbol != "" && t.Symbol != "" && t.Symbol != b.symbol {
		return
	}
	price := t.Mid()
	if price <= 0 {
		price = t.Ask
	}
	if price <= 0 {
		return
	}
	volume := t.Volume
	if volume <= 0 {
		volume = 1
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, tf := range b.timeframes {
		// Filter obvious bad ticks: price change beyond maxPriceChange ratio
		if last, ok := b.lastPrice[tf]; ok {
			changePct := math.Abs(price - last) / last
			if changePct > b.maxPriceChange {
				slog.Warn("candle builder filtering bad tick", "timeframe", tf,
					"price", price, "last", last, "changePct", changePct)
				continue
			}
		}
		b.lastPrice[tf] = price
		bucket, err := models.BucketStart(t.Time, tf)
		if err != nil {
			slog.Warn("candle builder skipping invalid timeframe", "timeframe", tf, "error", err)
			continue
		}
		p, ok := b.partial[tf]
		if !ok {
			b.partial[tf] = newPartial(b.symbol, tf, bucket, price, volume)
			continue
		}
		if bucket > p.Time {
			p.Closed = true
			b.store.Add(p)
			metrics.CandlesTotal.Inc()
			// The consumer is expected to keep up; blocking here provides
			// backpressure instead of silently losing closed candles.
			b.out <- p
			b.partial[tf] = newPartial(b.symbol, tf, bucket, price, volume)
			continue
		}
		if bucket < p.Time {
			continue // late tick
		}
		if price > p.High {
			p.High = price
		}
		if price < p.Low {
			p.Low = price
		}
		p.Close = price
		p.Volume += volume
		b.partial[tf] = p
	}
}

// Partial returns a copy of the current in-progress candle (for dashboards).
func (b *Builder) Partial(tf string) (models.Candle, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.partial[tf]
	return c, ok
}

// Run consumes ticks until ctx is cancelled.
func (b *Builder) Run(ctx context.Context, ticks <-chan models.Tick) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case t, ok := <-ticks:
			if !ok {
				return fmt.Errorf("candle builder: tick channel closed")
			}
			b.OnTick(t)
		}
	}
}

// MergeBackfill forwards historical candles into the in-memory store.
func (b *Builder) MergeBackfill(candles []models.Candle) { b.store.MergeBackfill(candles) }

func newPartial(symbol, tf string, bucket int64, price, volume float64) models.Candle {
	return models.Candle{
		Symbol: symbol, Timeframe: tf, Time: bucket,
		Open: price, High: price, Low: price, Close: price,
		Volume: volume, Closed: false,
	}
}

// TimeframeDuration is re-exported for callers that only import candle.
func TimeframeDuration(tf string) (time.Duration, error) { return models.TimeframeDuration(tf) }
