package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMain keeps provider waits short: a provider that never recovers would
// otherwise hold a test for the whole retry and pause schedule.
func TestMain(m *testing.M) {
	retryDelays = []time.Duration{time.Millisecond}
	providerPauseSchedule = []time.Duration{time.Millisecond}
	transportRetryStep = time.Millisecond
	os.Exit(m.Run())
}

func TestClassifyStreamError(t *testing.T) {
	for _, tc := range []struct {
		value any
		kind  string
	}{
		{map[string]any{"type": "overloaded_error", "message": "Overloaded"}, "transient"},
		{map[string]any{"code": "rate_limit_exceeded", "message": "slow down"}, "transient"},
		{map[string]any{"type": "insufficient_quota", "message": "You exceeded your current quota"}, "quota"},
		{map[string]any{"code": "invalid_api_key"}, "auth"},
		{map[string]any{"code": "context_length_exceeded", "message": "maximum context length is 128000 tokens"}, "context"},
		{map[string]any{"type": "invalid_request_error", "message": "unknown parameter"}, "invalid"},
		{"upstream connect error", "transient"},
		{"服务繁忙，请稍后再试", "transient"},
	} {
		if got := classifyStreamError(tc.value); got.kind != tc.kind {
			t.Errorf("%v: kind %q, want %q", tc.value, got.kind, tc.kind)
		}
	}
	failure := classifyStreamError(map[string]any{"type": "insufficient_quota"})
	if !errors.Is(failure, ErrProviderStream) || !errors.Is(failure.public(), ErrProviderQuota) {
		t.Fatal("stream error does not map to its public error")
	}
}

func hostTurn(t *testing.T, service *Service, history ...ChatMessage) (string, error) {
	t.Helper()
	if len(history) == 0 {
		history = []ChatMessage{{Role: "user", Content: "检查主机"}}
	}
	var out flushCapture
	err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: history}, &out)
	return out.String(), err
}

// An error event in the middle of a tool turn (the provider overloaded) is
// asked again instead of ending the run.
func TestStreamErrorEventIsRetried(t *testing.T) {
	calls, ran := 0, 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		switch calls {
		case 1:
			_, _ = io.WriteString(w, "data: {\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n")
		case 2:
			_, _ = io.WriteString(w, hostToolStream("tool_calls", `"{\"hostId\":\"host-1\"}"`))
		default:
			_, _ = io.WriteString(w, answerStream("all good"))
		}
	}))
	defer upstream.Close()
	out, err := hostTurn(t, cutOffTestService(t, upstream.URL, func() { ran++ }))
	if err != nil || calls != 3 || ran != 1 || !strings.Contains(out, "all good") {
		t.Fatalf("err=%v calls=%d ran=%d", err, calls, ran)
	}
}

// An error event that asking again cannot fix ends the run at once.
func TestStreamQuotaEventEndsRun(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"error\":{\"type\":\"insufficient_quota\",\"message\":\"secret account detail\"}}\n\n")
	}))
	defer upstream.Close()
	_, err := hostTurn(t, cutOffTestService(t, upstream.URL, nil))
	if !errors.Is(err, ErrProviderQuota) || calls != 1 || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

// Hiccups spread over a long run never add up to its end: each round has
// its own retries. Before AG1 the whole run had three.
func TestHiccupsAcrossManyRoundsDoNotEndRun(t *testing.T) {
	calls, ran := 0, 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		// Every round first fails once, then answers.
		if calls%2 == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if calls < 20 {
			// Each recovered round investigates a different host. Retrying
			// a connection must not disable detection of repeated evidence.
			_, _ = io.WriteString(w, hostToolStream("tool_calls", `"{\"hostId\":\"host-`+strconv.Itoa(calls/2)+`\"}"`))
			return
		}
		_, _ = io.WriteString(w, answerStream("finished"))
	}))
	defer upstream.Close()
	out, err := hostTurn(t, cutOffTestService(t, upstream.URL, func() { ran++ }))
	if err != nil || ran < 9 || !strings.Contains(out, "finished") {
		t.Fatalf("err=%v calls=%d ran=%d", err, calls, ran)
	}
}

// A request refused for its size is made smaller and sent again.
func TestContextTooLongShrinksAndRetries(t *testing.T) {
	calls := 0
	var sizes []int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		sizes = append(sizes, len(body))
		if calls == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"context_length_exceeded","message":"This model's maximum context length is 8192 tokens"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, answerStream("short enough"))
	}))
	defer upstream.Close()
	history := []ChatMessage{}
	for i := 0; i < 12; i++ {
		history = append(history, ChatMessage{Role: "user", Content: strings.Repeat("旧问题 ", 200)}, ChatMessage{Role: "assistant", Content: strings.Repeat("旧回答 ", 200)})
	}
	history = append(history, ChatMessage{Role: "user", Content: "检查主机"})
	out, err := hostTurn(t, cutOffTestService(t, upstream.URL, nil), history...)
	if err != nil || calls != 2 || sizes[1] >= sizes[0] || !strings.Contains(out, "short enough") {
		t.Fatalf("err=%v calls=%d sizes=%v", err, calls, sizes)
	}
}

// "Retry now" ends a pause before its time.
func TestRetryNowEndsPause(t *testing.T) {
	saved := providerPauseSchedule
	providerPauseSchedule = []time.Duration{time.Hour}
	t.Cleanup(func() { providerPauseSchedule = saved })
	service := NewService(streamTestDB(t), Config{})
	ctx := withProviderRetryBudget(WithRequestID(context.Background(), "run-pause-1"))
	done := make(chan error, 1)
	out := &lockedWriter{}
	go func() {
		state := providerPauseState{}
		done <- service.pauseForProvider(ctx, out, time.Now(), &state, "stream")
	}()
	deadline := time.Now().Add(2 * time.Second)
	var value any
	for {
		var ok bool
		if value, ok = providerPauses.Load("run-pause-1"); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pause never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	value.(chan struct{}) <- struct{}{}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("retry now did not end the pause")
	}
	if !strings.Contains(out.String(), `"status":"provider_paused"`) || !strings.Contains(out.String(), `"runId":"run-pause-1"`) {
		t.Fatalf("pause not announced: %s", out.String())
	}
}

// A pause past the run's total wait ends it.
func TestPauseLimitEndsRun(t *testing.T) {
	saved := providerPauseLimit
	providerPauseLimit = 0
	t.Cleanup(func() { providerPauseLimit = saved })
	service := NewService(streamTestDB(t), Config{})
	state := providerPauseState{}
	err := service.pauseForProvider(withProviderRetryBudget(context.Background()), io.Discard, time.Now(), &state, "stream")
	if !errors.Is(err, ErrProviderRetryBudget) {
		t.Fatalf("err=%v", err)
	}
}

// From the second pause the backup model, if one is set, carries the run on.
func TestBackupTakesOverAtSecondPause(t *testing.T) {
	var mu sync.Mutex
	var models []string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(r.Header.Get("Authorization"), "main-key") {
			models = append(models, "main")
			http.Error(w, "upstream down", http.StatusBadGateway)
			return
		}
		models = append(models, "backup")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, answerStream("from backup"))
	}))
	defer provider.Close()
	db := streamTestDB(t)
	service := NewService(db, Config{ProviderID: "main", BaseURL: provider.URL, Model: "main-model", APIKey: "main-key", AllowHTTP: true, AllowPrivate: true, HTTPClient: provider.Client()})
	service.SetMCPBridge(MCPBridge{
		Tools: func(context.Context) []MCPTool {
			return []MCPTool{{Name: "linux.host.info", Description: "read host", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
		},
		Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
			return map[string]any{"ok": true}, nil
		},
	})
	box, _ := NewSecretBox(testKey())
	store := NewProviderStoreWithPolicy(db, box, true, true)
	backup, err := store.Save(context.Background(), "", ProviderInput{Name: "backup", Kind: "openai", BaseURL: provider.URL, Model: "backup-model", APIKey: "backup-key"})
	if err != nil {
		t.Fatal(err)
	}
	service.SetProviderStore(store)
	if _, err := service.SetFallback(context.Background(), Fallback{ProviderID: backup.ID}); err != nil {
		t.Fatal(err)
	}
	var out flushCapture
	err = service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "main", Model: "main-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查主机"}}}, &out)
	if err != nil || !strings.Contains(out.String(), "from backup") || !strings.Contains(out.String(), `"status":"provider_paused"`) || models[len(models)-1] != "backup" {
		t.Fatalf("err=%v models=%v out=%s", err, models, out.String())
	}
	if strings.Contains(out.String(), "backup-key") || strings.Contains(out.String(), "main-key") {
		t.Fatal("keys leaked")
	}
}

type lockedWriter struct {
	mu sync.Mutex
	b  strings.Builder
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *lockedWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}
