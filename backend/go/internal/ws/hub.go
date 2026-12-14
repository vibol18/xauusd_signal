// Package ws implements the browser-facing WebSocket stream. A Redis PubSub
// subscriber feeds the local hub so multiple backend replicas fan out uniformly.
package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/xau-signals/go-backend/internal/cache"
	"github.com/xau-signals/go-backend/internal/metrics"
	"github.com/xau-signals/go-backend/internal/models"
)

// Client is one connected browser.
type Client struct {
	conn    *websocket.Conn
	send    chan []byte
	mu      sync.RWMutex
	subs    map[string]bool
	hasSubs bool
}

func (c *Client) setSubscriptions(timeframes []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.subs = make(map[string]bool, len(timeframes))
	for _, tf := range timeframes {
		tf = strings.ToUpper(strings.TrimSpace(tf))
		if tf != "" {
			c.subs[tf] = true
		}
	}
	c.hasSubs = len(timeframes) > 0
}

func (c *Client) accepts(payload []byte) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.hasSubs {
		return true
	}
	var envelope struct {
		Type string `json:"type"`
		Data struct {
			Timeframe string `json:"timeframe"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return true
	}
	if envelope.Type != "candle" {
		return true
	}
	return c.subs[strings.ToUpper(envelope.Data.Timeframe)]
}

// Hub manages clients and broadcasts envelopes.
type Hub struct {
	mu         sync.RWMutex
	clients    map[*Client]struct{}
	register   chan *Client
	unregister chan *Client
	broadcast  chan []byte
	once       sync.Once
	upgrader   websocket.Upgrader
}

// NewHub creates an unstarted hub. Call Run to start its event loop.
func NewHub() *Hub {
	return &Hub{
		clients:  make(map[*Client]struct{}),
		register: make(chan *Client, 64), unregister: make(chan *Client, 64),
		broadcast: make(chan []byte, 1024),
		upgrader: websocket.Upgrader{
			ReadBufferSize: 4096, WriteBufferSize: 4096,
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}
}

// Run processes registrations and broadcasts until ctx is cancelled.
func (h *Hub) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			h.mu.Lock()
			for c := range h.clients {
				_ = c.conn.Close()
				delete(h.clients, c)
			}
			h.mu.Unlock()
			metrics.WSClients.Set(0)
			return
		case c := <-h.register:
			h.mu.Lock()
			h.clients[c] = struct{}{}
			h.mu.Unlock()
			metrics.WSClients.Set(float64(len(h.clients)))
		case c := <-h.unregister:
			h.mu.Lock()
			if _, ok := h.clients[c]; ok {
				delete(h.clients, c)
				close(c.send)
				_ = c.conn.Close()
			}
			h.mu.Unlock()
			metrics.WSClients.Set(float64(len(h.clients)))
		case payload := <-h.broadcast:
			h.mu.RLock()
			for c := range h.clients {
				if !c.accepts(payload) {
					continue
				}
				select {
				case c.send <- payload:
				default:
					// Slow client: drop the frame rather than blocking all peers.
					slog.Debug("ws client buffer full, frame dropped")
				}
			}
			h.mu.RUnlock()
		}
	}
}

// ClientCount returns the current number of connected clients.
func (h *Hub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// Broadcast enqueues an envelope for every interested client.
func (h *Hub) Broadcast(msg models.WSMessage) {
	if msg.TS == 0 {
		msg.TS = time.Now().UnixMilli()
	}
	b, err := json.Marshal(msg)
	if err != nil {
		slog.Warn("ws marshal failed", "error", err)
		return
	}
	h.BroadcastRaw(b)
}

// BroadcastRaw enqueues an already-encoded JSON frame.
func (h *Hub) BroadcastRaw(payload []byte) {
	select {
	case h.broadcast <- append([]byte(nil), payload...):
	default:
		slog.Debug("ws broadcast queue full, frame dropped")
	}
}

// Handler upgrades HTTP connections and runs a client's read loop.
func (h *Hub) Handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		conn, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			slog.Warn("ws upgrade failed", "error", err)
			return
		}
		client := &Client{conn: conn, send: make(chan []byte, 256)}
		select {
		case h.register <- client:
		case <-time.After(time.Second):
			_ = conn.Close()
			return
		}
		go h.writePump(client)
		// Read loop: handle subscription frames and pong keepalive.
		conn.SetReadLimit(1 << 20)
		_ = conn.SetReadDeadline(time.Now().Add(75 * time.Second))
		conn.SetPongHandler(func(string) error {
			return conn.SetReadDeadline(time.Now().Add(75 * time.Second))
		})
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				break
			}
			var frame struct {
				Type       string   `json:"type"`
				Timeframes []string `json:"timeframes"`
			}
			if err := json.Unmarshal(raw, &frame); err != nil {
				continue // ignore malformed client frames
			}
			if strings.EqualFold(frame.Type, "subscribe") {
				client.setSubscriptions(frame.Timeframes)
			}
		}
		select {
		case h.unregister <- client:
		case <-time.After(time.Second):
		}
	}
}

func (h *Hub) writePump(c *Client) {
	ping := time.NewTicker(30 * time.Second)
	defer func() {
		ping.Stop()
		_ = c.conn.Close()
	}()
	for {
		select {
		case payload, ok := <-c.send:
			if !ok {
				_ = c.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
				return
			}
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.TextMessage, payload); err != nil {
				return
			}
		case <-ping.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// SubscribeRedis listens for WS envelopes published by the engine on the
// internal xau:ws channel and broadcasts them to local clients.
func (h *Hub) SubscribeRedis(ctx context.Context, c *cache.Cache) error {
	if c == nil {
		return nil
	}
	ps, err := c.Subscribe(ctx, cache.ChannelWS)
	if err != nil {
		return err
	}
	defer ps.Close()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-ps.Channel():
			if !ok {
				return nil
			}
			h.BroadcastRaw([]byte(msg.Payload))
		}
	}
}

// SubscribeTicks turns feed ticks published on the internal Redis channel into
// WS "tick" envelopes for connected dashboards.
func (h *Hub) SubscribeTicks(ctx context.Context, c *cache.Cache) error {
	if c == nil {
		return nil
	}
	ps, err := c.Subscribe(ctx, cache.ChannelTicks)
	if err != nil {
		return err
	}
	defer ps.Close()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-ps.Channel():
			if !ok {
				return nil
			}
			var tick models.Tick
			if err := json.Unmarshal([]byte(msg.Payload), &tick); err != nil {
				continue
			}
			h.Broadcast(models.WSMessage{Type: "tick", Data: tick})
		}
	}
}

// RedisBroadcaster implements engine.Hub by publishing envelopes to Redis.
// The Hub's subscriber then fans them out to all local clients.
type RedisBroadcaster struct {
	cache *cache.Cache
}

// NewRedisBroadcaster creates a Redis-backed engine.Hub.
func NewRedisBroadcaster(c *cache.Cache) *RedisBroadcaster { return &RedisBroadcaster{cache: c} }

// Broadcast publishes the envelope without blocking the analysis path.
func (r *RedisBroadcaster) Broadcast(msg models.WSMessage) {
	if r == nil || r.cache == nil {
		return
	}
	if msg.TS == 0 {
		msg.TS = time.Now().UnixMilli()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := r.cache.Publish(ctx, cache.ChannelWS, msg); err != nil {
		slog.Warn("ws redis publish failed", "error", err)
	}
}
