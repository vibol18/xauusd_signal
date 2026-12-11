// Package provider implements market data feeds. Every provider reconnects with
// exponential backoff, honours context cancellation and never panics on
// malformed upstream messages.
package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/xau-signals/go-backend/internal/metrics"
	"github.com/xau-signals/go-backend/internal/models"
)

// Provider is the minimal contract used by the feed manager.
type Provider interface {
	Name() string
	Connect(ctx context.Context) error
	Subscribe(symbols []string) (<-chan models.Tick, error)
	Close() error
	Backfill(ctx context.Context, symbol, timeframe string, days int) ([]models.Candle, error)
}

// Credentials carries the keys needed by the concrete providers. Only the
// selected provider's keys are required; all others may be empty.
type Credentials struct {
	Symbol           string
	OandaAPIKey      string
	OandaAccountID   string
	OandaEnv         string
	OandaAPIURL      string
	OandaStreamURL   string
	TwelveDataAPIKey string
	PythWSURL        string
	PolygonAPIKey    string
	FinnhubAPIKey    string
	MT5BridgeURL     string

	FeedStaleSeconds     int
	FeedMinActiveSeconds int
	FeedPollIntervalMS   int
	FeedFailoverOrder    []string

	// OnIssue reports provider-level data problems (missing key, rate limit,
	// upstream outage) to the market guard. It is optional and never receives
	// credentials or response bodies.
	OnIssue func(string)
}

func (c Credentials) reportIssue(reason string) {
	if c.OnIssue != nil {
		c.OnIssue(reason)
	}
}

// pollInterval clamps the configurable polling cadence of HTTP-based feeds.
func pollInterval(ms, fallbackMS int) time.Duration {
	if ms <= 0 {
		ms = fallbackMS
	}
	if ms < 100 {
		ms = 100
	}
	if ms > 60000 {
		ms = 60000
	}
	return time.Duration(ms) * time.Millisecond
}

// New is the provider factory. Non-default providers fail fast with an
// actionable message when their credentials are absent.
func New(name string, c Credentials) (Provider, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "public", "keyless":
		// A configured Twelve Data key takes precedence: it is a real feed with
		// native history for every timeframe. The public feed is the keyless
		// real-market fallback and never fabricates prices or candles.
		if c.TwelveDataAPIKey != "" {
			return newTwelveData(c), nil
		}
		return newPublic(c), nil
	case "oanda":
		if c.OandaAPIKey == "" || c.OandaAccountID == "" {
			return nil, errors.New("oanda provider requires OANDA_API_KEY and OANDA_ACCOUNT_ID")
		}
		return newOanda(c), nil
	case "twelvedata":
		return newTwelveData(c), nil
	case "finnhub":
		if c.FinnhubAPIKey == "" {
			return nil, errors.New("finnhub provider requires FINNHUB_API_KEY")
		}
		return newFinnhub(c), nil
	case "polygon":
		if c.PolygonAPIKey == "" {
			return nil, errors.New("polygon provider requires POLYGON_API_KEY")
		}
		return newPolygon(c), nil
	case "mt5":
		if c.MT5BridgeURL == "" {
			return nil, errors.New("mt5 provider requires MT5_BRIDGE_URL")
		}
		return newMT5(c), nil
	case "pyth", "polymarket":
		return newPyth(c), nil
	case "auto", "failover":
		return newAutoFailover(c)
	default:
		return nil, fmt.Errorf("unknown market data provider %q (want auto, public, oanda, twelvedata, pyth, finnhub, polygon or mt5)", name)
	}
}

// streamer is the shared reconnect/read loop for WebSocket providers.
type streamer struct {
	name      string
	url       string
	headers   http.Header
	subscribe func(*websocket.Conn) error
	parse     func([]byte) ([]models.Tick, bool)

	// Optional hooks: onFrame sees every raw frame before parsing, onFailure is
	// called for connection/subscription errors, and pingEvery sends a text
	// heartbeat frame (used by legacy Polymarket RTDS).
	onFrame   func([]byte)
	onFailure func(error)
	pingEvery time.Duration
	pingText  string

	ticks     chan models.Tick
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	mu        sync.Mutex
	conn      *websocket.Conn
	once      sync.Once
	startOnce sync.Once
	dialer    websocket.Dialer
}

func newStreamer(name, url string, headers http.Header, subscribe func(*websocket.Conn) error, parse func([]byte) ([]models.Tick, bool)) *streamer {
	ctx, cancel := context.WithCancel(context.Background())
	return &streamer{
		name: name, url: url, headers: headers, subscribe: subscribe, parse: parse,
		ticks: make(chan models.Tick, 256), ctx: ctx, cancel: cancel,
		dialer: websocket.Dialer{HandshakeTimeout: 10 * time.Second, ReadBufferSize: 4096, WriteBufferSize: 4096},
	}
}

func (s *streamer) connect() error {
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	// A second Connect call is harmless: the loop starts only once.
	s.startOnce.Do(func() {
		s.wg.Add(1)
		go s.loop()
	})
	return nil
}

func (s *streamer) loop() {
	defer s.wg.Done()
	backoff := time.Second
	for s.ctx.Err() == nil {
		conn, _, err := s.dialer.DialContext(s.ctx, s.url, s.headers)
		if err != nil {
			s.reconnect(err, &backoff)
			continue
		}
		s.mu.Lock()
		s.conn = conn
		s.mu.Unlock()
		conn.SetReadLimit(1 << 20)
		if s.subscribe != nil {
			if err := s.subscribe(conn); err != nil {
				slog.Warn("feed subscribe failed", "provider", s.name, "error", err)
				_ = conn.Close()
				s.reconnect(err, &backoff)
				continue
			}
		}
		pingCtx, stopPing := context.WithCancel(s.ctx)
		if s.pingEvery > 0 && s.pingText != "" {
			go s.sendHeartbeats(pingCtx, conn)
		}
		func() {
			defer stopPing()
			defer func() {
				_ = conn.Close()
				s.mu.Lock()
				s.conn = nil
				s.mu.Unlock()
			}()
			backoff = time.Second
		readLoop:
			for s.ctx.Err() == nil {
				_, raw, err := conn.ReadMessage()
				if err != nil {
					break readLoop
				}
				if s.onFrame != nil {
					s.onFrame(raw)
				}
				for _, tick := range s.safeParse(raw) {
					select {
					case s.ticks <- tick:
					case <-s.ctx.Done():
						return
					}
				}
			}
		}()
		s.reconnect(errors.New("websocket disconnected"), &backoff)
	}
}

func (s *streamer) sendHeartbeats(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(s.pingEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := conn.WriteMessage(websocket.TextMessage, []byte(s.pingText)); err != nil {
				slog.Debug("feed heartbeat stopped", "provider", s.name, "error", err)
				return
			}
		}
	}
}

// emit lets non-WebSocket sources (for example REST polling) publish into the
// same tick channel as the WebSocket loop.
func (s *streamer) emit(t models.Tick) bool {
	select {
	case s.ticks <- t:
		return true
	case <-s.ctx.Done():
		return false
	}
}

// safeParse converts an invalid upstream frame into a logged warning instead
// of a process crash.
func (s *streamer) safeParse(raw []byte) (out []models.Tick) {
	defer func() {
		if r := recover(); r != nil {
			slog.Warn("feed dropped malformed message", "provider", s.name, "panic", fmt.Sprint(r))
			out = nil
		}
	}()
	ticks, heartbeat := s.parse(raw)
	if heartbeat || len(ticks) == 0 {
		return nil
	}
	for _, t := range ticks {
		if t.Symbol == "" {
			t.Symbol = defaultSymbol
		}
		if t.Time <= 0 {
			t.Time = time.Now().Unix()
		}
		if t.Bid <= 0 || t.Ask <= 0 || t.Ask < t.Bid {
			continue
		}
		out = append(out, t)
	}
	return out
}

func (s *streamer) reconnect(err error, backoff *time.Duration) {
	if s.ctx.Err() != nil {
		return
	}
	if s.onFailure != nil {
		s.onFailure(err)
	}
	metrics.FeedReconnectsTotal.WithLabelValues(s.name).Inc()
	slog.Warn("feed reconnecting", "provider", s.name, "error", err, "backoff", backoff.String())
	select {
	case <-time.After(*backoff):
	case <-s.ctx.Done():
		return
	}
	*backoff *= 2
	if *backoff > 30*time.Second {
		*backoff = 30 * time.Second
	}
}

func (s *streamer) subscribeTicks() (<-chan models.Tick, error) { return s.ticks, nil }

func (s *streamer) close() error {
	var err error
	s.once.Do(func() {
		s.cancel()
		s.mu.Lock()
		if s.conn != nil {
			err = s.conn.Close()
		}
		s.mu.Unlock()
		s.wg.Wait()
		close(s.ticks)
	})
	return err
}

const defaultSymbol = "XAUUSD"

// doJSON is a shared HTTP helper with context, timeout and status validation.
func doJSON(ctx context.Context, req *http.Request, dst any) error {
	resp, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %s: %s", resp.Status, readBodySnippet(resp))
	}
	if dst == nil {
		return nil
	}
	return decodeJSON(resp, dst)
}
