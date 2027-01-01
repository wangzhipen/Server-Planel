package aitools

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestControlConversationUsesLocalScopedInventory(t *testing.T) {
	var turns, other atomic.Int32
	d := profileDeps(ai.HostAIReadOnly)
	d.definitions = true
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Tools    []struct{ Function struct{ Name string } }
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if turns.Add(1) == 1 {
			var selected string
			for _, tool := range p.Tools {
				if strings.Contains(tool.Function.Name, "panel_module_map") {
					selected = tool.Function.Name
				}
				if strings.Contains(tool.Function.Name, "host_exec") {
					t.Error("unexpected shell schema")
				}
			}
			if selected == "" {
				t.Error("no entry point")
				selected = "panel_module_map"
			}
			io.WriteString(w, `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"one","type":"function","function":{"name":"`+selected+`","arguments":"{\"view\":\"control\"}"}}]}}]}`)
			return
		}
		last := p.Messages[len(p.Messages)-1]
		var result struct {
			Modules   []controlBoard
			Scope     panelScope
			Truncated bool
		}
		if json.Unmarshal([]byte(last.Content), &result) != nil || last.Role != "tool" || result.Truncated || len(result.Modules) != len(allPanelModules()) || !result.Scope.ReadOnly || result.Scope.HostID != "h1" {
			t.Errorf("bad receipt role=%s bytes=%d modules=%d readonly=%v", last.Role, len(last.Content), len(result.Modules), result.Scope.ReadOnly)
		}
		if strings.Contains(last.Content, "host_service_action") || strings.Contains(last.Content, "panel_api_call") {
			t.Error("change offered for readonly host")
		}
		t.Logf("conversation control payload=%d boards=%d", len(last.Content), len(result.Modules))
		io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"only authorized reads"}}]}`)
	}))
	defer upstream.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	s := ai.NewService(db, ai.Config{ProviderID: "test", BaseURL: upstream.URL, APIKey: "fixture", Model: "test-model", AllowHTTP: true, AllowPrivate: true})
	s.SetLocalTools(func(ctx context.Context, uid, role, host, page string) []ai.LocalTool {
		if !ai.PanelToolsOnly(ctx) {
			other.Add(1)
		}
		return d.Toolset()(ctx, uid, role, host, page)
	})
	err = s.Stream(context.Background(), "u1", ai.ChatRequest{ProviderID: "test", Model: "test-model", UserRole: "admin", HostID: "h1", Messages: []ai.ChatMessage{{Role: "user", Content: "接管服务器平台，先列出当前允许操作的范围"}}}, io.Discard)
	if err != nil || turns.Load() != 2 || other.Load() != 0 {
		t.Fatalf("err=%v turns=%d external=%d", err, turns.Load(), other.Load())
	}
}

// A real loopback probe reads the outcome of an approved in-memory change.
// No server credentials or external network are needed.
func TestControlDialogApprovedProbe(t *testing.T) {
	for _, status := range []int{200, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			previous := verifyLoopbackForTests
			verifyLoopbackForTests = true
			defer func() { verifyLoopbackForTests = previous }()
			var changes, checks, offers atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if changes.Load() != 1 {
					t.Error("probe outside the two changes")
				}
				checks.Add(1)
				w.WriteHeader(status)
			}))
			defer srv.Close()
			step := map[string]any{"tool": "fixture_apply", "arguments": map[string]any{}}
			args, _ := json.Marshal(map[string]any{"title": "fixture", "steps": []any{step, map[string]any{"tool": "panel_verify_action", "arguments": map[string]any{"category": "http", "target": srv.URL}}, step}})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Tools []struct{ Function struct{ Name string } }
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if offers.Add(1) > 1 {
					io.WriteString(w, `{"choices":[{"message":{"content":"waiting"},"finish_reason":"stop"}]}`)
					return
				}
				var plan string
				for _, x := range req.Tools {
					if strings.Contains(x.Function.Name, "plan_submit") {
						plan = x.Function.Name
					}
				}
				if plan == "" {
					t.Error("plan schema absent")
				}
				fmt.Fprintf(w, `{"choices":[{"message":{"tool_calls":[{"id":"one","type":"function","function":{"name":%q,"arguments":%q}}]},"finish_reason":"tool_calls"}]}`, plan, string(args))
			}))
			defer upstream.Close()
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			s := ai.NewService(db, ai.Config{ProviderID: "fixture", Model: "fixture", BaseURL: upstream.URL, APIKey: "fixture", AllowPrivate: true, AllowHTTP: true})
			d := &Deps{AI: s}
			s.SetLocalTools(func(context.Context, string, string, string, string) []ai.LocalTool {
				return append(d.workflowAndVerifierTools(), ai.LocalTool{Name: "fixture_apply", Risk: "L2", AlwaysAsk: true, Run: func(_ context.Context, call ai.LocalCall) (any, error) {
					if call.HostID != "h1" || call.UserID != "u1" {
						return nil, errors.New("wrong scope")
					}
					return map[string]any{"revision": changes.Add(1)}, nil
				}, Verify: func(context.Context, ai.LocalCall, any) ai.Verification {
					return ai.Verification{OK: true, Detail: "recorded"}
				}})
			})
			ctx := context.Background()
			var output strings.Builder
			err = s.Stream(ctx, "u1", ai.ChatRequest{HostID: "h1", UserRole: "admin", ProviderID: "fixture", Model: "fixture", Messages: []ai.ChatMessage{{Role: "user", Content: "用 plan_submit 提交服务变更和验收"}}}, &output)
			if err != nil {
				t.Fatal(err)
			}
			var token string
			for _, line := range strings.Split(output.String(), "\n") {
				var row struct {
					Result struct {
						Token string `json:"confirmationToken"`
					} `json:"result"`
				}
				if strings.HasPrefix(line, "data:") && json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &row) == nil && row.Result.Token != "" {
					token = row.Result.Token
				}
			}
			if token == "" || changes.Load() != 0 || checks.Load() != 0 {
				t.Fatalf("confirmed prematurely or no card: token=%t changes=%d checks=%d", token != "", changes.Load(), checks.Load())
			}
			result, err := s.ConfirmAction(ctx, "u1", "admin", token)
			if err != nil {
				t.Fatal(err)
			}
			rows := result["result"].(map[string]any)["steps"].([]map[string]any)
			if len(rows) != 3 || checks.Load() != 1 || rows[0]["verified"] != true {
				t.Fatalf("steps=%d checks=%d", len(rows), checks.Load())
			}
			if status == 200 {
				if result["status"] != "success" || rows[2]["status"] != "success" || changes.Load() != 2 {
					t.Errorf("positive probe %v", rows)
				}
			} else if result["status"] != "failed" || rows[1]["status"] != "failed" || rows[2]["status"] != "skipped" || changes.Load() != 1 {
				t.Errorf("failed probe %v", rows)
			}
			if _, err := s.ConfirmAction(ctx, "u1", "admin", token); !errors.Is(err, ai.ErrActionNotFound) {
				t.Fatalf("repeated confirmation %v", err)
			}
			t.Logf("http=%d changes=%d probes=%d final_step=%s", status, changes.Load(), checks.Load(), rows[2]["status"])
		})
	}
}
