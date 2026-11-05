package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLatencyGPT61ModeParameters(t *testing.T) {
	for _, model := range []string{"gpt-6.1-terra", "gpt-6.1-sol"} {
		for mode, effort := range map[string]string{ModeFast: "low", ModeStandard: "medium", ModeDeep: "high"} {
			p := map[string]any{"stream": true}
			applyChatPayload(p, model, mode)
			if p["reasoning_effort"] != effort || p["max_tokens"] != nil || p["max_completion_tokens"] == nil || p["temperature"] != nil {
				t.Fatalf("%s/%s: %#v", model, mode, p)
			}
		}
		p := map[string]any{}
		applySamplingPayload(p, model)
		if p["temperature"] != nil || p["max_tokens"] != nil || p["max_completion_tokens"] == nil {
			t.Fatal(p)
		}
	}
	if TraitsForModel("custom-gpt-compatible").Thinking != ThinkingNone {
		t.Fatal("unrelated alias changed")
	}
}

func TestLatencyCountsPrefetchAndRetriesOnce(t *testing.T) {
	trace := RequestTrace{Stages: []TraceStage{
		{Stage: "provider_request", ElapsedMS: 0}, {Stage: "provider_first_byte", ElapsedMS: 100},
		{Stage: "tool_running", ElapsedMS: 110}, {Stage: "tool_execute", ElapsedMS: 160}, {Stage: "tool_execute", ElapsedMS: 170},
		{Stage: "provider_request", ElapsedMS: 180}, {Stage: "provider_transport_retry", ElapsedMS: 190}, {Stage: "provider_first_byte", ElapsedMS: 300},
		{Stage: "tool_running", ElapsedMS: 310}, {Stage: "tool_execute", ElapsedMS: 320}, {Stage: "done", ElapsedMS: 330},
	}}
	for range 2 {
		summarizeTrace(&trace)
		if trace.ToolMS != 90 || trace.Tools != 3 || trace.Retries != 1 || trace.Rounds != 2 || trace.ProviderWaitMS != 220 {
			t.Fatalf("wrong intervals: %+v", trace)
		}
	}
}

type latencyRoundTripper func(*http.Request) (*http.Response, error)

func (f latencyRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestLatencyTransportRetriesAreTraced(t *testing.T) {
	service := NewService(streamTestDB(t), Config{})
	ctx := service.providerTraceContext(context.Background(), time.Now())
	calls := 0
	tr := retryTransport{attempts: 2, base: latencyRoundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return nil, io.EOF
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	})}
	seen := 0
	ctx = context.WithValue(ctx, providerRetryTraceKey{}, func() { seen++ })
	req, _ := http.NewRequestWithContext(ctx, "POST", "https://fixture.invalid", strings.NewReader("{}"))
	res, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if seen != 1 || calls != 2 {
		t.Fatalf("calls=%d trace=%d", calls, seen)
	}
}

func TestLatencyFinalRoundOmitsToolSchemas(t *testing.T) {
	SetToolRounds(2)
	t.Cleanup(func() { SetToolRounds(0) })
	rounds := 0
	schemaBytes := []int{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
			return
		}
		rounds++
		w.Header().Set("Content-Type", "application/json")
		if rounds == 1 {
			if p["tools"] == nil {
				t.Error("initial tools missing")
			}
			io.WriteString(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"fixture_read","arguments":"{}"}}]}}]}`)
			return
		}
		if p["tools"] != nil || p["tool_choice"] != nil {
			t.Error("final round still sends disabled schemas")
		}
		io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"verified"}}]}`)
	}))
	defer upstream.Close()
	s := NewService(streamTestDB(t), Config{ProviderID: "test", Model: "gpt-6.1-terra", BaseURL: upstream.URL, APIKey: "fixture", AllowHTTP: true, AllowPrivate: true, Trace: func(_ context.Context, e TraceEvent) {
		if e.Stage == "provider_payload" {
			schemaBytes = append(schemaBytes, e.ToolSchemaBytes)
		}
	}})
	s.SetMCPBridge(MCPBridge{Tools: func(context.Context) []MCPTool {
		return []MCPTool{{Name: "fixture_read", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
	}, Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
		return map[string]any{"ok": true}, nil
	}})
	var output strings.Builder
	if err := s.Stream(context.Background(), "user-1", ChatRequest{RequestID: "latency-fixture", ProviderID: "test", Model: "gpt-6.1-terra", Headless: true, HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "read and answer"}}}, &output); err != nil {
		t.Fatal(err)
	}
	if rounds != 2 || !strings.Contains(output.String(), "verified") {
		t.Fatalf("rounds=%d output=%s", rounds, output.String())
	}
	if len(schemaBytes) != 2 || schemaBytes[0] == 0 || schemaBytes[1] != 0 {
		t.Fatalf("schema bytes=%v", schemaBytes)
	}
}

func TestLatencyConnectionStagesAndPayloadPrivacy(t *testing.T) {
	stages := map[string]int{}
	s := NewService(streamTestDB(t), Config{Trace: func(_ context.Context, e TraceEvent) {
		stages[e.Stage]++
		if strings.Contains(e.Detail, "secret") {
			t.Error("payload leaked")
		}
	}})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer server.Close()
	client := NewProviderHTTPClient(time.Second)
	for range 2 {
		req, _ := http.NewRequestWithContext(s.providerTraceContext(context.Background(), time.Now()), "GET", server.URL, nil)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
	}
	for _, stage := range []string{"provider_pool_wait", "provider_connection_ready", "provider_connection_reused", "provider_request_sent", "provider_ttfb"} {
		if stages[stage] == 0 {
			t.Errorf("missing %s", stage)
		}
	}
}
