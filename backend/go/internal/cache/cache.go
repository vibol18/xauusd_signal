// Package cache wraps Redis PubSub, JSON caching and the durable signal stream.
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/xau-signals/go-backend/internal/models"
)

// Canonical Redis channels from docs/ARCHITECTURE.md.
const (
	ChannelTicks      = "xau:ticks"
	ChannelCandles    = "xau:candles"
	ChannelSignals    = "xau:signals"
	ChannelNoTrade    = "xau:no-trade"
	ChannelWS         = "xau:ws" // internal fan-out channel for WS replicas
	SignalStream      = "xau:signal-stream"
	SignalStreamGroup = "go-backend"
	ContextKey        = "xau:context"
)

// ErrNotFound is returned by GetJSON for missing or expired keys.
var ErrNotFound = errors.New("cache: key not found")

// Cache is a small typed façade over go-redis.
type Cache struct {
	RDB *redis.Client
}

// New connects to Redis using redis:// URL and verifies connectivity.
func New(ctx context.Context, url string) (*Cache, error) {
	opts, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("cache: parse URL: %w", err)
	}
	rdb := redis.NewClient(opts)
	if err := rdb.Ping(ctx).Err(); err != nil {
		rdb.Close()
		return nil, fmt.Errorf("cache: ping: %w", err)
	}
	return &Cache{RDB: rdb}, nil
}

// Close releases the client.
func (c *Cache) Close() error {
	if c == nil || c.RDB == nil {
		return nil
	}
	return c.RDB.Close()
}

// Ping checks Redis liveness.
func (c *Cache) Ping(ctx context.Context) error {
	if c == nil || c.RDB == nil {
		return errors.New("cache: nil client")
	}
	return c.RDB.Ping(ctx).Err()
}

// SetJSON stores any JSON-serialisable value with a TTL (zero = no expiry).
func (c *Cache) SetJSON(ctx context.Context, key string, value any, ttl time.Duration) error {
	b, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("cache: marshal %s: %w", key, err)
	}
	return c.RDB.Set(ctx, key, b, ttl).Err()
}

// GetJSON decodes a cached value into dst. Missing keys return ErrNotFound.
func (c *Cache) GetJSON(ctx context.Context, key string, dst any) error {
	b, err := c.RDB.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("cache: decode %s: %w", key, err)
	}
	return nil
}

// Publish sends a JSON payload to a PubSub channel.
func (c *Cache) Publish(ctx context.Context, channel string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("cache: marshal publish: %w", err)
	}
	return c.RDB.Publish(ctx, channel, b).Err()
}

// XAddSignal appends a signal to the durable stream, trimming it to ~100k
// entries so long-running deployments stay bounded.
func (c *Cache) XAddSignal(ctx context.Context, s models.Signal) error {
	b, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("cache: marshal signal: %w", err)
	}
	return c.RDB.XAdd(ctx, &redis.XAddArgs{
		Stream: SignalStream,
		MaxLen: 100000,
		Approx: true,
		Values: map[string]any{"id": s.ID, "signal": string(b)},
	}).Err()
}

// EnsureStreamGroup creates the consumer group if needed (idempotent).
func (c *Cache) EnsureStreamGroup(ctx context.Context) error {
	err := c.RDB.XGroupCreateMkStream(ctx, SignalStream, SignalStreamGroup, "0").Err()
	if err != nil && !redisHas(err, "BUSYGROUP") {
		return err
	}
	return nil
}

func redisHas(err error, needle string) bool {
	return err != nil && strings.Contains(err.Error(), needle)
}

// Subscribe opens PubSub subscriptions to the given channels.
func (c *Cache) Subscribe(ctx context.Context, channels ...string) (*redis.PubSub, error) {
	if len(channels) == 0 {
		return nil, errors.New("cache: no channels to subscribe")
	}
	ps := c.RDB.Subscribe(ctx, channels...)
	if _, err := ps.Receive(ctx); err != nil {
		ps.Close()
		return nil, fmt.Errorf("cache: subscribe: %w", err)
	}
	return ps, nil
}
