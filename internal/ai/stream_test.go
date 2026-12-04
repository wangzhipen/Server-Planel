package ai

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

type flushCapture struct {
	bytes.Buffer
	flushes int
}

type eventWriter struct {
	mu     sync.Mutex
	buffer bytes.Buffer
	events chan string
}

type stagedBody struct {
	first   []byte
	release <-chan struct{}
	second  []byte
	stage   int
}

func (r *stagedBody) Read(p []byte) (int, error) {
	if r.stage == 0 {
		r.stage = 1
		n := copy(p, r.first)
		r.first = r.first[n:]
		if len(r.first) > 0 {
			r.stage = 0
		}
		return n, nil
	}
	if r.stage == 1 {
		<-r.release
		r.stage = 2
		n := copy(p, r.second)
		r.second = r.second[n:]
		if len(r.second) == 0 {
			return n, io.EOF
		}
		return n, nil
	}
	return 0, io.EOF
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func (w *eventWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buffer.Write(p)
	w.mu.Unlock()
	// events only wakes a waiting test, which reads String(); a full
	// channel already holds a wake-up, and blocking here would stall the
	// stream once the test stops reading.
	if w.events != nil {
		select {
		case w.events <- string(p):
		default:
		}
	}
	return len(p), nil
}

func (w *eventWriter) Flush() {}

func (w *eventWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buffer.String()
}

func (w *flushCapture) Flush() { w.flushes++ }

func streamedContent(output string) string {
	var content strings.Builder
	for _, line := range strings.Split(output, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event streamEvent
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event) == nil && event.Type == "delta" {
			content.WriteString(event.Content)
		}
	}
	return content.String()
}

func streamTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if err := ensureSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestStreamEmitsFlushableStageEvents(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		time.Sleep(20 * time.Millisecond)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n"))
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
	}))
	defer provider.Close()

	var traceMu sync.Mutex
	var trace []TraceEvent
	service := NewService(streamTestDB(t), Config{
		ProviderID: "test", BaseURL: provider.URL, Model: "gpt-test", APIKey: "secret",
		AllowHTTP: true, AllowPrivate: true, HTTPClient: provider.Client(),
		Context: func(context.Context, string, string, string, string) (string, error) { return "cpu=1", nil },
		Trace: func(_ context.Context, event TraceEvent) {
			traceMu.Lock()
			trace = append(trace, event)
			traceMu.Unlock()
		},
	})

	var output flushCapture
	err := service.Stream(WithRequestID(context.Background(), "req-ai-test"), "user-1", ChatRequest{
		ProviderID: "test", Model: "gpt-test", HostID: "host-1", ContextType: "dashboard", UserID: "user-1",
		Messages: []ChatMessage{{Role: "user", Content: "status?"}},
	}, &output)
	if err != nil {
		t.Fatal(err)
	}
	if output.flushes < 5 {
		t.Fatalf("expected incremental flushes, got %d", output.flushes)
	}
	var statuses []string
	for _, line := range strings.Split(output.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event streamEvent
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil {
			t.Fatal(err)
		}
		if event.Type == "status" {
			statuses = append(statuses, event.Status)
			if event.RequestID != "req-ai-test" {
				t.Fatalf("request id=%q", event.RequestID)
			}
		}
	}
	want := []string{"accepted", "provider_resolving", "collecting_context", "context_ready", "provider_request", "completed"}
	for _, expected := range want {
		found := false
		for _, actual := range statuses {
			if actual == expected {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing status %q in %v", expected, statuses)
		}
	}
	canonical := []string{"accepted", "context_prepare", "provider_connect", "provider_first_byte", "first_delta", "done"}
	last := -1
	for _, expected := range canonical {
		found := -1
		for index, actual := range statuses {
			if index > last && actual == expected {
				found = index
				break
			}
		}
		if found < 0 {
			t.Fatalf("canonical status %q missing or out of order in %v", expected, statuses)
		}
		last = found
	}
	if !strings.Contains(output.String(), "hello") {
		t.Fatalf("stream output=%q", output.String())
	}
	traceMu.Lock()
	defer traceMu.Unlock()
	if len(trace) < len(want) {
		t.Fatalf("trace events=%#v", trace)
	}
	seenTiming := map[string]bool{}
	for _, event := range trace {
		seenTiming[event.Stage] = true
	}
	for _, stage := range []string{"provider_ttfb", "provider_first_token"} {
		if !seenTiming[stage] {
			t.Fatalf("missing provider timing stage %q in %#v", stage, trace)
		}
	}
}

func TestStreamCancellationStopsProviderRequest(t *testing.T) {
	started := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer provider.Close()
	service := NewService(streamTestDB(t), Config{
		ProviderID: "test", BaseURL: provider.URL, Model: "gpt-test", APIKey: "secret",
		AllowHTTP: true, AllowPrivate: true, HTTPClient: provider.Client(),
	})
	ctx, cancel := context.WithCancel(context.Background())
	var output flushCapture
	done := make(chan error, 1)
	go func() {
		done <- service.Stream(ctx, "user-1", ChatRequest{ProviderID: "test", Model: "gpt-test", Messages: []ChatMessage{{Role: "user", Content: "wait"}}}, &output)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("provider request did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "canceled") {
			t.Fatalf("cancellation error=%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not stop after cancellation")
	}
}

func TestMCPStreamEmitsSSEDeltaBeforeProviderCompletes(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseProvider := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseProvider()
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body: io.NopCloser(&stagedBody{
				// Longer than a preface, which waits to see whether a tool follows.
				first:   []byte("data: {\"choices\":[{\"delta\":{\"content\":\"" + strings.Repeat("early-content ", 10) + "\"}}]}\n\n"),
				release: release,
				second:  []byte("data: [DONE]\n\n"),
			}),
			Request: request,
		}, nil
	})}
	service := NewService(streamTestDB(t), Config{
		ProviderID: "test", BaseURL: "https://192.0.2.1/v1/chat/completions", Model: "gpt-test", APIKey: "secret",
		AllowHTTP: false, AllowPrivate: false, HTTPClient: client,
	})
	service.SetMCPBridge(MCPBridge{
		Tools: func(context.Context) []MCPTool {
			return []MCPTool{{Name: "readonly", ReadOnly: true, Parameters: map[string]any{}}}
		},
		Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
			return map[string]any{}, nil
		},
	})
	writer := &eventWriter{events: make(chan string, 16)}
	done := make(chan error, 1)
	go func() {
		done <- service.Stream(context.Background(), "user-1", ChatRequest{
			ProviderID: "test", Model: "gpt-test", UserID: "user-1", HostID: "host-1",
			Messages: []ChatMessage{{Role: "user", Content: "status?"}},
		}, writer)
	}()
	// The provider holds the rest of its answer until released, so a buffered
	// stream never shows a delta however long this waits; the generous limits
	// only keep a slow CI runner from failing a working stream.
	deadline := time.After(10 * time.Second)
	for !strings.Contains(writer.String(), `"type":"delta"`) {
		select {
		case <-writer.events:
		case <-deadline:
			t.Fatalf("provider SSE delta was buffered until completion; output=%s", writer.String())
		}
	}
	releaseProvider()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("MCP stream did not complete")
	}
}

func TestStreamOffersToolsAndAnswersWithoutCallingThem(t *testing.T) {
	var payload map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ready"}}]}`))
	}))
	defer upstream.Close()
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	service.SetMCPBridge(MCPBridge{
		Tools: func(context.Context) []MCPTool {
			return []MCPTool{{Name: "linux.host.info", Description: "read host", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
		},
		Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
			t.Fatal("the model did not request a tool")
			return nil, nil
		},
	})
	var output strings.Builder
	if err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "请用一句话说明当前主机连接状态"}}}, &output); err != nil {
		t.Fatal(err)
	}
	if _, hasTools := payload["tools"]; !hasTools {
		t.Fatalf("the model must be offered tools so it can gather evidence: %#v", payload)
	}
	if !strings.Contains(output.String(), "ready") || !strings.Contains(output.String(), `"type":"delta"`) {
		t.Fatalf("answer missing: %q", output.String())
	}
}

type errorAfterBody struct {
	data string
	err  error
	sent bool
}

func (body *errorAfterBody) Read(value []byte) (int, error) {
	if !body.sent {
		body.sent = true
		return copy(value, body.data), nil
	}
	return 0, body.err
}

func (*errorAfterBody) Close() error { return nil }

func TestConsumeSSERejectsInterruptedProviderStreamAndPreservesDelta(t *testing.T) {
	var emitted strings.Builder
	var assistant strings.Builder
	err := consumeSSE(strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"partial answer\"}}]}\n\n"), &emitted, &assistant)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("stream without terminal marker error=%v", err)
	}
	if assistant.String() != "partial answer" || !strings.Contains(emitted.String(), "parti") || !strings.Contains(emitted.String(), "al answer") {
		t.Fatalf("partial response was lost: assistant=%q events=%q", assistant.String(), emitted.String())
	}
}

func TestStreamClassifiesProviderHTTPFailuresWithoutLeakingDetails(t *testing.T) {
	fastRetries(t)
	cases := []struct {
		name string
		code int
		want error
	}{
		{name: "authentication", code: http.StatusUnauthorized, want: ErrProviderAuth},
		{name: "rate limit", code: http.StatusTooManyRequests, want: ErrProviderRetryBudget},
		{name: "upstream failure", code: http.StatusBadGateway, want: ErrProviderRetryBudget},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.WriteHeader(test.code)
				_, _ = io.WriteString(writer, "{\"error\":\"provider-secret-detail\"}")
			}))
			defer upstream.Close()
			service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "sk-provider-secret", AllowHTTP: true, AllowPrivate: true, HTTPClient: upstream.Client()})
			var output strings.Builder
			err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", Messages: []ChatMessage{{Role: "user", Content: "hello"}}}, &output)
			if !errors.Is(err, test.want) {
				t.Fatalf("error=%v want %v", err, test.want)
			}
			if strings.Contains(err.Error(), "provider-secret") {
				t.Fatalf("provider detail leaked: %v", err)
			}
		})
	}
}

func TestStreamClassifiesProviderFirstByteTimeout(t *testing.T) {
	fastRetries(t)
	attempts := 0
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		attempts++
		<-request.Context().Done()
		return nil, request.Context().Err()
	}), Timeout: 30 * time.Millisecond}
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: "https://192.0.2.1/v1", Model: "test-model", APIKey: "key", AllowPrivate: true, HTTPClient: client})
	var output strings.Builder
	err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", Messages: []ChatMessage{{Role: "user", Content: "wait"}}}, &output)
	if !errors.Is(err, ErrProviderRetryBudget) || attempts > 1+maxProviderRetries || attempts <= providerRetriesPerRound {
		t.Fatalf("first-byte timeout error=%v", err)
	}
}

func TestStreamMapsMidResponseDisconnectToSafeFailure(t *testing.T) {
	const partial = "partial provider response"
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body: &errorAfterBody{
				data: "data: {\"choices\":[{\"delta\":{\"content\":\"" + partial + "\"}}]}\n\n",
				err:  errors.New("connection reset with private provider detail"),
			},
			Request: request,
		}, nil
	})}
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: "https://192.0.2.1/v1", Model: "test-model", APIKey: "sk-private-provider-key", AllowPrivate: true, HTTPClient: client})
	var output strings.Builder
	err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", Messages: []ChatMessage{{Role: "user", Content: "hello"}}}, &output)
	// A stream that keeps breaking off is asked again until the run gives up.
	if !errors.Is(err, ErrProviderRetryBudget) {
		t.Fatalf("disconnect error=%v", err)
	}
	if strings.Contains(err.Error(), "private provider detail") || strings.Contains(err.Error(), "sk-private-provider-key") {
		t.Fatalf("provider transport details leaked: %v", err)
	}
	if !strings.Contains(output.String(), "partial provider") || !strings.Contains(output.String(), " response") {
		t.Fatalf("incremental content disappeared before failure: %q", output.String())
	}
}

func TestStreamRetryWithSameRequestIDDoesNotDuplicateFailedUserTurn(t *testing.T) {
	providerCalls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		providerCalls++
		if providerCalls == 1 {
			writer.WriteHeader(http.StatusNotImplemented)
			_, _ = io.WriteString(writer, `{"error":"private provider detail"}`)
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()

	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true, HTTPClient: upstream.Client()})
	conversation, err := service.CreateConversation(context.Background(), "user-1", "retry fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	request := ChatRequest{RequestID: "retry-stable-id", ProviderID: "test", Model: "test-model", ConversationID: conversation.ID, Messages: []ChatMessage{{Role: "user", Content: "same question"}}}
	var first strings.Builder
	if err := service.Stream(context.Background(), "user-1", request, &first); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("first stream error=%v", err)
	}
	changedRequest := request
	changedRequest.Messages = []ChatMessage{{Role: "user", Content: "different question"}}
	var collision strings.Builder
	if err := service.Stream(context.Background(), "user-1", changedRequest, &collision); !errors.Is(err, ErrDuplicateRequest) {
		t.Fatalf("reused request ID with changed prompt error=%v", err)
	}
	if providerCalls != 1 {
		t.Fatalf("request ID collision reached provider: calls=%d", providerCalls)
	}
	var second strings.Builder
	if err := service.Stream(context.Background(), "user-1", request, &second); err != nil {
		t.Fatalf("retry stream error=%v", err)
	}
	messages, err := service.Messages(context.Background(), "user-1", conversation.ID, 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 || messages[0].Role != "user" || messages[1].Role != "assistant" {
		t.Fatalf("retry duplicated conversation messages: %#v", messages)
	}
	if providerCalls != 2 || streamedContent(second.String()) != "answer" {
		t.Fatalf("retry calls=%d output=%q", providerCalls, second.String())
	}
}

func TestStreamReplayWithSameRequestIDDoesNotRegenerateCompletedAnswer(t *testing.T) {
	providerCalls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		providerCalls++
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"cached answer\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()

	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true, HTTPClient: upstream.Client()})
	conversation, err := service.CreateConversation(context.Background(), "user-1", "replay fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	request := ChatRequest{RequestID: "replay-stable-id", ProviderID: "test", Model: "test-model", ConversationID: conversation.ID, Messages: []ChatMessage{{Role: "user", Content: "same question"}}}
	for attempt := 0; attempt < 2; attempt++ {
		var output strings.Builder
		if err := service.Stream(context.Background(), "user-1", request, &output); err != nil {
			t.Fatalf("attempt %d error=%v", attempt+1, err)
		}
		if streamedContent(output.String()) != "cached answer" {
			messages, _ := service.Messages(context.Background(), "user-1", conversation.ID, 20, 0)
			t.Fatalf("attempt %d did not return the completed response: providerCalls=%d messages=%#v content=%q", attempt+1, providerCalls, messages, streamedContent(output.String()))
		}
	}
	if providerCalls != 1 {
		t.Fatalf("completed request regenerated %d times", providerCalls)
	}
	messages, err := service.Messages(context.Background(), "user-1", conversation.ID, 20, 0)
	if err != nil || len(messages) != 2 {
		t.Fatalf("messages=%#v err=%v", messages, err)
	}
}

// An edited last question replaces its turn; an edit of an older question
// (no longer the last) leaves the conversation as it is and adds the turn.
func TestStreamEditedQuestionReplacesTheLastTurn(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true, HTTPClient: upstream.Client()})
	ctx := context.Background()
	conversation, err := service.CreateConversation(ctx, "user-1", "edit fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(requestID, question, replace string, history ...ChatMessage) {
		t.Helper()
		var output strings.Builder
		request := ChatRequest{RequestID: requestID, ProviderID: "test", Model: "test-model", ConversationID: conversation.ID, ReplaceQuestion: replace, Messages: append(history, ChatMessage{Role: "user", Content: question})}
		if err := service.Stream(ctx, "user-1", request, &output); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	questions := func() []string {
		messages, err := service.Messages(ctx, "user-1", conversation.ID, 20, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, message := range messages {
			if message.Role == "user" {
				out = append(out, message.Content)
			}
		}
		return out
	}
	ask("r1", "first", "")
	ask("r2", "secnd", "", ChatMessage{Role: "user", Content: "first"}, ChatMessage{Role: "assistant", Content: "answer"})
	ask("r3", "second", "secnd", ChatMessage{Role: "user", Content: "first"}, ChatMessage{Role: "assistant", Content: "answer"})
	if got := strings.Join(questions(), ","); got != "first,second" {
		t.Fatalf("after editing the last question: %s", got)
	}
	ask("r4", "third", "first", ChatMessage{Role: "user", Content: "first"}, ChatMessage{Role: "assistant", Content: "answer"})
	if got := strings.Join(questions(), ","); got != "first,second,third" {
		t.Fatalf("an older question must not be dropped: %s", got)
	}
}
