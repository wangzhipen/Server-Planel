package ai

import (
	"context"
	"net/http"
	"sync/atomic"
)

type providerRetryBudgetKey struct{}
type providerRetryBudget struct {
	remaining atomic.Int32
	reserved  atomic.Int32
}

// Additional automatic attempts across all provider rounds, not tool rounds.
const maxProviderRetries = 3

func withProviderRetryBudget(ctx context.Context) context.Context {
	// A cleared (nil) budget, as a fan-out sub-run has, starts a fresh one.
	if budget, ok := ctx.Value(providerRetryBudgetKey{}).(*providerRetryBudget); ok && budget != nil {
		return ctx
	}
	budget := &providerRetryBudget{}
	budget.remaining.Store(maxProviderRetries)
	return context.WithValue(ctx, providerRetryBudgetKey{}, budget)
}
func consumeProviderRetry(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	budget, _ := ctx.Value(providerRetryBudgetKey{}).(*providerRetryBudget)
	if budget == nil {
		return true
	}
	for {
		left := budget.remaining.Load()
		if left <= budget.reserved.Load() {
			return false
		}
		if budget.remaining.CompareAndSwap(left, left-1) {
			return true
		}
	}
}
func requireProviderRetry(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !consumeProviderRetry(ctx) {
		return ErrProviderRetryBudget
	}
	return nil
}

type providerAttemptKey struct{}
type providerAttempt struct{ sent atomic.Bool }

func normalizeProviderRequestError(ctx context.Context, request *http.Request, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if state, ok := request.Context().Value(providerAttemptKey{}).(*providerAttempt); ok && state.sent.Load() {
		return ErrProviderOutcomeUnknown
	}
	return err
}

func providerRetryProgress(ctx context.Context, local int) (int, int) {
	if budget, ok := ctx.Value(providerRetryBudgetKey{}).(*providerRetryBudget); ok {
		return maxProviderRetries - int(budget.remaining.Load()), maxProviderRetries
	}
	return local + 1, transientTries
}

// Preserve an explicitly configured backup without granting a second budget.
func reserveProviderFallback(ctx context.Context) {
	if budget, ok := ctx.Value(providerRetryBudgetKey{}).(*providerRetryBudget); ok {
		budget.reserved.Store(1)
	}
}
func useProviderFallback(ctx context.Context) error {
	if budget, ok := ctx.Value(providerRetryBudgetKey{}).(*providerRetryBudget); ok {
		budget.reserved.Store(0)
	}
	return requireProviderRetry(ctx)
}
