package vmlab

import (
	"context"
	"errors"
	"testing"
	"time"
)

type guestVerifierFunc func(context.Context, string, int, string, string) error

func (f guestVerifierFunc) VerifyGuest(ctx context.Context, address string, port int, username, key string) error {
	return f(ctx, address, port, username, key)
}

func TestGuestReadinessRetryCoversDelayedGuestStartup(t *testing.T) {
	var attempts int
	var waits []time.Duration
	policy := guestReadinessRetryPolicy{
		attempts:       24,
		interval:       5 * time.Second,
		attemptTimeout: 8 * time.Second,
		wait: func(_ context.Context, duration time.Duration) error {
			waits = append(waits, duration)
			return nil
		},
	}
	verifier := guestVerifierFunc(func(context.Context, string, int, string, string) error {
		attempts++
		if attempts < 19 {
			return errors.New("guest ssh is not ready")
		}
		return nil
	})

	if err := verifyGuestWithRetry(context.Background(), verifier, "10.0.0.8", 22, "ubuntu", "key", policy); err != nil {
		t.Fatalf("guest becoming ready after more than 72 seconds should succeed: %v", err)
	}
	if attempts != 19 || len(waits) != 18 {
		t.Fatalf("attempts=%d waits=%d; want 19 probes and 18 retry waits", attempts, len(waits))
	}
	for index, duration := range waits {
		if duration != 5*time.Second {
			t.Fatalf("wait %d=%s; want 5s readiness interval", index, duration)
		}
	}
}

func TestGuestReadinessRetryStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var attempts int
	verifier := guestVerifierFunc(func(context.Context, string, int, string, string) error {
		attempts++
		return errors.New("guest ssh is not ready")
	})
	policy := guestReadinessRetryPolicy{
		attempts:       24,
		interval:       5 * time.Second,
		attemptTimeout: 8 * time.Second,
		wait: func(context.Context, time.Duration) error {
			cancel()
			return context.Canceled
		},
	}

	if err := verifyGuestWithRetry(ctx, verifier, "10.0.0.8", 22, "ubuntu", "key", policy); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled readiness wait error=%v; want context canceled", err)
	}
	if attempts != 1 {
		t.Fatalf("guest verifier called %d times after cancellation; want once", attempts)
	}
}
