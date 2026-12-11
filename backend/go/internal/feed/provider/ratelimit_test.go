package provider

import (
	"context"
	"testing"
	"time"
)

// TestTDRateLimiterNeverExceedsEightPerMinute drives the bucket with a fake
// clock: no eight-request window can issue a ninth request.
func TestTDRateLimiterNeverExceedsEightPerMinute(t *testing.T) {
	base := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	now := base
	l := newTDRateLimiterAt(8, 800, func() time.Time { return now })

	for i := 0; i < 8; i++ {
		ok, _, err := l.allow(now)
		if !ok || err != nil {
			t.Fatalf("request %d in first window denied: ok=%v err=%v", i+1, ok, err)
		}
	}
	if ok, _, err := l.allow(now); ok || err != nil {
		t.Fatalf("9th request in the same instant must be denied: ok=%v err=%v", ok, err)
	}
	// The free-tier counter is a rolling 60s window: a fast burst must not be
	// followed by another burst after 7.5s.
	now = base.Add(7500 * time.Millisecond)
	if ok, _, err := l.allow(now); ok || err != nil {
		t.Fatalf("a burst must not be followed by a request after 7.5s: ok=%v err=%v", ok, err)
	}

	// Once the oldest hits leave the window, exactly eight requests fit again.
	now = base.Add(time.Minute)
	for i := 0; i < 8; i++ {
		ok, _, err := l.allow(now)
		if !ok || err != nil {
			t.Fatalf("request %d in second window denied: ok=%v err=%v", i+1, ok, err)
		}
	}
	if ok, _, err := l.allow(now); ok || err != nil {
		t.Fatalf("9th request in second window must be denied: ok=%v err=%v", ok, err)
	}
}

func TestTDRateLimiterDailyCounterResetsAtUTCMidnight(t *testing.T) {
	base := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	now := base
	l := newTDRateLimiterAt(8, 800, func() time.Time { return now })

	for i := 0; i < 800; i++ {
		ok, _, err := l.allow(now)
		if !ok || err != nil {
			t.Fatalf("request %d denied before daily quota: ok=%v err=%v", i+1, ok, err)
		}
		now = now.Add(7500 * time.Millisecond) // one token per request
	}
	if ok, _, err := l.allow(now); ok || err == nil {
		t.Fatalf("801st request in the same UTC day must fail: ok=%v err=%v", ok, err)
	}

	now = base.AddDate(0, 0, 1).Add(time.Second)
	if ok, _, err := l.allow(now); !ok || err != nil {
		t.Fatalf("bucket must reset on the next UTC day: ok=%v err=%v", ok, err)
	}
}

func TestTDRateLimiterWaitHonoursContextCancellation(t *testing.T) {
	base := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	now := base
	l := newTDRateLimiterAt(8, 800, func() time.Time { return now })
	for i := 0; i < 8; i++ {
		if ok, _, _ := l.allow(now); !ok {
			t.Fatal("expected first eight requests to be allowed")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.wait(ctx); err != context.Canceled {
		t.Fatalf("wait must respect cancellation, got %v", err)
	}
}
