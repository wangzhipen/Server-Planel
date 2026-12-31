package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func scriptedTurn(t *testing.T, turn func(int, map[string]any) []providerToolCall) (*Service, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		n := int(requests.Add(1))
		w.Header().Set("Content-Type", "application/json")
		message := map[string]any{"role": "assistant", "content": "host status checked"}
		finish := "stop"
		if calls := turn(n, payload); len(calls) > 0 {
			raw := make([]any, 0, len(calls))
			for i, call := range calls {
				name := call.Name
				if name != todoToolName && name != findToolsName && name != contextNoteToolName {
					name = providerFunctionName(name)
				}
				args, _ := json.Marshal(call.Arguments)
				if call.Arguments == nil {
					args = []byte("{}")
				}
				raw = append(raw, map[string]any{"id": fmt.Sprintf("call-%d-%d", n, i), "type": "function", "function": map[string]any{"name": name, "arguments": string(args)}})
			}
			message = map[string]any{"role": "assistant", "tool_calls": raw}
			finish = "tool_calls"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": message, "finish_reason": finish}}})
	}))
	t.Cleanup(upstream.Close)
	return cutOffTestService(t, upstream.URL, nil), &requests
}

func runScriptedTurn(t *testing.T, s *Service) string {
	t.Helper()
	var output strings.Builder
	err := s.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查这台服务器状态"}}}, &output)
	if err != nil {
		t.Fatal(err)
	}
	return output.String()
}

func TestToolBatchEmitsOneCardPerRealRead(t *testing.T) {
	for _, name := range []string{"linux.host.info", "host_diagnose", "code_read"} {
		t.Run(name, func(t *testing.T) {
			s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
				if n == 1 {
					read := providerToolCall{Name: name, Arguments: map[string]any{"hostId": "host-1"}}
					return []providerToolCall{read, read}
				}
				seen := map[string]bool{}
				for _, raw := range payload["messages"].([]any) {
					msg := raw.(map[string]any)
					if msg["role"] == "tool" {
						seen[msg["tool_call_id"].(string)] = strings.Contains(msg["content"].(string), "result-1")
					}
				}
				if !seen["call-1-0"] || !seen["call-1-1"] {
					t.Errorf("both provider IDs need one consistent reply: %v", seen)
				}
				return nil
			})
			var reads atomic.Int32
			read := func() (any, error) { return fmt.Sprintf("result-%d", reads.Add(1)), nil }
			if name == "linux.host.info" {
				s.mcp.Invoke = func(context.Context, string, string, string, string, map[string]any) (any, error) { return read() }
			} else {
				s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
					return []LocalTool{{Name: name, ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) { return read() }}}
				})
			}
			out := runScriptedTurn(t, s)
			cards := strings.Count(out, `"type":"tool_result"`)
			t.Logf("reads=%d cards=%d", reads.Load(), cards)
			if reads.Load() != 1 || cards != 1 || strings.Count(out, `"status":"tool_execute"`) != 1 {
				t.Error("duplicate execution or duplicate trace/card")
			}
		})
	}
}

func TestOpenChecklistDoesNotKeepRepeatingFailedRead(t *testing.T) {
	s, requests := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
		if n == 1 {
			return []providerToolCall{{Name: todoToolName, Arguments: map[string]any{"items": []any{map[string]any{"title": "检查", "status": "in_progress"}}}}}
		}
		if n > 10 || payload["tools"] == nil {
			return nil
		}
		return []providerToolCall{{Name: "linux.host.info"}}
	})
	var reads atomic.Int32
	s.mcp.Invoke = func(context.Context, string, string, string, string, map[string]any) (any, error) {
		reads.Add(1)
		return nil, errors.New("unavailable")
	}
	out := runScriptedTurn(t, s)
	if reads.Load() != 2 || requests.Load() > 5 || !strings.Contains(out, "host status checked") {
		t.Fatalf("reads=%d requests=%d", reads.Load(), requests.Load())
	}
}

// Count calls at the upstream and MCP boundaries, not progress events. Each
// response uses a new call id as a real model does when it repeats a request.
func TestRepeatedMCPHostStatusConverges(t *testing.T) {
	SetToolRounds(8)
	t.Cleanup(func() { SetToolRounds(0) })
	var requests, reads atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if payload["tools"] == nil || n > 8 {
			io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"host status checked"}}]}`)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"r%d","type":"function","function":{"name":%q,"arguments":"{}"}}]}}]}`, n, providerFunctionName("linux.host.info"))
	}))
	defer upstream.Close()
	service := cutOffTestService(t, upstream.URL, func() { reads.Add(1) })
	var out strings.Builder
	err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查这台服务器状态"}}}, &out)
	t.Logf("upstream=%d mcp=%d", requests.Load(), reads.Load())
	if err != nil || reads.Load() < 1 || reads.Load() > 2 || requests.Load() > 4 || !strings.Contains(out.String(), "host status checked") || strings.Contains(out.String(), "rounds_exhausted") {
		t.Fatalf("repeated read did not converge: err=%v", err)
	}
}

func TestToolProgressObservations(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result func(n int) any
		limit  int
	}{
		{"host_diagnose", func(n int) any { return map[string]any{"report": fmt.Sprintf("uptime %d, cpu %d", n, n)} }, 3},
		{"agent_task", func(n int) any {
			return map[string]any{"tokens": n, "tokenBudgetEach": 100-n, "agents": []AgentResult{{ID: fmt.Sprint(n), Status: "done", Answer: "same finding", Tokens: int64(n), ElapsedMS: int64(n)}}}
		}, 2},
		{"task_fanout", func(n int) any {
			return map[string]any{"tokens": n, "tokenBudgetEach": 100-n, "hosts": []FanoutResult{{HostID: "h", Status: "ok", Summary: "healthy", Tokens: int64(n), ElapsedMS: int64(n)}}}
		}, 2},
		{"agent_task", func(n int) any {
			return map[string]any{"agents": []AgentResult{{ID: fmt.Sprint(n), Answer: fmt.Sprintf("changes %d", n)}}}
		}, 8},
		{"task_fanout", func(n int) any {
			return map[string]any{"hosts": []FanoutResult{{HostID: "h", Status: "issues", Changes: []FanoutProposal{{Tool: "fix", Arguments: map[string]any{"id": n}}}}}}
		}, 8},
		{"host_metrics", func(n int) any { return map[string]any{"cpu": n} }, 3},
		{"panel_overview", func(n int) any { return map[string]any{"generatedAt": n, "hostCount": 2} }, 3},
		{"host_docker", func(n int) any { return map[string]any{"containers": []string{fmt.Sprintf("Up %d seconds", n)}} }, 3},
		{"host_query", func(n int) any {
			return map[string]any{"area": "services", "action": "status", "output": fmt.Sprintf("running for %d seconds", n)}
		}, 3},
		{"ws_open", func(n int) any {
			return map[string]any{"workspace": Workspace{ID: "shop", UsedAt: fmt.Sprint(n)}}
		}, 2},
		{"ws_summary", func(n int) any {
			return map[string]any{"workspace": Workspace{ID: "shop", UsedAt: fmt.Sprint(n)}, "tree": "main.go"}
		}, 2},
		{"host_exec", func(n int) any { return map[string]any{"exitCode": 0, "output": "nginx active", "durationMs": n} }, 2},
		{"run_command", func(n int) any { return map[string]any{"exitCode": 1, "output": "missing dependency", "seconds": n} }, 2},
		{"run_test", func(n int) any {
			return map[string]any{"exitCode": 1, "output": fmt.Sprintf("failures %d", 9-n), "seconds": n}
		}, 8},
		{"host_job_status", func(n int) any {
			return map[string]any{"jobId": "j", "status": "running", "output": "waiting", "elapsedSeconds": n}
		}, 3},
		{"host_job_status", func(n int) any {
			return map[string]any{"jobId": "j", "status": "running", "output": fmt.Sprintf("step %d", n), "elapsedSeconds": n}
		}, 8},
		{"term_read", func(n int) any { return map[string]any{"output": ""} }, 3},
		{"browser_wait", func(n int) any { return map[string]any{"waiting": true} }, 3},
		{"code_read", func(n int) any { return map[string]any{"file": fmt.Sprintf("version %d", n)} }, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
				if n > 8 || payload["tools"] == nil {
					return nil
				}
				call := providerToolCall{Name: tc.name}
				if tc.name == "host_exec" || tc.name == "run_command" {
					call.Arguments = map[string]any{"command": "check", "reason": fmt.Sprintf("attempt %d", n)}
				}
				if tc.name == "host_job_status" {
					call.Arguments = map[string]any{"jobId": "j", "waitSeconds": n * 5}
				}
				if tc.name == "host_query" {
					call.Arguments = map[string]any{"area": "services", "action": "status", "name": "nginx"}
				}
				return []providerToolCall{call}
			})
			var calls atomic.Int32
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
				return []LocalTool{{Name: tc.name, ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) { return tc.result(int(calls.Add(1))), nil }}}
			})
			out := runScriptedTurn(t, s)
			if got := int(calls.Load()); got != tc.limit || !strings.Contains(out, "host status checked") {
				t.Errorf("got %d executions, want %d", got, tc.limit)
			}
		})
	}
}

func TestDelegationProgressKeepsRealReceipts(t *testing.T) {
	row := map[string]any{"id": "a123", "elapsedMs": 45, "tokens": 20, "answer": "unchanged", "worktree": map[string]any{"workspaceId":"ws1"}}
	obj := map[string]any{"agents": []any{row}, "tokens": 20, "tokenBudgetEach": 450}
	before, _ := marshalPlain(obj)
	seen := progressEvidence(providerToolCall{Name: agentToolName}, nil, obj, before)
	after, _ := marshalPlain(obj)
	if string(before) != string(after) || strings.Contains(string(seen), "a123") || !strings.Contains(string(seen), "ws1") {
		t.Fatalf("receipt mutated or evidence incorrect: %s, %s", after, seen)
	}
}

func TestToolProgressReopeningSameFolderAndReading(t *testing.T) {
	s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
		if n > 6 || payload["tools"] == nil {
			return nil
		}
		return []providerToolCall{{Name: "ws_open", Arguments: map[string]any{"root": "/srv/shop"}}, {Name: "code_read", Arguments: map[string]any{"path": "main.go"}}}
	})
	var opened, read atomic.Int32
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{
			{Name: "ws_open", ReadOnly: true, Run: func(ctx context.Context, c LocalCall) (any, error) {
				return map[string]any{"workspace": Workspace{ID: "shop", UserID: c.UserID, HostID: c.HostID, UsedAt: fmt.Sprint(opened.Add(1))}}, nil
			}},
			{Name: "code_read", ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) {
				read.Add(1)
				return "same file", nil
			}},
		}
	})
	out := runScriptedTurn(t, s)
	if opened.Load() != 2 || read.Load() != 2 || !strings.Contains(out, "host status checked") {
		t.Fatalf("repeated opens=%d reads=%d", opened.Load(), read.Load())
	}
}

func TestAlternatingReadsStopAndMutationInvalidates(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sequence []string
		want     int
	}{
		{"cycle", []string{"code_read", "code_grep", "code_read", "code_grep", "code_read", "code_grep"}, 4},
		{"edit and verify", []string{"code_read", "code_read", "project_write", "code_read", "code_read"}, 5},
		{"switch and verify", []string{"code_read", "code_read", "ws_open", "code_read", "code_read"}, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
				if n > len(tc.sequence) || payload["tools"] == nil {
					return nil
				}
				return []providerToolCall{{Name: tc.sequence[n-1]}}
			})
			var calls atomic.Int32
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
				var tools []LocalTool
				for _, name := range []string{"code_read", "code_grep", "ws_open", "project_write"} {
					tools = append(tools, LocalTool{Name: name, ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) { calls.Add(1); return "ok", nil }})
				}
				return tools
			})
			out := runScriptedTurn(t, s)
			if int(calls.Load()) != tc.want || !strings.Contains(out, "host status checked") {
				t.Errorf("got %d executions, want %d", calls.Load(), tc.want)
			}
		})
	}
}

func TestToolLoopRetriesKeepExecutedEvidence(t *testing.T) {
	var requests, reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if n%2 == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if n <= 6 {
			io.WriteString(w, hostToolStream("tool_calls", "\"{}\""))
			return
		}
		io.WriteString(w, answerStream("finished"))
	}))
	defer server.Close()
	out, err := hostTurn(t, cutOffTestService(t, server.URL, func() { reads.Add(1) }))
	if err != nil || reads.Load() != 2 || requests.Load() != 8 || !strings.Contains(out, "finished") {
		t.Fatalf("err=%v requests=%d reads=%d", err, requests.Load(), reads.Load())
	}
}

func TestInterjectionRequestsFreshObservation(t *testing.T) {
	_, out := interjectRun(t, func(n int, body string, w http.ResponseWriter, r *http.Request, s *Service) {
		if n == 2 {
			if _, err := s.Interject("user-1", "run-ij", "请刷新一次", false, ""); err != nil {
				t.Error(err)
			}
		}
		if n <= 3 {
			io.WriteString(w, hostToolStream("tool_calls", "\"{}\""))
			return
		}
		io.WriteString(w, answerStream("finished"))
	})
	if strings.Count(out, "\"status\":\"tool_execute\"") != 3 || !strings.Contains(out, "finished") {
		t.Fatal("interjection did not refresh evidence")
	}
}

func TestFindToolsCanSeeAlreadyOfferedTools(t *testing.T) {
	s, requests := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
		if n > 1 {
			var seen bool
			for _, raw := range payload["messages"].([]any) {
				m := raw.(map[string]any)
				if m["role"] == "tool" && strings.Contains(m["content"].(string), providerFunctionName("host_diagnose")) {
					seen = true
				}
			}
			if !seen {
				t.Error("find_tools did not identify the available diagnostic tool")
			}
			copies := 0
			if defs, ok := payload["tools"].([]any); ok {
				for _, raw := range defs {
					if raw.(map[string]any)["function"].(map[string]any)["name"] == providerFunctionName("host_diagnose") {
						copies++
					}
				}
				if copies != 1 {
					t.Errorf("got %d copies of one schema", copies)
				}
			}
		}
		if n > 6 || payload["tools"] == nil {
			return nil
		}
		return []providerToolCall{{Name: findToolsName, Arguments: map[string]any{"query": "host_diagnose"}}}
	})
	s.mcp.Tools = func(context.Context) []MCPTool { return budgetFixture() }
	out := runScriptedTurn(t, s)
	if requests.Load() > 4 || strings.Contains(out, "\"status\":\"tool_execute\"") {
		t.Fatalf("discovery loop requests=%d", requests.Load())
	}
}

func TestDiscoveryPrefersExactToolName(t *testing.T) {
	var tools []MCPTool
	for i := 0; i < 16; i++ {
		tools = append(tools, MCPTool{Name: fmt.Sprintf("similar_%d", i), Description: "see code_read"})
	}
	tools = append(tools, MCPTool{Name: "code_read"})
	for _, query := range []string{"code_read", providerFunctionName("code_read")} {
		matches := matchTools(tools, query)
		if len(matches) != 1 || matches[0].Name != "code_read" {
			t.Errorf("query %s missed its exact target (%d matches)", query, len(matches))
		}
	}
}

func TestFallbackDiscoveryAndLoop(t *testing.T) {
	var requests, reads atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []ChatMessage
			Tools    any
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		n := requests.Add(1)
		if payload.Tools != nil {
			t.Error("compatibility mode sent native schemas")
		}
		content := "summarized"
		switch n {
		case 1:
			prompt := payload.Messages[0].Content
			if strings.Contains(prompt, "confirm=true") || strings.Contains(prompt, "- extra_lookup ") || !strings.Contains(prompt, "find_tools") || !strings.Contains(prompt, "- host_diagnose ") {
				t.Error("fallback tool prompt includes unrelated schemas, lacks discovery, or asks the model for confirmation")
			}
			content = "{\"tool\":\"find_tools\",\"arguments\":{\"query\":\"extra_lookup\"}}"
		case 2, 3, 4:
			var found bool
			for _, msg := range payload.Messages {
				if strings.Contains(msg.Content, "- extra_lookup ") && strings.Contains(msg.Content, "lookup_schema") {
					found = true
				}
			}
			if !found {
				t.Error("missing discovered schema")
			}
			content = "{\"tool\":\"extra_lookup\",\"arguments\":{}}"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
	}))
	defer upstream.Close()
	s := cutOffTestService(t, upstream.URL, func() { reads.Add(1) })
	var lists atomic.Int32
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "host_diagnose", ReadOnly: true}}
	})
	s.mcp.Tools = func(context.Context) []MCPTool {
		if requests.Load() == 0 {
			t.Error("fallback probed the host before a missing tool was requested")
		}
		lists.Add(1)
		return []MCPTool{{Name: "extra_lookup", Description: "lookup_schema", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
	}
	if err := s.SaveProviderCapability(context.Background(), CapabilityReport{Provider: "test", Model: "test-model", Chat: true, Tools: false}); err != nil {
		t.Fatal(err)
	}
	out := runScriptedTurn(t, s)
	if requests.Load() != 5 || reads.Load() != 2 || lists.Load() != 1 || !strings.Contains(out, "summarized") {
		t.Fatalf("requests=%d executions=%d", requests.Load(), reads.Load())
	}
}

func TestApprovalStopsEarlyVerification(t *testing.T) {
	s, requests := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
		if n == 1 {
			return []providerToolCall{{Name: "config_edit"}, {Name: "code_read"}, {Name: "code_read"}}
		}
		return nil
	})
	var changes, checks atomic.Int32
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{
			{Name: "config_edit", Risk: "L2", Run: func(context.Context, LocalCall) (any, error) { changes.Add(1); return "changed", nil }},
			{Name: "code_read", ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) { checks.Add(1); return "stale", nil }},
		}
	})
	out := runScriptedTurn(t, s)
	if changes.Load() != 0 || checks.Load() != 0 || requests.Load() != 1 || !strings.Contains(out, "confirmation_required") {
		t.Fatalf("changes=%d checks=%d pending=%v", changes.Load(), checks.Load(), strings.Contains(out, "confirmation_required"))
	}
}

func TestOpenedWorkspaceIsUsedByFollowingReads(t *testing.T) {
	s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
		if n == 1 {
			return []providerToolCall{{Name: "ws_open"}, {Name: "code_read"}}
		}
		if n == 2 {
			return []providerToolCall{{Name: "code_grep"}, {Name: "code_read", Arguments: map[string]any{"workspaceId": "explicit"}}}
		}
		return nil
	})
	var checked atomic.Int32
	read := func(ctx context.Context, call LocalCall) (any, error) {
		want := "newly-opened"
		if call.Arguments["workspaceId"] != nil {
			want = "explicit"
		}
		if ActiveWorkspace(ctx) != want {
			t.Errorf("active workspace=%q want %q", ActiveWorkspace(ctx), want)
		}
		checked.Add(1)
		return "found", nil
	}
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{
			{Name: "ws_open", ReadOnly: true, Run: func(ctx context.Context, c LocalCall) (any, error) {
				return map[string]any{"workspace": Workspace{ID: "newly-opened", UserID: c.UserID, HostID: c.HostID}}, nil
			}},
			{Name: "code_read", ReadOnly: true, Run: read}, {Name: "code_grep", ReadOnly: true, Run: read},
		}
	})
	runScriptedTurn(t, s)
	if checked.Load() != 3 {
		t.Fatalf("only %d checks ran", checked.Load())
	}
}

func TestExplicitSamplingKeepsChangingMeasurements(t *testing.T) {
	s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
		if n <= 5 && payload["tools"] != nil {
			return []providerToolCall{{Name: "host_metrics"}}
		}
		return nil
	})
	var calls atomic.Int32
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "host_metrics", ReadOnly: true, Run: func(ctx context.Context, c LocalCall) (any, error) { return map[string]any{"load": calls.Add(1)}, nil }}}
	})
	err := s.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "连续采样这台服务器的 CPU 五次"}}}, io.Discard)
	if err != nil || calls.Load() != 5 {
		t.Fatalf("sampling err=%v samples=%d", err, calls.Load())
	}
}

func TestToolBatchAfterBoundary(t *testing.T) {
	for _, boundary := range []string{"ws_open", "code_edit"} {
		t.Run(boundary, func(t *testing.T) {
			read := providerToolCall{Name: "code_read", Arguments: map[string]any{"path": "main.go"}}
			s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
				if n == 1 {
					return []providerToolCall{read, read, {Name: boundary}, read, read}
				}
				var replies []string
				for _, raw := range payload["messages"].([]any) {
					msg := raw.(map[string]any)
					if msg["role"] == "tool" && msg["tool_call_id"] != "call-1-2" {
						replies = append(replies, msg["content"].(string))
					}
				}
				if len(replies) != 4 || !strings.Contains(replies[0], "before") || replies[0] != replies[1] || !strings.Contains(replies[2], "after") || replies[2] != replies[3] {
					t.Errorf("read crossed a scope or write boundary: %v", replies)
				}
				return nil
			})
			var reads atomic.Int32
			var changed atomic.Bool
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
				return []LocalTool{
					{Name: boundary, ReadOnly: boundary == "ws_open", ConfirmWhen: func(context.Context, LocalCall) bool { return false }, Run: func(_ context.Context, call LocalCall) (any, error) {
						changed.Store(true)
						return map[string]any{"workspace": Workspace{ID: "opened", UserID: call.UserID, HostID: call.HostID}}, nil
					}},
					{Name: "code_read", ReadOnly: true, Run: func(ctx context.Context, _ LocalCall) (any, error) {
						reads.Add(1)
						if !changed.Load() {
							return "before", nil
						}
						if boundary == "ws_open" && ActiveWorkspace(ctx) != "opened" {
							t.Error("read did not use opened workspace")
						}
						return "after", nil
					}},
				}
			})
			out := runScriptedTurn(t, s)
			if reads.Load() != 2 || strings.Count(out, `"type":"tool_result"`) != 3 {
				t.Fatalf("reads=%d, want one before and one after", reads.Load())
			}
		})
	}
}

func TestApprovalDefersDependentTools(t *testing.T) {
	for _, tc := range []struct{ first, next string }{
		{"ws_create", "code_write"}, {"ws_create", "code_edit"}, {"config_edit", "run_test"},
		{"config_edit", "run_build"}, {"config_edit", "run_command"},
	} {
		t.Run(tc.first+"-"+tc.next, func(t *testing.T) {
			s, _ := scriptedTurn(t, func(n int, _ map[string]any) []providerToolCall {
				if n == 1 {
					return []providerToolCall{{Name: tc.first}, {Name: tc.next}, {Name: "independent_change"}}
				}
				return nil
			})
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
				unexpected := func(context.Context, LocalCall) (any, error) { t.Error("ran before approval"); return nil, nil }
				return []LocalTool{
					{Name: tc.first, Risk: "L2", Run: unexpected},
					{Name: tc.next, Risk: "L2", Parameters: map[string]any{"properties": map[string]any{"workspaceId": map[string]any{}}},
						ConfirmWhen: func(context.Context, LocalCall) bool { t.Error("resolved against old workspace"); return false }, Run: unexpected},
					{Name: "independent_change", Risk: "L2", Run: unexpected},
				}
			})
			out := runScriptedTurn(t, s)
			if strings.Count(out, `"type":"tool_result"`) != 2 || !strings.Contains(out, "independent_change") {
				t.Error("lost independent approval card or ran dependent tool")
			}
		})
	}
}

func TestToolProgressRotatingSnapshotsAndNotes(t *testing.T) {
	for _, names := range [][]string{{"host_metrics"}, {"host_metrics", "host_diagnose", "linux.host.info"}} {
		t.Run(strings.Join(names, "-"), func(t *testing.T) {
			s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
				if n > 15 || payload["tools"] == nil {
					return nil
				}
				return []providerToolCall{{Name: names[(n-1)%len(names)]}, {Name: todoToolName, Arguments: map[string]any{
					"items": []any{map[string]any{"title": fmt.Sprintf("检查 %d", n), "status": "in_progress"}},
				}}}
			})
			var reads atomic.Int32
			s.mcp.Invoke = func(context.Context, string, string, string, string, map[string]any) (any, error) {
				return reads.Add(1), nil
			}
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
				run := func(context.Context, LocalCall) (any, error) { return reads.Add(1), nil }
				return []LocalTool{{Name: "host_metrics", ReadOnly: true, Run: run}, {Name: "host_diagnose", ReadOnly: true, Run: run}}
			})
			out := runScriptedTurn(t, s)
			if got := int(reads.Load()); got != len(names)*3 || !strings.Contains(out, "host status checked") {
				t.Errorf("got %d observations, want %d", got, len(names)*3)
			}
		})
	}
}

func TestToolProgressWithoutNewWork(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		wantReads, wantTests int32
		maxRequests          int32
	}{
		{"checklists only", 0, 0, 5},
		{"unsuccessful searches", 0, 0, 5},
		{"separate notes", 2, 0, 6},
		{"repeated failure", 2, 2, 6},
		{"fresh edit", 3, 3, 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, requests := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
				if payload["tools"] == nil || n > 12 {
					return nil
				}
				todo := providerToolCall{Name: todoToolName, Arguments: map[string]any{"items": []any{map[string]any{"title": fmt.Sprintf("检查 %d", n), "status": "in_progress"}}}}
				switch tc.name {
				case "checklists only":
					return []providerToolCall{todo}
				case "unsuccessful searches":
					return []providerToolCall{{Name: findToolsName, Arguments: map[string]any{"query": fmt.Sprintf("missing_%d", n)}}}
				case "separate notes":
					if n%2 == 0 {
						return []providerToolCall{todo}
					}
					return []providerToolCall{{Name: "code_read"}}
				case "fresh edit":
					if n > 7 {
						return nil
					}
					if n == 5 {
						return []providerToolCall{{Name: "code_edit"}}
					}
					if n > 5 {
						n--
					}
				}
				if n%2 == 0 {
					return []providerToolCall{{Name: "run_test"}}
				}
				return []providerToolCall{{Name: "code_read"}}
			})
			var reads, tests atomic.Int32
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
				direct := func(context.Context, LocalCall) bool { return false }
				return []LocalTool{
					{Name: "code_read", ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) { reads.Add(1); return "unchanged", nil }},
					{Name: "run_test", ConfirmWhen: direct, Run: func(context.Context, LocalCall) (any, error) {
						return map[string]any{"passed": false, "exitCode": 1, "seconds": tests.Add(1), "output": "failed Login"}, nil
					}},
					{Name: "code_edit", ConfirmWhen: direct, Run: func(context.Context, LocalCall) (any, error) { return "changed", nil }},
				}
			})
			out := runScriptedTurn(t, s)
			t.Logf("requests=%d reads=%d tests=%d", requests.Load(), reads.Load(), tests.Load())
			if reads.Load() != tc.wantReads || tests.Load() != tc.wantTests || requests.Load() > tc.maxRequests || !strings.Contains(out, "host status checked") {
				t.Fatal("turn did not converge or dropped real work")
			}
		})
	}
}

func TestToolProgressAutoApprovedChangesRetainAudit(t *testing.T) {
	s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
		if n > 6 || payload["tools"] == nil {
			return nil
		}
		return []providerToolCall{{Name: "run_command", Arguments: map[string]any{"command": "check"}}}
	})
	ctx := context.Background()
	if err := EnsureExtensionSchema(ctx, s.db); err != nil {
		t.Fatal(err)
	}
	s.SetExtensionsReady(true)
	var runs atomic.Int32
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "run_command", Risk: "L2", Run: func(context.Context, LocalCall) (any, error) {
			return map[string]any{"exitCode": 1, "seconds": runs.Add(1), "output": "missing dependency"}, nil
		}}}
	})
	var out strings.Builder
	err := s.Stream(ctx, "user-1", ChatRequest{ProviderID: "test", Model: "test-model", PermissionMode: PermissionAuto, HostID: "host-1", UserRole: "admin", Messages: []ChatMessage{{Role: "user", Content: "测试项目"}}}, &out)
	if err != nil {
		t.Fatal(err)
	}
	var changes int
	if err := s.db.QueryRow(`SELECT COUNT(DISTINCT id) FROM ai_changes WHERE tool='run_command' AND source='auto'`).Scan(&changes); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != 2 || changes != 2 || strings.Count(out.String(), `"changeId"`) != 2 {
		t.Fatalf("ran %d, audited %d, want two independent receipts with no more reruns", runs.Load(), changes)
	}
}

func TestToolProgressDiscoveryMustAddACapability(t *testing.T) {
	for _, tc := range []struct {
		name        string
		onlySearch  bool
		newTool     bool
		wantReads   int32
		wantLookups int32
	}{
		{"changing empty searches with the same read", false, false, 2, 0},
		{"new schema with a repeated read", false, true, 3, 1},
		{"new schema after three empty searches", true, true, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, requests := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
				if n > 10 || payload["tools"] == nil {
					return nil
				}
				loadAt := 3
				if tc.onlySearch {
					loadAt = 4
				}
				query := fmt.Sprintf("missing_%d", n)
				if tc.newTool {
					if n == loadAt {
						query = "extra_lookup"
					} else if n == loadAt+1 {
						if !strings.Contains(fmt.Sprint(payload["tools"]), "extra_lookup") {
							t.Error("newly discovered tool not offered")
						}
						return []providerToolCall{{Name: "extra_lookup"}}
					} else if n > loadAt {
						return nil
					}
				}
				search := providerToolCall{Name: findToolsName, Arguments: map[string]any{"query": query}}
				if tc.onlySearch {
					return []providerToolCall{search}
				}
				return []providerToolCall{{Name: "host_diagnose"}, search}
			})
			var reads, lookups atomic.Int32
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
				list := []LocalTool{
					{Name: "host_diagnose", ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) { reads.Add(1); return "stable", nil }},
					{Name: "extra_lookup", ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) { lookups.Add(1); return "new", nil }},
				}
				for i := 0; i < 7; i++ {
					list = append(list, LocalTool{Name: fmt.Sprintf("other_%d", i), ReadOnly: true})
				}
				return list
			})
			out := runScriptedTurn(t, s)
			t.Logf("requests=%d reads=%d lookups=%d", requests.Load(), reads.Load(), lookups.Load())
			if reads.Load() != tc.wantReads || lookups.Load() != tc.wantLookups || !strings.Contains(out, "host status checked") {
				t.Fatal("empty searches prolonged the turn or useful discovery was refused")
			}
		})
	}
}
