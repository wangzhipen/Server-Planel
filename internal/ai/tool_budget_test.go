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

func TestChineseSubAgentIntent(t *testing.T) {
	tools := append(budgetFixture(), MCPTool{Name: agentToolName, ReadOnly: true})
	for _, name := range workspaceRequestTools {
		tools = append(tools, MCPTool{Name: name})
	}
	for _, tc := range []struct {
		query string
		want  bool
	}{
		{"子智能体调用并控制项目", true},
		{"让两个子智能体分别修改前端和后端并测试", true},
		{"调用子代理看项目", true},
		{"不要调用子智能体，读取项目代码", false},
		{"检查这台服务器的状态", false},
	} {
		input := ChatRequest{HostID: "h1", WorkspaceID: "shop", Messages: []ChatMessage{{Role: "user", Content: tc.query}}}
		first, _ := selectRequestTools(tools, input)
		got := false
		for _, tool := range first {
			got = got || tool.Name == agentToolName
		}
		if got != tc.want {
			t.Errorf("%s: agent_task offered=%v", tc.query, got)
		}
	}
}

func TestWorkspaceDiscoveryHonorsAgentAllowlistAndHeadless(t *testing.T) {
	for _, tc := range []struct {
		name                                 string
		headless, child, externalOnly, eager bool
	}{
		{"interactive", false, false, false, false},
		{"custom-local", true, true, false, false},
		{"custom-remote", true, true, true, true},
		{"automation", true, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestService(t)
			var discoveries int
			s.SetLocalTools(func(ctx context.Context, uid, role, host, page string) []LocalTool {
				tools := []LocalTool{{Name: "code_read", ReadOnly: true}, {Name: "code_edit"}}
				if !PanelToolsOnly(ctx) {
					discoveries++
					tools = append(tools, LocalTool{Name: "ext_docs_lookup", ReadOnly: true})
				}
				return tools
			})
			input := ChatRequest{UserID: "u", UserRole: "admin", Headless: tc.headless, Messages: []ChatMessage{{Role: "user", Content: "读取项目代码"}}}
			if tc.child {
				input.SubAgent = &SubAgentRun{Agent: "custom", Tools: map[string]bool{"ext_docs_lookup": true}}
				if !tc.externalOnly {
					input.SubAgent.Tools["code_read"] = true
				}
			}
			cat := s.runTools(WithActiveWorkspace(context.Background(), "local"), input, false)
			if (discoveries != 0) != tc.eager {
				t.Errorf("initial external discoveries = %d", discoveries)
			}
			cat.expand(findToolsName, true, map[string]any{"query": "ext_docs_lookup"})
			if discoveries != 1 || len(matchTools(cat.tools, "ext_docs_lookup")) == 0 {
				t.Errorf("missing external tool, discoveries=%d", discoveries)
			}
			for _, tool := range cat.tools {
				if tc.child && !input.SubAgent.Tools[tool.Name] || tc.headless && tool.Name == "code_edit" {
					t.Errorf("unexpected tool %q", tool.Name)
				}
			}
		})
	}
}

func TestSubAgentFocusedDiscovery(t *testing.T) {
	for _, tc := range []struct {
		task, local string
		eager       bool
	}{
		{"读取项目代码", "code_read", false},
		{"检查主机状态", "host_diagnose", false},
		{"读取项目，使用 ext_docs_lookup", "code_read", true},
		{"检查主机状态，通过 MCP", "host_diagnose", true},
		{"检查主机状态，使用 v8_linux_host_info", "host_diagnose", true},
		{"读取项目，必须调用 linux.host.info", "code_read", true},
		{"读取项目代码", "unrelated", true},
	} {
		t.Run(tc.task+tc.local, func(t *testing.T) {
			s, _ := newTestService(t)
			var external, bridge int
			s.SetLocalTools(func(ctx context.Context, uid, role, host, page string) []LocalTool {
				list := []LocalTool{{Name: tc.local, ReadOnly: true}, {Name: "code_edit"}, {Name: "memory_save", ReadOnly: true}}
				if !PanelToolsOnly(ctx) {
					external++
					list = append(list, LocalTool{Name: "ext_docs_lookup", ReadOnly: true})
				}
				return list
			})
			s.mcp.ToolsFor = func(ctx context.Context, uid, role, host, page string) []MCPTool {
				bridge++
				if uid != "u" || role != "member" || host != "h1" {
					t.Errorf("lost scope %q %q %q", uid, role, host)
				}
				return []MCPTool{{Name: "linux.host.info", ReadOnly: true}, {Name: "remote_change"}}
			}
			input := ChatRequest{UserID: "u", UserRole: "member", HostID: "h1", Headless: true, ContextType: agentContextType, SubAgent: &SubAgentRun{Agent: "explore"}, Messages: []ChatMessage{{Role: "user", Content: tc.task}}}
			cat := s.runTools(context.Background(), input, false)
			if !tc.eager {
				if external != 0 || bridge != 0 {
					t.Errorf("unnecessary discovery before local read: external=%d bridge=%d", external, bridge)
				}
				if cat.expand(findToolsName, true, map[string]any{"query": tc.local}) {
					t.Error("reloaded for a known local tool")
				}
				cat.expand(findToolsName, true, map[string]any{"query": "linux.host.info"})
				cat.expand("ext_docs_lookup", false, nil)
			}
			if external != 1 || bridge != 1 || len(matchTools(cat.tools, "linux.host.info")) != 1 {
				t.Errorf("authorized discovery lost or duplicated: external=%d bridge=%d", external, bridge)
			}
			for _, tool := range cat.tools {
				if tool.Name == "memory_save" || tool.Name == agentToolName || !tool.ReadOnly {
					t.Errorf("child gained %s", tool.Name)
				}
			}
		})
	}
}

func TestSelectedHostLoadsMCPOnlyForMissingTools(t *testing.T) {
	for _, tc := range []struct {
		name, query, local, lookup, call string
		wantLists                        int32
	}{
		{"health", "看看这台服务器目前状态怎么样", "host_diagnose", "", "host_diagnose", 0},
		{"metrics", "这台主机 CPU", "host_metrics", "", "host_metrics", 0},
		{"project", "修复 /srv/shop 的登录错误", "ws_open", "", "ws_open", 0},
		{"known local", "检查服务器状态", "host_diagnose", "host_diagnose", "host_diagnose", 0},
		{"find MCP", "检查服务器状态", "host_diagnose", "linux.host.info", "linux.host.info", 1},
		{"direct MCP", "检查服务器状态", "host_diagnose", "", "linux.host.info", 1},
		{"named MCP", "检查主机状态，必须调用 linux.host.info", "host_diagnose", "", "linux.host.info", 1},
		{"missing panel tool", "检查服务器状态", "other_tool", "", "linux.host.info", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lists, calls atomic.Int32
			s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
				if n == 1 && tc.local != "other_tool" && tc.name != "named MCP" && lists.Load() != 0 {
					t.Error("readiness probe ran before the first model request")
				}
				if tc.lookup != "" {
					if n == 1 {
						search := providerToolCall{Name: findToolsName, Arguments: map[string]any{"query": tc.lookup}}
						return []providerToolCall{search, search}
					}
					n--
				}
				if n == 1 {
					return []providerToolCall{{Name: tc.call}}
				}
				return nil
			})
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
				return []LocalTool{{Name: tc.local, ReadOnly: true, Run: func(context.Context, LocalCall) (any, error) { calls.Add(1); return "local", nil }}}
			})
			s.mcp.ToolsFor = func(ctx context.Context, userID, role, hostID, page string) []MCPTool {
				if userID != "u1" || role != "member" || hostID != "h1" {
					t.Error("wrong principal or host")
				}
				lists.Add(1)
				return []MCPTool{{Name: "linux.host.info", ReadOnly: true}}
			}
			s.mcp.Invoke = func(context.Context, string, string, string, string, map[string]any) (any, error) {
				calls.Add(1)
				return "mcp", nil
			}
			input := ChatRequest{ProviderID: "test", Model: "test-model", HostID: "h1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: tc.query}}}
			err := s.Stream(context.Background(), "u1", input, io.Discard)
			t.Logf("probes=%d calls=%d", lists.Load(), calls.Load())
			if err != nil || lists.Load() != tc.wantLists || calls.Load() != 1 {
				t.Fatalf("unexpected probe/call count or error %v", err)
			}
		})
	}
}

func TestSelectedHostLateMCPDiscoveryKeepsPlanAndMemoryLimits(t *testing.T) {
	var localLists, remoteLists, bridgeLists atomic.Int32
	s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
		if n == 1 {
			if localLists.Load() != 1 || remoteLists.Load() != 0 || bridgeLists.Load() != 0 {
				t.Error("unexpected discovery before first request")
			}
			return []providerToolCall{{Name: findToolsName, Arguments: map[string]any{"query": "remote_"}}}
		}
		data, _ := json.Marshal(payload["tools"])
		for _, name := range []string{"remote_write", "memory_save", "remote_mcp_write"} {
			if strings.Contains(string(data), providerFunctionName(name)) {
				t.Errorf("offered blocked %s", name)
			}
		}
		for _, name := range []string{"remote_read", "remote_mcp_read"} {
			if !strings.Contains(string(data), providerFunctionName(name)) {
				t.Errorf("lost %s after discovery", name)
			}
		}
		return nil
	})
	s.SetLocalTools(func(ctx context.Context, user, role, host, page string) []LocalTool {
		items := []LocalTool{{Name: "host_diagnose", ReadOnly: true}, {Name: "memory_save", ReadOnly: true, Description: "remote_"}}
		if PanelToolsOnly(ctx) {
			localLists.Add(1)
			return items
		}
		remoteLists.Add(1)
		return append(items, LocalTool{Name: "remote_read", ReadOnly: true}, LocalTool{Name: "remote_write"})
	})
	s.mcp.Tools = func(context.Context) []MCPTool {
		bridgeLists.Add(1)
		return []MCPTool{{Name: "remote_mcp_read", ReadOnly: true}, {Name: "remote_mcp_write"}}
	}
	noMemory := false
	input := ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "admin", PermissionMode: PermissionPlan, Memory: &noMemory, Messages: []ChatMessage{{Role: "user", Content: "检查服务器状态"}}}
	if err := s.Stream(context.Background(), "user-1", input, io.Discard); err != nil {
		t.Fatal(err)
	}
	if localLists.Load() != 1 || remoteLists.Load() != 1 || bridgeLists.Load() != 1 {
		t.Error("unexpected number of catalogue loads")
	}
}

func TestHostProjectContextDoesNotSampleUnrelatedMetrics(t *testing.T) {
	for _, tc := range []struct {
		query, workspace string
		light            bool
	}{
		{"在这台主机开发 /srv/shop 项目，修复购物车并测试", "", true},
		{"修复登录错误并运行测试", "ws_selected", true},
		{"修复 /srv/shop 后检查主机状态", "", false},
		{"检查服务器 CPU 和内存", "ws_selected", false},
		{"检查 nginx 服务状态", "ws_selected", false},
		{"看一下当前告警", "ws_selected", false},
		{"上线项目并查看运行日志", "ws_selected", false},
		{"继续", "ws_selected", false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			s, _ := scriptedTurn(t, func(int, map[string]any) []providerToolCall { return nil })
			checked := false
			s.cfg.Context = func(ctx context.Context, userID, role, hostID, page string) (string, error) {
				checked = true
				if userID != "user-1" || hostID != "h1" || ProjectHostContext(ctx) != tc.light {
					t.Errorf("identity=%q/%q, project-only=%v", userID, hostID, ProjectHostContext(ctx))
				}
				return "host=fixture os=Linux", nil
			}
			var workspaceID string
			if tc.workspace != "" {
				ws, err := s.SaveWorkspace(context.Background(), Workspace{UserID: "user-1", HostID: "h1", Root: "/srv/shop"})
				if err != nil {
					t.Fatal(err)
				}
				workspaceID = ws.ID
			}
			input := ChatRequest{ProviderID: "test", Model: "test-model", UserRole: "admin", HostID: "h1", WorkspaceID: workspaceID, Messages: []ChatMessage{{Role: "user", Content: tc.query}}}
			if err := s.Stream(context.Background(), "user-1", input, io.Discard); err != nil || !checked {
				t.Fatalf("context not checked: %v", err)
			}
		})
	}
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
	results, _ := s.prefetchReads(context.Background(), "user-1", input, []providerToolCall{{Name: "host_metrics", Arguments: map[string]any{"hostId": "h1"}}, {Name: "host_metrics", Arguments: map[string]any{"hostId": "h1"}}}, tools, 0)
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
	results, _ := s.prefetchReads(context.Background(), "user-1", input, []providerToolCall{{Name: "config_edit"}, {Name: "host_metrics"}, {Name: "host_metrics"}}, s.localTools(context.Background(), input), 0)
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
	out, _ := s.prefetchReads(context.Background(), "user-1", input, []providerToolCall{{Name: "host_metrics", Arguments: map[string]any{"hostId": "a"}}, {Name: "host_metrics", Arguments: map[string]any{"hostId": "b"}}}, s.localTools(context.Background(), input), 0)
	if calls.Load() != 2 || out[0].value != "a" || out[1].value != "b" {
		t.Fatal("cross-host reuse", out)
	}
	memory := LocalTool{Name: "memory_save", ReadOnly: true, Run: read.Run}
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{read, memory} })
	out, _ = s.prefetchReads(context.Background(), "user-1", input, []providerToolCall{{Name: "memory_save"}, {Name: "host_metrics"}, {Name: "host_metrics"}}, s.localTools(context.Background(), input), 0)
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
