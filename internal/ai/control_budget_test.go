package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSmallWindowCanDiscoverAfterInitialTools(t *testing.T) {
	var turns, invoked atomic.Int32
	plan := chosenContextPlan("fixture-small", 8000)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Tools []any `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
			return
		}
		turn := turns.Add(1)
		defs, _ := json.Marshal(p.Tools)
		tokens := plan.toolTokens(p.Tools)
		t.Logf("round=%d definitions=%d tokens=%d max=%d", turn, len(p.Tools), tokens, plan.working/3)
		if tokens > plan.working/3 {
			t.Errorf("tool budget exceeded on round %d", turn)
		}
		w.Header().Set("Content-Type", "application/json")
		switch turn {
		case 1:
			if !strings.Contains(string(defs), "find_tools") {
				t.Error("missing discovery")
			}
			io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"one","type":"function","function":{"name":"find_tools","arguments":"{\"query\":\"site_logs\"}"}}]},"finish_reason":"tool_calls"}]}`)
		case 2:
			if !strings.Contains(string(defs), providerFunctionName("site_logs")) {
				t.Error("site_logs could not be loaded by exact name")
			}
			io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"two","type":"function","function":{"name":"site_logs","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`)
		default:
			io.WriteString(w, `{"choices":[{"message":{"content":"checked"},"finish_reason":"stop"}]}`)
		}
	}))
	defer mock.Close()
	s := NewService(streamTestDB(t), Config{ProviderID: "fixture", Model: "fixture-small", BaseURL: mock.URL, APIKey: "test", AllowHTTP: true, AllowPrivate: true})
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		items := []LocalTool{}
		for _, name := range []string{"list_hosts", "panel_overview", "host_query", "host_exec", "web_search", "web_fetch", "site_logs", "unused_tool"} {
			desc := strings.Repeat("description ", 100)
			if name == "site_logs" {
				desc = "access log"
			}
			items = append(items, LocalTool{Name: name, Description: desc, ReadOnly: true, Parameters: map[string]any{"type": "object"}, Run: func(context.Context, LocalCall) (any, error) { invoked.Add(1); return "observed", nil }})
		}
		return items
	})
	in := ChatRequest{UserID: "u", UserRole: "admin", ContextWindow: 8000, Messages: []ChatMessage{{Role: "user", Content: "查看站点响应"}}}
	catalogue := s.runTools(context.Background(), in, false)
	err := s.streamWithMCP(withContextPlan(context.Background(), plan), "u", in, mock.URL, "test", "fixture-small", "fixture", []map[string]string{{"role": "system", "content": "test"}, {"role": "user", "content": "查看站点响应"}}, catalogue, io.Discard, s.cfg.Now(), func(e error) error { return e })
	if err != nil || invoked.Load() != 1 || turns.Load() != 3 {
		t.Fatalf("invocations=%d turns=%d err=%v", invoked.Load(), turns.Load(), err)
	}
}

func BenchmarkExpiredCursor(b *testing.B) {
	r := &Run{evictedThrough: 1, last: 10001, changed: make(chan struct{})}
	for i := 2; i <= r.last; i++ {
		r.entries = append(r.entries, runFrame{seq: i})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if frames, _, _, _, expired := r.read(0); !expired || frames != nil {
			b.Fatal("unexpected tail")
		}
	}
}

func TestToolBudgetRotation(t *testing.T) {
	p := chosenContextPlan("small", 8000)
	items := []MCPTool{{Name: "first", Description: strings.Repeat("abcdef", 600)}, {Name: "second", Description: strings.Repeat("abc", 1100)}}
	loaded := initiallyLoaded(items)
	defs := []any{providerToolDefinition(items[0]), findToolsDefinition(nil), providerToolDefinition(items[1])}
	actual := fitNativeTools(p, defs, loaded, items[1:], nil)
	if len(actual) != 2 || p.toolTokens(actual) > p.working/3 || loaded["first"] || !loaded["second"] {
		t.Fatalf("rotation %d %v", len(actual), loaded)
	}
	first, rest := fitCompatibilityTools(p, items, nil, false, nil)
	if len(rest) == 0 || len(first)+len(rest) != 2 || estimateTokens(fallbackToolPrompt(first, rest, false)) > p.working/3 {
		t.Fatalf("fallback %v %d %d", p, len(first), len(rest))
	}
}

func TestControlBudgetPrioritizesCurrentTask(t *testing.T) {
	plan := chosenContextPlan("small", 8000)
	desc := strings.Repeat("说明 abc", 320)
	items := []MCPTool{{Name: "panel_module_map", Description: desc}, {Name: "zzz", Description: desc}}
	preferred := priorityTools(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "接管服务器平台"}}})
	loaded := initiallyLoaded(items)
	defs := fitNativeTools(plan, []any{providerToolDefinition(items[0]), providerToolDefinition(items[1]), findToolsDefinition(nil)}, loaded, nil, preferred)
	if !loaded["panel_module_map"] || len(defs) != 2 || plan.toolTokens(defs) > plan.working/3 {
		t.Fatalf("native %v %d", loaded, plan.toolTokens(defs))
	}
	reverse := []MCPTool{items[1], items[0]}
	init, _ := fitCompatibilityTools(plan, reverse, nil, false, preferred)
	if len(init) != 1 || init[0].Name != "panel_module_map" {
		t.Fatalf("remaining=%d", len(init))
	}
}
