package aitools

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// Capture the first provider request using the full panel catalogue. Small
// synthetic catalogues don't exercise the size budget or the ranking ties.
func TestSelectedHostFirstTurn(t *testing.T) {
	for _, tc := range []struct {
		query, workspace string
		want, skip       []string
	}{
		{"接管服务器平台，先看有什么管理能力", "", []string{"panel_module_map", "panel_automation_plan"}, []string{"host_exec", "panel_api_call", "host_service_action", "project_write"}},
		{"检查这台服务器状态", "", []string{"host_diagnose"}, []string{"host_service_action", "host_service_logs", "plan_submit", "panel_automation_plan", "web_fetch", "web_search", "list_hosts", "panel_overview", "host_exec"}},
		{"看看这台服务器的状态", "", []string{"host_diagnose"}, []string{"host_service_action", "list_hosts"}},
		{"看看这台服务器目前状态怎么样", "ws_chosen", []string{"host_diagnose"}, []string{"list_hosts", "code_read", "host_service_action"}},
		{"检查一下服务器有没有异常", "ws_chosen", []string{"host_diagnose"}, []string{"list_hosts", "code_read", "host_service_action"}},
		{"这台主机最近正常吗", "ws_chosen", []string{"host_diagnose"}, []string{"code_read", "host_service_action"}},
		{"这台服务器做一次体检", "", []string{"host_diagnose"}, []string{"panel_automation_plan", "panel_api_catalog"}},
		{"check the current server health", "ws_chosen", []string{"host_diagnose"}, []string{"code_read", "host_service_action"}},
		{"帮忙看一下这台机器运行状态", "", []string{"host_diagnose"}, []string{"panel_overview"}},
		{"检查服务器 CPU 占用", "", []string{"host_metrics"}, []string{"host_diagnose", "host_service_action", "list_hosts", "host_metrics_history"}},
		{"看一下服务器近 24 小时 CPU 趋势", "", []string{"host_metrics_history"}, []string{"host_service_action"}},
		{"检查 nginx 服务状态", "", []string{"host_query", "host_service_logs"}, []string{"host_diagnose", "host_service_action", "plan_submit", "web_search", "list_hosts"}},
		{"检查 nginx 服务状态", "ws_chosen", []string{"host_query", "host_service_logs"}, []string{"code_edit", "host_service_action", "plan_submit", "web_search", "list_hosts"}},
		{"查看 Docker 容器状态", "ws_chosen", []string{"host_docker"}, []string{"code_edit", "host_service_action", "host_diagnose"}},
		{"重启 nginx 服务并检查日志", "ws_chosen", []string{"host_service_action", "host_service_logs"}, []string{"code_edit", "list_hosts"}},
		{"检查这台服务器状态", "ws_chosen", []string{"host_diagnose"}, []string{"ws_open", "code_edit", "code_grep"}},
		{"看一下主机现在运行得怎么样", "", []string{"host_diagnose"}, nil},
		{"server status", "", []string{"host_diagnose"}, []string{"host_service_action"}},
		{"检查这台服务器的 CPU 和内存", "", []string{"host_metrics"}, []string{"host_service_action", "host_service_logs"}},
		{"在这台主机开发 /srv/shop 项目，修复购物车并测试", "", []string{"ws_open", "ws_summary", "code_grep", "code_read", "code_edit", "run_test"}, []string{"project_write", "project_deploy", "list_hosts", "host_exec", "plan_submit"}},
		{"修复 /var/www/shop 的登录错误并运行测试", "", []string{"ws_open", "code_read", "code_edit", "run_test"}, []string{"project_write", "config_edit"}},
		{"定位线上域名对应的网站目录", "", []string{"server_app_map"}, []string{"project_deploy"}},
		{"这台服务器上新建一个项目，开发一个 API", "", []string{"ws_create", "code_write", "run_command"}, []string{"host_service_action", "project_deploy"}},
		{"看一下线上网站 8080 端口对应的项目代码", "", []string{"server_app_map", "ws_open", "code_read"}, nil},
		{"修改现有项目里的配置文件，补充测试并验证", "ws_chosen", []string{"ws_summary", "code_grep", "code_read", "code_edit", "code_write", "run_test", "run_command"}, []string{"project_write", "project_deploy", "host_service_action", "config_restore", "config_edit"}},
		{"查看面板项目列表", "", []string{"project_read"}, []string{"ws_open", "ws_create"}},
		{"重启 nginx 服务并检查日志", "", []string{"host_service_action", "host_service_logs"}, nil},
	} {
		t.Run(tc.query, func(t *testing.T) {
			catalog := Definitions("admin", "host-1")
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload struct {
					Tools []struct{ Function struct{ Name string } }
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
					return
				}
				got := map[string]bool{}
				names := []string{}
				for _, def := range payload.Tools {
					name := def.Function.Name
					if strings.HasPrefix(name, "v8_") && strings.LastIndex(name, "_") > 3 {
						name = name[3:strings.LastIndex(name, "_")]
					}
					got[name] = true
					names = append(names, name)
				}
				sort.Strings(names)
				t.Logf("catalogue=%d initial=%v", len(catalog), names)
				for _, name := range tc.want {
					if !got[name] {
						t.Errorf("missing %s", name)
					}
				}
				for _, name := range tc.skip {
					if got[name] {
						t.Errorf("unrelated %s", name)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
			}))
			defer upstream.Close()
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			s := ai.NewService(db, ai.Config{BaseURL: upstream.URL, APIKey: "fixture", Model: "test-model", ProviderID: "test", AllowHTTP: true, AllowPrivate: true})
			s.SetLocalTools(func(context.Context, string, string, string, string) []ai.LocalTool { return catalog })
			var workspaceID string
			if tc.workspace != "" {
				ws, err := s.SaveWorkspace(context.Background(), ai.Workspace{UserID: "user", HostID: "host-1", Root: "/srv/shop"})
				if err != nil {
					t.Fatal(err)
				}
				workspaceID = ws.ID
			}
			input := ai.ChatRequest{ProviderID: "test", Model: "test-model", UserRole: "admin", HostID: "host-1", WorkspaceID: workspaceID, Messages: []ai.ChatMessage{{Role: "user", Content: tc.query}}}
			if err := s.Stream(context.Background(), "user", input, io.Discard); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type aiDockerProbe struct {
	calls  int
	actor  hosts.User
	hostID string
}

func (p *aiDockerProbe) Refresh(ctx context.Context, actor hosts.User, hostID string) (docker.Snapshot, error) {
	p.calls++
	p.actor, p.hostID = actor, hostID
	if p.calls > 1 {
		return docker.Snapshot{}, docker.ErrUnavailable
	}
	return docker.Snapshot{Host: docker.Host{Running: true, Installed: true, UpdatedAt: time.Now()}}, nil
}

func TestSelectedHostDockerRefreshesOnlyWhenAsked(t *testing.T) {
	probe := new(aiDockerProbe)
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "h1", Enabled: true}), map[string][]string{"user": {"h1"}})
	deps := &Deps{Hosts: access, Docker: probe}
	ctx := context.Background()
	call := ai.LocalCall{UserID: "user", Role: "member", HostID: "h1"}
	_ = deps.Toolset()(ctx, call.UserID, call.Role, call.HostID, "ai")
	if probe.calls != 0 {
		t.Fatal("catalogue probed Docker")
	}
	info, err := deps.dockerStatus(ctx, call)
	if err != nil || info.(map[string]any)["running"] != true || probe.calls != 1 || probe.hostID != call.HostID || probe.actor.ID != call.UserID || probe.actor.Role != call.Role {
		t.Fatalf("snapshot=%v err=%v probe=%+v", info, err, probe)
	}
	if _, err = deps.dockerStatus(ctx, call); err == nil || probe.calls != 2 {
		t.Error("failed Docker refresh reused old state")
	}
	call.UserID = "other"
	if _, err = deps.dockerStatus(ctx, call); err == nil || probe.calls != 2 {
		t.Error("unauthorized host reached controller")
	}
}

type aiMetricsCollector struct {
	sample              monitoring.Sample
	collections, alerts int
}

func (c *aiMetricsCollector) Collect(context.Context, hosts.User, string) (monitoring.Sample, error) {
	c.collections++
	return c.sample, nil
}

func (c *aiMetricsCollector) Evaluate(context.Context, hosts.User, string, monitoring.Sample) error {
	c.alerts++
	return nil
}

func TestSelectedHostMetricsDoesNotPublishOrMislabelOldReports(t *testing.T) {
	c := &aiMetricsCollector{sample: monitoring.Sample{Source: "agent", ConnectionStatus: "online", CapturedAt: time.Now(), CPU: monitoring.CPUSample{Cores: 4}}}
	monitor := monitoring.NewService(c, nil)
	monitor.Alerts = c
	deps := Deps{Monitor: monitor}
	call := ai.LocalCall{HostID: "h1", UserID: "u1", Role: "admin"}
	for i, age := range []time.Duration{0, 3 * time.Minute, -time.Minute} {
		c.sample.CapturedAt = time.Now().Add(-age)
		result, err := deps.hostMetrics(context.Background(), call)
		if err != nil {
			t.Fatal(err)
		}
		info := result.(map[string]any)
		if c.collections != i+1 || c.alerts != 0 || monitor.Cores("h1") != 0 || (info["cpu"] != nil) != (i == 0) || (info["lastSample"] != nil) != (i > 0) {
			t.Errorf("age=%v collected=%d evaluations=%d current=%t", age, c.collections, c.alerts, info["cpu"] != nil)
		}
	}
}

// The model and host transport are isolated. All file, edit, command and
// workspace tools use real scripts, a real Go test, and a temporary database.
func TestSelectedHostProjectDevelopment(t *testing.T) {
	ctx := context.Background()
	deps, ws, dir := editDeps(t)
	for file, content := range map[string]string{
		"package.json":     "{}\n",
		"go.mod":           "module shop.local\n\ngo 1.22\n",
		"src/main_test.go": "package main\nimport \"testing\"\nfunc TestLogin(t *testing.T) { if !handleLogin() { t.Fatal(\"login failed\") } }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const before = "func handleLogin() {}"
	const after = "func handleLogin() bool { return true }"
	var requests, reads atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []struct{ Function struct{ Name string } }
			Messages []struct {
				Role    string
				ID      string `json:"tool_call_id"`
				Content json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		responses := map[string]string{}
		for _, msg := range req.Messages {
			if msg.Role == "tool" {
				var content string
				if err := json.Unmarshal(msg.Content, &content); err != nil {
					t.Error(err)
				}
				responses[msg.ID] = content
			}
		}
		n := int(requests.Add(1))
		var calls []any
		call := func(name string, args map[string]any) {
			for _, def := range req.Tools {
				if strings.HasPrefix(def.Function.Name, "v8_"+name+"_") {
					raw, _ := json.Marshal(args)
					calls = append(calls, map[string]any{"id": fmt.Sprintf("r%d-%d", n, len(calls)), "type": "function", "function": map[string]any{"name": def.Function.Name, "arguments": string(raw)}})
					return
				}
			}
			t.Errorf("round %d did not offer %s", n, name)
		}
		read := func() { call("code_read", map[string]any{"path": "src/main.go"}) }
		switch n {
		case 1:
			call("ws_open", map[string]any{"root": ws.Root})
			read()
			read()
		case 2:
			if len(responses) != 3 || !strings.Contains(responses["r1-0"], ws.Root) || !strings.Contains(responses["r1-1"], before) || responses["r1-1"] != responses["r1-2"] {
				t.Errorf("open/read responses: %v", responses)
			}
			call("code_edit", map[string]any{"path": "src/main.go", "old": before, "new": after})
			call("run_test", map[string]any{})
			read()
			read()
		case 3:
			if len(responses) != 7 || !strings.Contains(responses["r2-1"], `"passed":true`) || !strings.Contains(responses["r2-1"], "shop.local/src") || !strings.Contains(responses["r2-2"], after) || responses["r2-2"] != responses["r2-3"] {
				t.Errorf("edit/test/read responses: %v", responses)
			}
		default:
			t.Errorf("unexpected round %d", n)
		}
		msg := map[string]any{"role": "assistant", "content": "verified login"}
		finish := "stop"
		if len(calls) > 0 {
			msg = map[string]any{"role": "assistant", "tool_calls": calls}
			finish = "tool_calls"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg, "finish_reason": finish}}})
	}))
	defer upstream.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := ai.EnsureExtensionSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	svc := ai.NewService(db, ai.Config{BaseURL: upstream.URL, APIKey: "fixture", Model: "test-model", ProviderID: "test", AllowHTTP: true, AllowPrivate: true})
	svc.SetExtensionsReady(true)
	deps.AI = svc
	saved, err := svc.SaveWorkspace(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetWorkspaceWritable(ctx, ws.UserID, saved.ID, true); err != nil {
		t.Fatal(err)
	}
	svc.SetLocalTools(func(context.Context, string, string, string, string) []ai.LocalTool {
		tools := deps.withChangeContracts(deps.workspaceTools(true))
		for i := range tools {
			if tools[i].Name == "code_read" {
				run := tools[i].Run
				tools[i].Run = func(ctx context.Context, call ai.LocalCall) (any, error) {
					reads.Add(1)
					return run(ctx, call)
				}
			}
		}
		return tools
	})
	var out strings.Builder
	input := ai.ChatRequest{ProviderID: "test", Model: "test-model", UserRole: "admin", HostID: ws.HostID, Messages: []ai.ChatMessage{{Role: "user", Content: "打开项目 " + ws.Root + " 修复登录函数并运行测试"}}}
	if err := svc.Stream(ctx, ws.UserID, input, &out); err != nil {
		t.Fatal(err)
	}
	cards := strings.Count(out.String(), `"type":"tool_result"`)
	t.Logf("provider requests=%d code_read=%d tool cards=%d", requests.Load(), reads.Load(), cards)
	if requests.Load() != 3 || reads.Load() != 2 || cards != 5 || !strings.Contains(out.String(), "verified login") || !strings.Contains(readLocal(t, dir, "src/main.go"), after) {
		t.Fatalf("unexpected conversation: %s", out.String())
	}
}
