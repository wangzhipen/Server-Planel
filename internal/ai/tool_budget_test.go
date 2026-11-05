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

func budgetFixture() []MCPTool {
	out := []MCPTool{}
	for name := range everydayTools {
		out = append(out, MCPTool{Name: name, Description: strings.Repeat("description ", 80), Parameters: map[string]any{"type": "object"}, ReadOnly: true})
	}
	return append(out, MCPTool{Name: "security_scan", Description: "安全审查", ReadOnly: true, Parameters: map[string]any{"type": "object"}})
}
func TestBudgetPlainRequestKeepsCompactReachableCatalogue(t *testing.T) {
	tools := budgetFixture()
	initial, deferred := selectRequestTools(tools, ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "你好"}}})
	if len(initial) > 6 {
		t.Fatalf("plain request still sends %d schemas", len(initial))
	}
	seen := map[string]int{}
	for _, set := range [][]MCPTool{initial, deferred} {
		for _, tool := range set {
			seen[tool.Name]++
		}
	}
	for _, tool := range tools {
		if seen[tool.Name] != 1 {
			t.Fatal("tool disappeared or duplicated", tool.Name)
		}
	}
	if len(deferred) == 0 {
		t.Fatal("discovery was removed")
	}
	defs := []any{}
	for _, tool := range initial {
		defs = append(defs, providerToolDefinition(tool))
	}
	body, _ := json.Marshal(defs)
	if len(body) > 12*1024 {
		t.Fatal("schema budget exceeded", len(body))
	}
}
func TestBudgetPrefetchDeduplicatesPureReads(t *testing.T) {
	s := NewService(streamTestDB(t), Config{})
	var calls atomic.Int32
	tool := LocalTool{Name: "host_metrics", ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) { calls.Add(1); return "snapshot", nil }}
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{tool} })
	input := ChatRequest{UserID: "user-1", UserRole: "admin", HostID: "h1"}
	tools := s.localTools(context.Background(), input)
	results := s.prefetchReads(context.Background(), "user-1", input, []providerToolCall{{Name: "host_metrics", Arguments: map[string]any{"hostId": "h1"}}, {Name: "host_metrics", Arguments: map[string]any{"hostId": "h1"}}}, tools)
	if calls.Load() != 1 || len(results) != 2 || results[0].value != "snapshot" || results[1].value != "snapshot" {
		t.Fatalf("duplicate work calls=%d results=%v", calls.Load(), results)
	}
}
func TestBudgetPrefetchNeverRunsVerificationAheadOfMutation(t *testing.T) {
	s := NewService(streamTestDB(t), Config{})
	var calls atomic.Int32
	read := LocalTool{Name: "host_metrics", ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) { calls.Add(1); return "snapshot", nil }}
	write := LocalTool{Name: "config_edit", Run: func(context.Context, LocalCall) (any, error) {
		t.Fatal("write must not run in prefetch")
		return nil, nil
	}}
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{read, write} })
	input := ChatRequest{UserID: "user-1", UserRole: "admin", HostID: "h1"}
	results := s.prefetchReads(context.Background(), "user-1", input, []providerToolCall{{Name: "config_edit"}, {Name: "host_metrics"}, {Name: "host_metrics"}}, s.localTools(context.Background(), input))
	if calls.Load() != 0 || len(results) != 0 {
		t.Fatal("verification ran before the mutation boundary", calls.Load())
	}
}

func TestBudgetTaskToolsAreLoadedWithoutUnrelatedCapabilities(t *testing.T) {
	tools := budgetFixture()
	initial, deferred := selectRequestTools(tools, ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "读取 panel_overview，不读取文件、日志，不执行命令。"}}})
	names := map[string]bool{}
	for _, tool := range initial {
		names[tool.Name] = true
	}
	if !names["panel_overview"] || names["file_manage"] || names["config_read"] || names["host_service_logs"] {
		t.Fatal(names)
	}
	_, added := findToolsResult(deferred, map[string]bool{}, "config_edit")
	if len(added) != 1 || added[0].Name != "config_edit" {
		t.Fatal("deferred change is not discoverable", added)
	}
	initial, _ = selectRequestTools(tools, ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "检查配置文件"}, {Role: "assistant", Content: "ready"}, {Role: "user", Content: "继续"}}})
	found := false
	for _, tool := range initial {
		if tool.Name == "config_read" {
			found = true
		}
	}
	if !found {
		t.Fatal("follow-up lost the preceding task")
	}
}
func TestBudgetOversizeSchemaRemainsDiscoverableAndInputUnchanged(t *testing.T) {
	tools := []MCPTool{{Name: "huge_external", Description: strings.Repeat("x", 20000), Parameters: map[string]any{"type": "object"}}}
	initial, deferred := selectRequestTools(tools, ChatRequest{})
	if len(initial) != 0 || len(deferred) != 1 || len(tools[0].Description) != 20000 {
		t.Fatal("oversize tool was truncated or lost")
	}
	_, added := findToolsResult(deferred, map[string]bool{}, "huge_external")
	if len(added) != 1 {
		t.Fatal("lost tool")
	}
}
func TestBudgetPureReadDedupKeepsHostAndArgumentsDistinct(t *testing.T) {
	s := NewService(streamTestDB(t), Config{})
	var calls atomic.Int32
	read := LocalTool{Name: "host_metrics", ReadOnly: true, Run: func(_ context.Context, c LocalCall) (any, error) { calls.Add(1); return c.Arguments["hostId"], nil }}
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{read} })
	input := ChatRequest{UserID: "user-1", UserRole: "admin"}
	out := s.prefetchReads(context.Background(), "user-1", input, []providerToolCall{{Name: "host_metrics", Arguments: map[string]any{"hostId": "a"}}, {Name: "host_metrics", Arguments: map[string]any{"hostId": "b"}}}, s.localTools(context.Background(), input))
	if calls.Load() != 2 || out[0].value != "a" || out[1].value != "b" {
		t.Fatal("cross-host reuse", out)
	}
	memory := LocalTool{Name: "memory_save", ReadOnly: true, Run: read.Run}
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{read, memory} })
	out = s.prefetchReads(context.Background(), "user-1", input, []providerToolCall{{Name: "memory_save"}, {Name: "host_metrics"}, {Name: "host_metrics"}}, s.localTools(context.Background(), input))
	if len(out) != 0 {
		t.Fatal("memory write is not a pure read")
	}
}

func TestBudgetDeferredToolStillRequiresConfirmation(t *testing.T) {
	var rounds, executed int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rounds++
		var p map[string]any
		json.NewDecoder(r.Body).Decode(&p)
		w.Header().Set("Content-Type", "application/json")
		defs, _ := p["tools"].([]any)
		found := false
		for _, def := range defs {
			fn := def.(map[string]any)["function"].(map[string]any)
			if fn["name"] == providerFunctionName("config_edit") {
				found = true
			}
		}
		if rounds == 1 {
			if found {
				t.Error("unrelated edit schema preloaded")
			}
			io.WriteString(w, `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"find","type":"function","function":{"name":"find_tools","arguments":"{\"query\":\"config_edit\"}"}}]}}]}`)
			return
		}
		if !found {
			t.Error("discovered tool schema missing")
		}
		reply := map[string]any{"choices": []any{map[string]any{"finish_reason": "tool_calls", "message": map[string]any{"tool_calls": []any{map[string]any{"id": "change", "type": "function", "function": map[string]any{"name": providerFunctionName("config_edit"), "arguments": "{}"}}}}}}}
		json.NewEncoder(w).Encode(reply)
	}))
	defer upstream.Close()
	s := NewService(streamTestDB(t), Config{ProviderID: "test", Model: "test-model", BaseURL: upstream.URL, APIKey: "fixture", AllowHTTP: true, AllowPrivate: true, HTTPClient: upstream.Client()})
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "config_edit", Risk: "L2", Parameters: map[string]any{"type": "object"}, Run: func(context.Context, LocalCall) (any, error) { executed++; return "changed", nil }}}
	})
	s.SetMCPBridge(MCPBridge{Tools: func(context.Context) []MCPTool {
		all := budgetFixture()
		out := []MCPTool{}
		for _, tool := range all {
			if tool.Name != "config_edit" {
				out = append(out, tool)
			}
		}
		return out
	}})
	var output strings.Builder
	err := s.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", UserRole: "admin", HostID: "h1", Messages: []ChatMessage{{Role: "user", Content: "你好"}}}, &output)
	if err != nil || rounds != 2 || executed != 0 || !strings.Contains(output.String(), "confirmation_required") {
		t.Fatalf("discovery changed safety: err=%v rounds=%d executed=%d output=%s", err, rounds, executed, output.String())
	}
}
