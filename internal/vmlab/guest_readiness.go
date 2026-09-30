package vmlab

import (
	"context"
	"time"
)

const (
	guestReadinessAttempts       = 24
	guestReadinessInterval       = 5 * time.Second
	guestReadinessAttemptTimeout = 8 * time.Second
)

type guestReadinessRetryPolicy struct {
	attempts       int
	interval       time.Duration
	attemptTimeout time.Duration
	wait           func(context.Context, time.Duration) error
}

func defaultGuestReadinessRetryPolicy() guestReadinessRetryPolicy {
	return guestReadinessRetryPolicy{
		attempts:       guestReadinessAttempts,
		interval:       guestReadinessInterval,
		attemptTimeout: guestReadinessAttemptTimeout,
		wait:           waitForGuestReadinessRetry,
	}
}

func verifyGuestWithRetry(ctx context.Context, verifier interface {
	VerifyGuest(context.Context, string, int, string, string) error
}, address string, port int, username, key string, policy guestReadinessRetryPolicy) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if policy.attempts < 1 {
		policy.attempts = guestReadinessAttempts
	}
	if policy.attemptTimeout <= 0 {
		policy.attemptTimeout = guestReadinessAttemptTimeout
	}
	if policy.interval < 0 {
		policy.interval = 0
	}
	if policy.wait == nil {
		policy.wait = waitForGuestReadinessRetry
	}

	var verifyErr error
	for attempt := 0; attempt < policy.attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		verifyCtx, cancel := context.WithTimeout(ctx, policy.attemptTimeout)
		verifyErr = verifier.VerifyGuest(verifyCtx, address, port, username, key)
		cancel()
		if verifyErr == nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if attempt+1 < policy.attempts {
			if err := policy.wait(ctx, policy.interval); err != nil {
				return err
			}
		}
	}
	return verifyErr
}

func waitForGuestReadinessRetry(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
