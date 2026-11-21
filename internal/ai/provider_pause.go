package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Provider pauses (AG1). When a round has used its quick retries and the
// model service still fails in a way that passes (overloaded, rate limited,
// a relay dropping the stream), the run does not end: it pauses, says when it
// tries again, and carries on from where it was. Nothing is executing while it
// waits, so a panel restart during a pause continues the run by itself. The
// user can retry at once or stop. Errors that do not pass (a rejected key, an
// exhausted quota, a refused request) still end the run.

// providerPauseSchedule is how long each successive pause waits; tests
// shorten it.
var providerPauseSchedule = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute}

// providerPauseLimit is the most a run waits for its provider in total.
var providerPauseLimit = 2 * time.Hour

// providerAttemptsAfterPause is how many quick retries a round gets after a
// pause: the pause itself was the long wait.
const providerAttemptsAfterPause = 2

// ErrProviderStream is a model service reporting an error inside its stream.
var ErrProviderStream = errorText("AI provider stream failed")

// providerStreamError is an error event inside a provider's stream, sorted
// by what can be done about it. Its detail never reaches the browser.
type providerStreamError struct {
	kind   string // transient, context, auth, quota, invalid
	detail string
}

func (e *providerStreamError) Error() string { return "AI provider stream failed (" + e.kind + ")" }
func (e *providerStreamError) Unwrap() error { return ErrProviderStream }

// public is the error the browser and the run record get.
func (e *providerStreamError) public() error {
	switch e.kind {
	case "auth":
		return ErrProviderAuth
	case "quota":
		return ErrProviderQuota
	case "context":
		return ErrProviderContext
	}
	return ErrProviderUnavailable
}

var (
	quotaWords     = []string{"quota", "credit", "balance", "insufficient", "billing", "余额", "额度", "欠费"}
	authWords      = []string{"unauthorized", "invalid_api_key", "invalid api key", "authentication", "permission_denied", "forbidden", "鉴权", "认证失败"}
	contextWords   = []string{"context_length", "context length", "maximum context", "context window", "too many tokens", "prompt is too long", "input is too long", "max_tokens_exceeded", "reduce the length", "上下文长度", "超出上下文", "超过最大长度"}
	transientWords = []string{"overloaded", "rate_limit", "rate limit", "server_error", "internal", "timeout", "timed out", "unavailable", "try again", "busy", "capacity", "temporar", "502", "503", "504", "529", "繁忙", "过载", "限流", "稍后"}
	invalidWords   = []string{"invalid_request", "invalid request", "bad request", "not supported", "unsupported", "content_filter", "safety", "moderation"}
)

func containsAny(text string, words []string) bool {
	for _, word := range words {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

// contextTooLong recognizes a provider refusing a request for its size.
func contextTooLong(text string) bool { return containsAny(strings.ToLower(text), contextWords) }

// classifyStreamError sorts an "error" value from a stream event: an object
// with type, code and message as OpenAI and Anthropic send it, or a string.
func classifyStreamError(value any) *providerStreamError {
	var parts []string
	switch typed := value.(type) {
	case string:
		parts = append(parts, typed)
	case map[string]any:
		for _, key := range []string{"type", "code", "status", "message", "error"} {
			if item, ok := typed[key]; ok && item != nil {
				parts = append(parts, fmt.Sprint(item))
			}
		}
	default:
		parts = append(parts, fmt.Sprint(typed))
	}
	text := strings.ToLower(strings.Join(parts, " "))
	failure := &providerStreamError{detail: clipText(text, 300)}
	switch {
	case containsAny(text, quotaWords):
		failure.kind = "quota"
	case containsAny(text, authWords):
		failure.kind = "auth"
	case containsAny(text, contextWords):
		failure.kind = "context"
	case containsAny(text, transientWords):
		failure.kind = "transient"
	case containsAny(text, invalidWords):
		failure.kind = "invalid"
	default:
		// A relay that breaks off mid-answer rarely says why; what it says is
		// usually passing.
		failure.kind = "transient"
	}
	return failure
}

// streamFailure reports whether err is a stream error event, and which.
func streamFailure(err error) (*providerStreamError, bool) {
	var failure *providerStreamError
	if errors.As(err, &failure) {
		return failure, true
	}
	return nil, false
}

// retryableProviderError is a failure that asking the model service again
// can fix: a dropped or refused connection, a request whose answer never
// arrived, a passing upstream status or stream error. A cancel, a rejected
// key or quota, and a refused request are not.
func retryableProviderError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return false
	}
	if failure, ok := streamFailure(err); ok {
		return failure.kind == "transient"
	}
	for _, final := range []error{ErrProviderAuth, ErrProviderQuota, ErrProviderModel, ErrProviderContext, ErrInvalid, ErrBudgetExceeded, ErrRunBudget, ErrReasoningEffortUnavailable} {
		if errors.Is(err, final) {
			return false
		}
	}
	return true
}

// providerPauseState is what one run has waited for its provider so far.
type providerPauseState struct {
	count int
	total time.Duration
	// switchBackup moves the run to the backup model; it reports whether it
	// did. It is tried once.
	switchBackup func() bool
	// disabled skips pausing: a backup model takes over instead.
	disabled bool
}

// providerPauses holds a wake-up channel for every run waiting on its
// provider, by run id, so "retry now" can end the wait.
var providerPauses sync.Map

// WakeProviderPause ends the user's run's pause for its provider now. It
// reports whether the run was pausing.
func (s *Service) WakeProviderPause(userID, runID string) (bool, error) {
	if _, err := s.FindRun(userID, runID); err != nil {
		return false, err
	}
	value, ok := providerPauses.Load(runID)
	if !ok {
		return false, nil
	}
	wake := value.(chan struct{})
	select {
	case wake <- struct{}{}:
	default:
	}
	return true, nil
}

// pauseForProvider waits before the run asks its provider again. It returns
// ErrProviderRetryBudget once the run has waited providerPauseLimit in total
// or spent every retry; the caller then ends the run with the last error.
func (s *Service) pauseForProvider(ctx context.Context, output interface{ Write([]byte) (int, error) }, started time.Time, state *providerPauseState, reason string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if state.disabled || providerRunRetriesLeft(ctx) <= providerAttemptsAfterPause {
		return ErrProviderRetryBudget
	}
	delay := providerPauseSchedule[min(state.count, len(providerPauseSchedule)-1)]
	if state.total+delay > providerPauseLimit {
		return ErrProviderRetryBudget
	}
	state.count++
	id := requestID(ctx)
	wake := make(chan struct{}, 1)
	if id != "" {
		providerPauses.Store(id, wake)
		defer providerPauses.CompareAndDelete(id, wake)
	}
	if s.cfg.Trace != nil {
		s.cfg.Trace(ctx, TraceEvent{RequestID: id, Stage: "provider_paused", ElapsedMS: time.Since(started).Milliseconds(), Detail: fmt.Sprintf("%s, pause %d, wait %s", reason, state.count, delay)})
	}
	if err := writeEvent(output, streamEvent{Type: "status", Status: "provider_paused", RequestID: id, Result: map[string]any{"pause": state.count, "reason": reason, "waitSeconds": int(delay / time.Second), "runId": id}}); err != nil {
		return err
	}
	begin := time.Now()
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	case <-wake:
	}
	state.total += time.Since(begin)
	// The request after a pause counts as a retry of the run.
	spendRunRetry(ctx)
	refillProviderRound(ctx, providerAttemptsAfterPause)
	return nil
}

// forceShrinkContext makes a request the provider refused for its size
// smaller: earlier rounds' results and narration are cut hard, and when there
// are none yet the oldest history goes. It reports whether anything changed.
func forceShrinkContext(messages []map[string]any, keepFrom int) ([]map[string]any, bool) {
	before := len(messages)
	if keepFrom > 1 && keepFrom <= len(messages) {
		older := messages[1:keepFrom]
		compactToolMessages(older, 200)
		for _, message := range older {
			if content, ok := message["content"].(string); ok && message["role"] == "assistant" && len(content) > 300 {
				message["content"] = clipText(content, 300) + "…"
			}
		}
		return messages, true
	}
	// The history itself is too big: keep the system prompt and the newest
	// half of the rest (at least the last two messages).
	start := 0
	if before > 0 && messages[0]["role"] == "system" {
		start = 1
	}
	rest := before - start
	if rest <= 2 {
		return messages, false
	}
	drop := rest / 2
	if rest-drop < 2 {
		drop = rest - 2
	}
	// Never start the kept part with a tool result whose call was dropped.
	for drop < rest-1 && messages[start+drop]["role"] == "tool" {
		drop++
	}
	shrunk := append(append([]map[string]any{}, messages[:start]...), messages[start+drop:]...)
	return shrunk, true
}

// streamResumeNote asks the model to go on from where its broken answer stopped.
const streamResumeNote = "（系统提示）上一次回复在传输中断开了，已经收到的内容就是上面这段（没有执行任何工具）。请紧接着断开的地方继续，不要重复已经写过的内容；如果需要调用工具，现在重新调用。"

// providerRetry decides how a round goes on after a failed attempt. raw is
// what failed and final is the error that ends the run if nothing helps. A
// failure worth retrying gets a quick retry while the round has some, then
// the backup model if one is set (from the second pause on), then a pause.
// It returns nil when the caller should ask again.
func (s *Service) providerRetry(ctx context.Context, output interface{ Write([]byte) (int, error) }, started time.Time, transient *int, pause *providerPauseState, reason string, header http.Header, raw, final error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !retryableProviderError(ctx, raw) {
		return final
	}
	if *transient < transientTries {
		err := s.waitRetry(ctx, output, started, *transient, reason, header)
		if err == nil {
			*transient++
			return nil
		}
		if !errors.Is(err, ErrProviderRetryBudget) {
			return err
		}
	}
	if pause.count >= 1 && pause.switchBackup != nil {
		switchTo := pause.switchBackup
		pause.switchBackup = nil
		if switchTo() {
			*transient = 0
			refillProviderRound(ctx, providerRetriesPerRound)
			return nil
		}
	}
	if err := s.pauseForProvider(ctx, output, started, pause, reason); err != nil {
		// A backup model taking over gets the real cause; otherwise the run
		// says the provider stayed unavailable through every retry and wait.
		if errors.Is(err, ErrProviderRetryBudget) && pause.disabled {
			return final
		}
		return err
	}
	*transient = 0
	return nil
}
