package ai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
)

// Fallback is the backup model used when the main provider fails before it
// produced anything (unreachable, timed out, rejected the key or the quota).
type Fallback struct {
	ProviderID string `json:"providerId"`
	Model      string `json:"model"`
}

const fallbackKey = "fallback"

func (s *Service) Fallback(ctx context.Context) Fallback {
	var value Fallback
	_ = s.Setting(ctx, fallbackKey, &value)
	return value
}

func (s *Service) SetFallback(ctx context.Context, value Fallback) (Fallback, error) {
	value.ProviderID = strings.TrimSpace(value.ProviderID)
	value.Model = strings.TrimSpace(value.Model)
	if len(value.ProviderID) > 128 || len(value.Model) > 160 || (value.Model != "" && value.ProviderID == "") {
		return Fallback{}, ErrInvalid
	}
	return value, s.SetSetting(ctx, fallbackKey, value)
}

// shownWriter remembers whether anything the user can see (text, reasoning,
// a tool card) went out; status events alone do not count.
type shownWriter struct {
	io.Writer
	mu    sync.Mutex
	shown bool
}

var shownMarkers = [][]byte{[]byte(`"type":"delta"`), []byte(`"type":"reasoning"`), []byte(`"type":"tool_result"`), []byte(`"type":"tool_call"`)}

func (w *shownWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	if !w.shown {
		for _, marker := range shownMarkers {
			if bytes.Contains(p, marker) {
				w.shown = true
				break
			}
		}
	}
	w.mu.Unlock()
	return w.Writer.Write(p)
}

func (w *shownWriter) Shown() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.shown
}

// Flush keeps streaming working through the wrapper.
func (w *shownWriter) Flush() {
	if flusher, ok := w.Writer.(interface{ Flush() }); ok {
		flusher.Flush()
	}
}

// fallbackWorthy reports whether a failed attempt may be retried on the
// backup model: provider trouble, not the user's own limits or a cancel.
func fallbackWorthy(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	for _, own := range []error{ErrProviderOutcomeUnknown, ErrReasoningEffortUnavailable, ErrInvalid, ErrDuplicateRequest, ErrBudgetExceeded, ErrHostAIOff, ErrHostAIReadOnly, ErrUnavailable} {
		if errors.Is(err, own) {
			return false
		}
	}
	return true
}
