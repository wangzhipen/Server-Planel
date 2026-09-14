package ai

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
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

func (w *flushCapture) Flush() { w.flushes++ }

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
