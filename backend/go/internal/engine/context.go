package engine

import (
	"sync"
	"time"

	"github.com/xau-signals/go-backend/internal/models"
)

// contextCache is a tiny in-memory store for macro context and the economic
// calendar. It avoids hammering Redis/Postgres on every candle close.
//
// TODO(context): DXY/US10Y/sentiment are consumed from Redis key xau:context
// (populated by UpdateContext or an external macro publisher). No macro data
// vendor is configured in .env.example, so the engine never invents values.
type contextCache struct {
	mu        sync.RWMutex
	market    MarketContext
	news      []models.EconomicEvent
	newsUntil time.Time
}

func newContextCache() *contextCache { return &contextCache{} }

func (c *contextCache) SetMarket(m MarketContext) {
	c.mu.Lock()
	c.market = m
	c.mu.Unlock()
}

func (c *contextCache) Market() MarketContext {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.market
}

func (c *contextCache) SetNews(events []models.EconomicEvent, ttl time.Duration) {
	c.mu.Lock()
	c.news = append([]models.EconomicEvent(nil), events...)
	c.newsUntil = time.Now().Add(ttl)
	c.mu.Unlock()
}

// News returns the cached calendar only while its TTL is valid.
func (c *contextCache) News() []models.EconomicEvent {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if time.Now().After(c.newsUntil) {
		return nil
	}
	return append([]models.EconomicEvent(nil), c.news...)
}
