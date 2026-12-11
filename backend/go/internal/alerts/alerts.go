// Package alerts formats and delivers signal notifications. Every channel is
// implemented with real HTTP/SMTP calls; unconfigured channels skip cleanly.
package alerts

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/xau-signals/go-backend/internal/config"
	"github.com/xau-signals/go-backend/internal/metrics"
	"github.com/xau-signals/go-backend/internal/models"
)

// DeliveryLogger persists one row per delivery attempt.
type DeliveryLogger interface {
	LogAlertDelivery(ctx context.Context, signalID, channel, recipient, status string, errText string) error
}

// Dispatcher fans a signal out to all configured channels.
type Dispatcher struct {
	cfg    *config.Config
	logger DeliveryLogger
	client *http.Client
}

// New creates a dispatcher.
func New(cfg *config.Config, logger DeliveryLogger) *Dispatcher {
	return &Dispatcher{
		cfg: cfg, logger: logger,
		client: &http.Client{Timeout: 8 * time.Second},
	}
}

// Format renders the canonical alert message.
func (d *Dispatcher) Format(s models.Signal) string {
	icon := "🟢"
	if !s.IsBuy() {
		icon = "🔴"
	}
	reasons := strings.Join(s.Reasons, ", ")
	if reasons == "" {
		reasons = "confluence confirmed"
	}
	return fmt.Sprintf("%s %s %s @ %.2f | SL %.2f | TP1 %.2f | TP2 %.2f | Confidence %.0f%% | Reasons: %s",
		icon, s.Direction, s.Symbol, s.Entry, s.SL, s.TP1, s.TP2, s.Confidence, reasons)
}

// Dispatch starts one goroutine per configured channel and returns immediately.
// Each goroutine has its own timeout and always records its outcome.
func (d *Dispatcher) Dispatch(ctx context.Context, s models.Signal) {
	if d == nil || d.cfg == nil {
		return
	}
	text := d.Format(s)
	type job struct {
		channel string
		send    func(context.Context) (string, error)
		enabled bool
	}
	jobs := []job{
		{"telegram", func(c context.Context) (string, error) { return d.sendTelegram(c, text) }, d.cfg.TelegramBotToken != "" && d.cfg.TelegramChatID != ""},
		{"discord", func(c context.Context) (string, error) { return d.sendDiscord(c, text) }, d.cfg.DiscordWebhookURL != ""},
		{"smtp", func(c context.Context) (string, error) { return d.sendSMTP(c, s, text) }, d.cfg.SMTPHost != "" && d.cfg.AlertEmailTo != ""},
		{"line", func(c context.Context) (string, error) { return d.sendLINE(c, text) }, d.cfg.LineChannelAccessToken != "" && d.cfg.LineUserID != ""},
		{"webpush", func(c context.Context) (string, error) { return d.sendWebPush(c, s, text) }, d.cfg.WebPushVAPIDPrivate != "" && d.cfg.WebPushEndpoint != ""},
	}
	for _, j := range jobs {
		if !j.enabled {
			continue
		}
		go func(j job) {
			sendCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			recipient, err := j.send(sendCtx)
			status := "sent"
			errText := ""
			if err != nil {
				status = "failed"
				errText = err.Error()
				slog.Warn("alert delivery failed", "channel", j.channel, "signal", s.ID, "error", err)
			}
			metrics.AlertDeliveriesTotal.WithLabelValues(j.channel, status).Inc()
			if d.logger != nil {
				if logErr := d.logger.LogAlertDelivery(context.Background(), s.ID, j.channel, recipient, status, errText); logErr != nil {
					slog.Warn("alert delivery log failed", "channel", j.channel, "error", logErr)
				}
			}
		}(j)
	}
}

func (d *Dispatcher) postJSON(ctx context.Context, target string, payload any, headers map[string]string) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %s: %s", resp.Status, strings.TrimSpace(string(respBody)))
	}
	return nil
}

func (d *Dispatcher) sendTelegram(ctx context.Context, text string) (string, error) {
	target := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", url.PathEscape(d.cfg.TelegramBotToken))
	err := d.postJSON(ctx, target, map[string]any{
		"chat_id": d.cfg.TelegramChatID, "text": text, "disable_web_page_preview": true,
	}, nil)
	return d.cfg.TelegramChatID, err
}

func (d *Dispatcher) sendDiscord(ctx context.Context, text string) (string, error) {
	err := d.postJSON(ctx, d.cfg.DiscordWebhookURL, map[string]any{"content": text}, nil)
	return "webhook", err
}

func (d *Dispatcher) sendLINE(ctx context.Context, text string) (string, error) {
	err := d.postJSON(ctx, "https://api.line.me/v2/bot/message/push", map[string]any{
		"to":       d.cfg.LineUserID,
		"messages": []map[string]any{{"type": "text", "text": text}},
	}, map[string]string{"Authorization": "Bearer " + d.cfg.LineChannelAccessToken})
	return d.cfg.LineUserID, err
}

// sendSMTP delivers plain-text email with opportunistic STARTTLS.
func (d *Dispatcher) sendSMTP(ctx context.Context, s models.Signal, text string) (string, error) {
	host := d.cfg.SMTPHost
	port := d.cfg.SMTPPort
	if port <= 0 {
		port = 587
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	var conn net.Conn
	var err error
	if port == 465 {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return d.cfg.AlertEmailTo, err
	}
	defer conn.Close()
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return d.cfg.AlertEmailTo, err
	}
	defer client.Close()
	if port != 465 {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
				return d.cfg.AlertEmailTo, err
			}
		}
	}
	if d.cfg.SMTPUser != "" {
		if err := client.Auth(smtp.PlainAuth("", d.cfg.SMTPUser, d.cfg.SMTPPass, host)); err != nil {
			return d.cfg.AlertEmailTo, err
		}
	}
	from := d.cfg.SMTPFrom
	if from == "" {
		from = d.cfg.SMTPUser
	}
	if from == "" {
		from = "xau-signals@localhost"
	}
	if err := client.Mail(from); err != nil {
		return d.cfg.AlertEmailTo, err
	}
	if err := client.Rcpt(d.cfg.AlertEmailTo); err != nil {
		return d.cfg.AlertEmailTo, err
	}
	w, err := client.Data()
	if err != nil {
		return d.cfg.AlertEmailTo, err
	}
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s %s signal %s\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		from, d.cfg.AlertEmailTo, s.Direction, s.Symbol, s.ID, text)
	if _, err := io.WriteString(w, msg); err != nil {
		_ = w.Close()
		return d.cfg.AlertEmailTo, err
	}
	if err := w.Close(); err != nil {
		return d.cfg.AlertEmailTo, err
	}
	_ = client.Quit()
	return d.cfg.AlertEmailTo, nil
}

// sendWebPush is a best-effort VAPID push to a single configured endpoint.
//
// TODO(webpush): browser subscription management (registering PushManager
// subscriptions and storing their endpoints) is owned by the frontend. This
// implementation signs a valid VAPID JWT and POSTs to WEB_PUSH_ENDPOINT, so it
// is functional for a pre-provisioned subscription but cannot enrol new ones.
func (d *Dispatcher) sendWebPush(ctx context.Context, s models.Signal, text string) (string, error) {
	key, err := vapidPrivateKey(d.cfg.WebPushVAPIDPrivate)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(d.cfg.WebPushEndpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("webpush: invalid WEB_PUSH_ENDPOINT")
	}
	audience := u.Scheme + "://" + u.Host
	token := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"aud": audience,
		"exp": time.Now().Add(12 * time.Hour).Unix(),
		"sub": "mailto:admin@localhost",
	})
	jwtText, err := token.SignedString(key)
	if err != nil {
		return "", err
	}
	pub := base64.RawURLEncoding.EncodeToString(elliptic.Marshal(
		elliptic.P256(), key.PublicKey.X, key.PublicKey.Y))
	return u.String(), d.postJSON(ctx, u.String(), map[string]any{
		"title": fmt.Sprintf("%s %s signal", s.Direction, s.Symbol),
		"body":  text,
	}, map[string]string{
		"Authorization": fmt.Sprintf("vapid t=%s, k=%s", jwtText, pub),
		"TTL":           "300",
		"Urgency":       "high",
	})
}

func vapidPrivateKey(raw string) (*ecdsa.PrivateKey, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(decoded) != 32 {
		return nil, fmt.Errorf("webpush: WEB_PUSH_VAPID_PRIVATE must be 32 base64url bytes")
	}
	d := new(big.Int).SetBytes(decoded)
	x, y := elliptic.P256().ScalarBaseMult(d.Bytes())
	return &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y},
		D:         d,
	}, nil
}
