package ai

import (
	"context"
	"net/http"
	"sync/atomic"
)

// Provider retries (AG1). A long task makes hundreds of model requests; one
// shared allowance of three retries for all of them meant a task that hit a
// few hiccups early ended on the next one. Each round now has its own
// allowance, refilled when a round succeeds, and the whole run has a ceiling
// so a provider that never recovers cannot be called forever. A model request
// changes nothing by itself, so asking again is safe: what a broken turn
// planned never runs.
type providerRetryBudgetKey struct{}
type providerRetryBudget struct {
	remaining atomic.Int32 // whole run
	round     atomic.Int32 // this round
	reserved  atomic.Int32
}

const (
	// providerRetriesPerRound is how many automatic attempts one round gets
	// before the run pauses for the provider (provider_pause.go).
	providerRetriesPerRound = 6
	// maxProviderRetries bounds automatic attempts across the whole run.
	maxProviderRetries = 60
)

func withProviderRetryBudget(ctx context.Context) context.Context {
	// A cleared (nil) budget, as a fan-out sub-run has, starts a fresh one.
	if budget, ok := ctx.Value(providerRetryBudgetKey{}).(*providerRetryBudget); ok && budget != nil {
		return ctx
	}
	budget := &providerRetryBudget{}
	budget.remaining.Store(maxProviderRetries)
	budget.round.Store(providerRetriesPerRound)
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
		left := budget.round.Load()
		if left <= budget.reserved.Load() || budget.remaining.Load() <= 0 {
			return false
		}
		if budget.round.CompareAndSwap(left, left-1) {
			budget.remaining.Add(-1)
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

// refillProviderRound gives the next round its own allowance: called when a
// round got a usable answer, and with a smaller allowance after a pause.
func refillProviderRound(ctx context.Context, attempts int) {
	if budget, ok := ctx.Value(providerRetryBudgetKey{}).(*providerRetryBudget); ok && budget != nil {
		budget.round.Store(int32(attempts) + budget.reserved.Load())
	}
}

// spendRunRetry counts one attempt against the whole run.
func spendRunRetry(ctx context.Context) {
	if budget, ok := ctx.Value(providerRetryBudgetKey{}).(*providerRetryBudget); ok && budget != nil {
		budget.remaining.Add(-1)
	}
}

// providerRunRetriesLeft is what the whole run still has.
func providerRunRetriesLeft(ctx context.Context) int {
	if budget, ok := ctx.Value(providerRetryBudgetKey{}).(*providerRetryBudget); ok && budget != nil {
		return int(budget.remaining.Load())
	}
	return maxProviderRetries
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
	if budget, ok := ctx.Value(providerRetryBudgetKey{}).(*providerRetryBudget); ok && budget != nil {
		return providerRetriesPerRound - int(budget.round.Load()-budget.reserved.Load()), providerRetriesPerRound
	}
	return local + 1, transientTries
}

// fallbackReserved says a backup model waits to take over this run.
func fallbackReserved(ctx context.Context) bool {
	budget, ok := ctx.Value(providerRetryBudgetKey{}).(*providerRetryBudget)
	return ok && budget != nil && budget.reserved.Load() > 0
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
