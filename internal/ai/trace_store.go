package ai

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// Request traces: the stages one chat request went through, with timings,
// kept so an administrator can look up the request ID an error showed and
// see where the time went (thinking, tools, waiting for the model) and why
// it failed, without reading the server log. A trace holds stage names,
// timings and redacted failure reasons only, never prompts or output.

type TraceStage struct {
	ContextProfile      string `json:"contextProfile,omitempty"`
	InitialSystemBytes  int    `json:"initialSystemBytes,omitempty"`
	InitialHistoryBytes int    `json:"initialHistoryBytes,omitempty"`
	Stage               string `json:"stage"`
	ElapsedMS           int64  `json:"elapsedMs"`
	Detail              string `json:"detail,omitempty"`
	RequestBytes        int    `json:"requestBytes,omitempty"`
	ToolSchemaBytes     int    `json:"toolSchemaBytes,omitempty"`
}

type RequestTrace struct {
	RequestID       string       `json:"requestId"`
	UserID          string       `json:"userId,omitempty"`
	ConversationID  string       `json:"conversationId,omitempty"`
	ProviderID      string       `json:"providerId,omitempty"`
	Model           string       `json:"model,omitempty"`
	ReasoningEffort string       `json:"reasoningEffort,omitempty"`
	Mode            string       `json:"mode,omitempty"`
	StartedAt       time.Time    `json:"startedAt"`
	Outcome         string       `json:"outcome"` // running | success | failed | canceled
	Detail          string       `json:"detail,omitempty"`
	TotalMS         int64        `json:"totalMs"`
	ThinkingMS      int64        `json:"thinkingMs"`
	ToolMS          int64        `json:"toolMs"`
	ProviderWaitMS  int64        `json:"providerWaitMs"`
	Rounds          int          `json:"rounds"`
	Tools           int          `json:"tools"`
	Retries         int          `json:"retries"`
	Stages          []TraceStage `json:"stages,omitempty"`
}

const (
	maxTraceStages   = 400
	maxLiveTraces    = 200
	maxStoredTraces  = 300
	traceKeyPrefix   = "trace:"
	traceIndexKey    = "trace-index"
	traceLiveTimeout = time.Hour
)

type traceStore struct {
	mu   sync.Mutex
	live map[string]*RequestTrace
	// indexMu orders the stored index; it is separate so database writes
	// never hold up recording.
	indexMu sync.Mutex
}

func newTraceStore() *traceStore { return &traceStore{live: map[string]*RequestTrace{}} }

// AnnotateTrace records who and what a request is for.
func (s *Service) annotateTrace(requestID string, input ChatRequest) {
	if s == nil || s.traces == nil || requestID == "" {
		return
	}
	s.traces.mu.Lock()
	defer s.traces.mu.Unlock()
	trace := s.traces.open(requestID, s.cfg.Now())
	if validReasoningEffort(input.ReasoningEffort) {
		trace.ReasoningEffort = input.ReasoningEffort
	}
	trace.UserID, trace.ConversationID, trace.ProviderID, trace.Model, trace.Mode = input.UserID, input.ConversationID, input.ProviderID, input.Model, input.Mode
}

func (t *traceStore) open(requestID string, now time.Time) *RequestTrace {
	trace := t.live[requestID]
	if trace == nil {
		trace = &RequestTrace{RequestID: requestID, StartedAt: now.UTC(), Outcome: "running"}
		t.live[requestID] = trace
		// Drop traces of requests that never ended (a crash mid-request).
		if len(t.live) > maxLiveTraces {
			for id, other := range t.live {
				if now.Sub(other.StartedAt) > traceLiveTimeout {
					delete(t.live, id)
				}
			}
		}
	}
	return trace
}

func (s *Service) recordTrace(event TraceEvent) {
	if s == nil || s.traces == nil || event.RequestID == "" {
		return
	}
	s.traces.mu.Lock()
	trace := s.traces.open(event.RequestID, s.cfg.Now())
	if len(trace.Stages) < maxTraceStages {
		trace.Stages = append(trace.Stages, TraceStage{ContextProfile: event.ContextProfile, InitialSystemBytes: event.InitialSystemBytes, InitialHistoryBytes: event.InitialHistoryBytes, Stage: event.Stage, ElapsedMS: event.ElapsedMS, Detail: event.Detail, RequestBytes: event.RequestBytes, ToolSchemaBytes: event.ToolSchemaBytes})
	}
	if event.Detail != "" {
		trace.Detail = event.Detail
	}
	var finished *RequestTrace
	switch event.Stage {
	case "done":
		trace.Outcome = "success"
	case "failed":
		trace.Outcome = "failed"
	case "canceled":
		trace.Outcome = "canceled"
	}
	if trace.Outcome != "running" {
		summarizeTrace(trace)
		finished = trace
		delete(s.traces.live, event.RequestID)
	}
	s.traces.mu.Unlock()
	if finished != nil {
		s.storeTrace(*finished)
	}
}

// summarizeTrace works out where the time went from the stage sequence.
func summarizeTrace(trace *RequestTrace) {
	trace.ThinkingMS, trace.ToolMS, trace.ProviderWaitMS = 0, 0, 0
	trace.Rounds, trace.Tools, trace.Retries = 0, 0, 0
	var reasoningAt, toolAt, requestAt int64 = -1, -1, -1
	for _, stage := range trace.Stages {
		at := stage.ElapsedMS
		if at > trace.TotalMS {
			trace.TotalMS = at
		}
		closesThinking := map[string]bool{"first_delta": true, "tool_running": true, "tool_preparing": true, "provider_request": true, "completed": true, "done": true, "failed": true, "canceled": true, "error": true}[stage.Stage]
		if reasoningAt >= 0 && closesThinking {
			trace.ThinkingMS += at - reasoningAt
			reasoningAt = -1
		}
		if toolAt >= 0 && (stage.Stage == "provider_request" || stage.Stage == "tool_running" || stage.Stage == "completed" || stage.Stage == "done" || stage.Stage == "failed" || stage.Stage == "canceled" || stage.Stage == "error") {
			trace.ToolMS += at - toolAt
			toolAt = -1
		}
		switch stage.Stage {
		case "reasoning":
			if reasoningAt < 0 {
				reasoningAt = at
			}
		case "tool_execute":
			trace.Tools++
			if toolAt < 0 {
				toolAt = at
			}
		case "tool_running":
			toolAt = at
		case "provider_request":
			trace.Rounds++
			requestAt = at
		case "provider_first_byte":
			if requestAt >= 0 {
				trace.ProviderWaitMS += at - requestAt
				requestAt = -1
			}
		case "provider_cut_off", "provider_bad_turn", "provider_empty_turn", "provider_transport_retry", "provider_retry":
			trace.Retries++
		}
	}
}

func (s *Service) storeTrace(trace RequestTrace) {
	if !s.extensions() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.traces.indexMu.Lock()
	defer s.traces.indexMu.Unlock()
	if s.SetSetting(ctx, traceKeyPrefix+trace.RequestID, trace) != nil {
		return
	}
	index := []string{}
	_ = s.Setting(ctx, traceIndexKey, &index)
	index = append([]string{trace.RequestID}, index...)
	if len(index) > maxStoredTraces {
		for _, old := range index[maxStoredTraces:] {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_settings WHERE key=?`, traceKeyPrefix+old)
		}
		index = index[:maxStoredTraces]
	}
	_ = s.SetSetting(ctx, traceIndexKey, index)
}

// Traces lists recent requests, newest first, those still running included;
// query matches a request ID prefix (the short ID errors show).
func (s *Service) Traces(ctx context.Context, query string, limit int) []RequestTrace {
	if limit <= 0 || limit > maxStoredTraces {
		limit = 50
	}
	query = strings.ToLower(strings.TrimSpace(query))
	out := []RequestTrace{}
	if s.traces != nil {
		s.traces.mu.Lock()
		for _, trace := range s.traces.live {
			if query == "" || strings.HasPrefix(trace.RequestID, query) {
				copy := *trace
				summarizeTrace(&copy)
				copy.Stages = nil
				out = append(out, copy)
			}
		}
		s.traces.mu.Unlock()
	}
	index := []string{}
	_ = s.Setting(ctx, traceIndexKey, &index)
	for _, id := range index {
		if len(out) >= limit {
			break
		}
		if query != "" && !strings.HasPrefix(id, query) {
			continue
		}
		var trace RequestTrace
		if s.Setting(ctx, traceKeyPrefix+id, &trace) == nil && trace.RequestID != "" {
			trace.Stages = nil
			out = append(out, trace)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}

// Trace returns one request with all its stages.
func (s *Service) Trace(ctx context.Context, requestID string) (RequestTrace, error) {
	requestID = strings.TrimSpace(requestID)
	if s.traces != nil {
		s.traces.mu.Lock()
		if trace, ok := s.traces.live[requestID]; ok {
			copy := *trace
			copy.Stages = append([]TraceStage(nil), trace.Stages...)
			s.traces.mu.Unlock()
			summarizeTrace(&copy)
			return copy, nil
		}
		s.traces.mu.Unlock()
	}
	var trace RequestTrace
	if err := s.Setting(ctx, traceKeyPrefix+requestID, &trace); err != nil || trace.RequestID == "" {
		return RequestTrace{}, ErrNotFound
	}
	return trace, nil
}
