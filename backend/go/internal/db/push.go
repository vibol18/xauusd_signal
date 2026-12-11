package db

import (
	"context"
	"errors"
)

// SavePushSubscription persists a browser Web Push subscription so the alert
// dispatcher can deliver signals to the dashboard even when the tab is closed.
func (d *DB) SavePushSubscription(ctx context.Context, endpoint, p256dh, auth string) error {
	if endpoint == "" || p256dh == "" || auth == "" {
		return errors.New("db: incomplete push subscription")
	}
	_, err := d.Pool.ExecContext(ctx, `
		INSERT INTO push_subscriptions (endpoint, p256dh, auth, created_at)
		VALUES (?,?,?,NOW())
		ON DUPLICATE KEY UPDATE p256dh=VALUES(p256dh), auth=VALUES(auth)`,
		endpoint, p256dh, auth)
	return err
}
