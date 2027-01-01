package aitools

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestBatchApprovalAndReceipts(t *testing.T) {
	for _, test := range []string{"automatic", "success", "businessFailure", "empty", "nullBody", "emptyObject", "nestedError", "queuedTask", "queuedDeployment", "pendingRun", "nestedJob", "doneTask", "noContent", "partial", "redirect", "malformed", "async", "deny", "reject", "role", "scope", "invalid", "duplicate", "invalidBody", "conflict", "nested", "tooMany", "long"} {
		t.Run(test, func(t *testing.T) {
			ctx := context.Background()
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			items := []any{
				map[string]any{"operation": "hostgroups.create", "body": map[string]any{"name": "alpha"}},
				map[string]any{"operation": "hostgroups.update", "pathParams": map[string]any{"groupId": "group-2"}, "body": map[string]any{"name": "beta"}},
				map[string]any{"operation": "hostgroups.delete", "pathParams": map[string]any{"groupId": "group-3"}},
			}
			if test == "automatic" {
				items = items[:2]
			}
			if test == "scope" {
				items[2] = map[string]any{"operation": "database.create", "pathParams": map[string]any{"hostId": "h2"}, "body": map[string]any{"database": "sample", "engine": "mysql", "credentialId": "id"}}
			}
			if test == "invalid" {
				items[2] = map[string]any{"operation": "hostgroups.delete"}
			}
			if test == "duplicate" {
				items[2] = items[1]
			}
			if test == "invalidBody" {
				items[2] = map[string]any{"operation": "hostgroups.update", "pathParams": map[string]any{"groupId": "group-2"}, "body": map[string]any{"bad": "test"}}
			}
			if test == "conflict" {
				items[2] = map[string]any{"operation": "hostgroups.create", "body": map[string]any{"name": "other", "hostId": "h1"}}
			}
			if test == "nested" {
				items[2] = map[string]any{"operation": "users.groups.set", "pathParams": map[string]any{"userId": "u2"}, "body": map[string]any{"groupIds": []any{"g2"}, "grants": []any{map[string]any{"hostId": "h2"}}}}
			}
			if test == "tooMany" {
				for len(items) < 21 {
					items = append(items, map[string]any{"operation": "hostgroups.create", "body": map[string]any{"name": fmt.Sprint(len(items))}})
				}
			}
			if test == "long" {
				for i := 3; i < 20; i++ {
					items = append(items, map[string]any{"operation": "hostgroups.create", "body": map[string]any{"name": fmt.Sprint(i)}})
				}
			}
			raw, _ := json.Marshal(map[string]any{"items": items, "title": "分组变更"})
			turns := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Tools []struct{ Function struct{ Name string } }
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				var name string
				for _, v := range req.Tools {
					if strings.Contains(v.Function.Name, "panel_api_batch") {
						name = v.Function.Name
					}
				}
				if name == "" {
					t.Error("missing batch schema")
					http.Error(w, "no tool", 400)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				turns++
				if turns > 1 {
					fmt.Fprint(w, `{"choices":[{"message":{"content":"done"},"finish_reason":"stop"}]}`)
					return
				}
				fmt.Fprintf(w, `{"choices":[{"message":{"tool_calls":[{"id":"one","type":"function","function":{"name":%q,"arguments":%q}}]},"finish_reason":"tool_calls"}]}`, name, string(raw))
			}))
			defer server.Close()
			s := ai.NewService(db, ai.Config{ProviderID: "fixture", BaseURL: server.URL, APIKey: "fixture", Model: "fixture", AllowHTTP: true, AllowPrivate: true})
			blocked := false
			var calls []string
			deps := &Deps{AI: s, HostAccess: func(_ context.Context, id string) string {
				if id == "h2" && blocked {
					return ai.HostAIReadOnly
				}
				return ai.HostAIFull
			}, PanelAPI: func(_ context.Context, uid, method, path string, q url.Values, b []byte) (int, []byte, error) {
				if uid != "u1" {
					t.Error("actor changed")
				}
				calls = append(calls, method+" "+path)
				if len(calls) == 2 {
					switch test {
					case "empty":
						return 200, nil, nil
					case "nullBody":
						return 200, []byte(`null`), nil
					case "emptyObject":
						return 200, []byte(`{}`), nil
					case "nestedError":
						return 200, []byte(`{"success":true,"items":[{"error":"incomplete"}]}`), nil
					case "queuedDeployment":
						return 201, []byte(`{"success":true,"deployment":{"taskId":"d","status":"running"}}`), nil
					case "pendingRun":
						return 200, []byte(`{"success":true,"run":{"id":"r","status":"pending"}}`), nil
					case "queuedTask":
						return 200, []byte(`{"success":true,"task":{"id":"t","status":"queued"}}`), nil
					case "nestedJob":
						return 200, []byte(`{"success":true,"items":[{"job":{"id":"j","state":"running"}}]}`), nil
					case "doneTask":
						return 200, []byte(`{"success":true,"task":{"id":"t","status":"done"}}`), nil
					case "noContent":
						return 204, nil, nil
					}
					if test == "partial" {
						return 200, []byte(`{"success":true,"results":[{"ok":true},{"ok":false}]}`), nil
					}
					if test == "redirect" {
						return 302, []byte(`{"success":true}`), nil
					}
					if test == "malformed" {
						return 200, []byte("invalid JSON"), nil
					}
					if test == "businessFailure" {
						return 200, []byte(`{"success":false}`), nil
					}
					if test == "async" {
						return 202, []byte(`{"taskId":"pending-test"}`), nil
					}
				}
				return 200, []byte(`{"success":true}`), nil
			}}
			s.SetLocalTools(deps.Toolset())
			buf := new(strings.Builder)
			err = s.Stream(ctx, "u1", ai.ChatRequest{ProviderID: "fixture", Model: "fixture", UserRole: "admin", Autonomy: "auto", Messages: []ai.ChatMessage{{Role: "user", Content: "批量新增修改删除主机分组，用 panel_api_batch"}}}, buf)
			var token, summary, risk string
			var preview []ai.PanelPreviewStep
			for _, line := range strings.Split(buf.String(), "\n") {
				var row struct {
					Result struct {
						ConfirmationToken, Summary, Risk string
						Preview                          []ai.PanelPreviewStep
					}
				}
				if strings.HasPrefix(line, "data:") && json.Unmarshal([]byte(line[5:]), &row) == nil && row.Result.ConfirmationToken != "" {
					token = row.Result.ConfirmationToken
					summary = row.Result.Summary
					risk = row.Result.Risk
					preview = row.Result.Preview
				}
			}
			if test == "automatic" {
				if err != nil || token != "" || len(calls) != 2 || !strings.Contains(buf.String(), "autoApproved") {
					t.Fatalf("auto batch writes=%d approval=%t err=%v", len(calls), token != "", err)
				}
				return
			}
			if len(calls) != 0 {
				t.Fatal("writes before confirmation", calls)
			}
			if test == "duplicate" || test == "invalid" || test == "tooMany" || test == "invalidBody" || test == "conflict" {
				if token != "" {
					t.Fatal("invalid preview")
				}
				return
			}
			if err != nil || token == "" || !strings.Contains(summary, "group-2") || !strings.Contains(summary, "alpha") {
				t.Fatalf("preview err=%v token=%v summary=%q", err, token != "", summary)
			}
			if test == "success" && (len(preview) != 3 || preview[2].Risk != "L3" || !strings.Contains(preview[1].Detail, "group-2")) {
				t.Fatalf("incomplete approval %#v", preview)
			}
			if test != "scope" && test != "nested" && risk != "L3" {
				t.Fatalf("deletion risk %s", risk)
			}
			if test == "deny" {
				if _, err = s.ConfirmAction(ctx, "other", "admin", token); err == nil {
					t.Fatal("other actor")
				}
			}
			if test == "reject" {
				s.RejectAction("u1", token)
			}
			if test == "scope" || test == "nested" {
				blocked = true
			}
			role := "admin"
			if test == "role" {
				role = "member"
			}
			res, err := s.ConfirmAction(ctx, "u1", role, token)
			if test == "nested" || test == "scope" || test == "reject" || test == "role" {
				if len(calls) != 0 || err == nil && res["status"] == "success" {
					t.Fatal("unapproved write", calls, res)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			steps := res["result"].(map[string]any)["steps"].([]map[string]any)
			if len(steps) != len(items) {
				t.Fatal(len(steps))
			}
			if (test == "queuedTask" || test == "nestedJob" || test == "queuedDeployment" || test == "pendingRun" || test == "async") && steps[1]["pending"] != true {
				t.Fatalf("missing pending marker %v", steps[1])
			}
			if test == "businessFailure" {
				retry := res["result"].(map[string]any)["remaining"].(map[string]any)["steps"].([]map[string]any)
				if len(retry) != 1 || arg(asMap(retry[0]["arguments"]), "operation") != "hostgroups.delete" {
					t.Fatal("replayed an attempted operation")
				}
				name, card, err := s.PrepareRetryAction(ctx, "u1", "admin", "", "", "retry", []any{retry[0]})
				if err != nil || name != "panel_api_call" || card["risk"] != "L3" || len(calls) != 2 {
					t.Fatalf("retry %v %s", err, name)
				}
			}
			switch test {
			case "partial", "redirect", "malformed", "async", "businessFailure", "empty", "nullBody", "emptyObject", "nestedError", "queuedTask", "queuedDeployment", "pendingRun", "nestedJob":
				if len(calls) != 2 || steps[1]["status"] != "failed" || steps[2]["status"] != "skipped" || res["status"] != "failed" {
					t.Fatal(calls, steps)
				}
			default:
				if len(calls) != len(items) || strings.Join(calls[:3], ",") != "POST /api/v8/host-groups,PUT /api/v8/host-groups/group-2,DELETE /api/v8/host-groups/group-3" || res["status"] != "success" {
					t.Fatal(calls, steps)
				}
			}
			if _, err = s.ConfirmAction(ctx, "u1", "admin", token); !errors.Is(err, ai.ErrActionNotFound) {
				t.Fatal("confirmation replay", err)
			}
			t.Logf("writes=%d status=%v", len(calls), res["status"])
		})
	}
}

func TestPanelDirectorySettingsAndRole(t *testing.T) {
	d := &Deps{definitions: true}
	ctx := context.Background()
	for _, role := range []string{"admin", "member", "readonly", "auditor", "user"} {
		query := map[string]any{"access": "write", "module": "设置", "method": "PUT"}
		result, err := d.apiCatalog(ctx, ai.LocalCall{UserID: "actor", Role: role, Arguments: query})
		if err != nil {
			t.Fatal(err)
		}
		m := result.(map[string]any)
		n, _ := m["total"].(int)
		if role != "admin" && n != 0 {
			t.Fatalf("%s has %d writes", role, n)
		}
		if role == "admin" {
			found := false
			for _, op := range m["operations"].([]map[string]any) {
				if op["method"] != "PUT" || op["approval"] != "admin" || op["readOnly"] != false {
					t.Fatal(op)
				}
				if op["operation"] == "settings.heartbeat.update" {
					found = true
				}
			}
			if !found {
				t.Error("missing heartbeat setting")
			}
		}
	}
}

func TestPanelShortcutApprovals(t *testing.T) {
	d := &Deps{definitions: true}
	for _, role := range []string{"admin", "member", "user", "readonly", "auditor"} {
		count := 0
		for _, tool := range d.Toolset()(context.Background(), "u", role, "h", "ai") {
			if !tool.ReadOnly && panelMutation(tool.Name) {
				count++
				if role != "admin" || !tool.AdminApproval || !tool.AlwaysAsk {
					t.Errorf("unprotected %s for %s", tool.Name, role)
				}
			}
		}
		if role == "admin" && count < 10 {
			t.Errorf("panel shortcuts missing: %d", count)
		}
	}
}

func TestPanelSettingsBoundaries(t *testing.T) {
	d := &Deps{}
	ctx := context.Background()
	base := map[string]any{"auditKeep": false, "k8s": true, "vmlab": false, "plugins": false, "sso": true, "mcp": false}
	for _, tc := range []struct {
		op    string
		body  map[string]any
		valid bool
	}{
		{"settings.modules.update", map[string]any{"modules": base}, true},
		{"settings.modules.update", map[string]any{"modules": map[string]any{"k8s": true}}, false},
		{"settings.panel.update", map[string]any{"monitorInterval": 10}, false},
		{"settings.heartbeat.update", map[string]any{"enabled": true, "url": ""}, false},
		{"settings.heartbeat.update", map[string]any{"enabled": true, "url": "https://monitor.invalid/ping?token=private"}, false},
		{"settings.heartbeat.update", map[string]any{"enabled": false, "url": ""}, true},
		{"settings.system.login.update", map[string]any{"login": map[string]any{"notice": "maintenance"}}, false},
		{"hosts.asset-changes.ack", map[string]any{}, false},
		{"hostgroups.create", map[string]any{"name": 123}, false},
		{"users.groups.set", map[string]any{"groupIds": []any{1}}, false},
	} {
		summary, _, err := d.prepareAPICall(ctx, ai.LocalCall{UserID: "admin", Role: "admin", Arguments: map[string]any{"operation": tc.op, "body": tc.body}})
		if (err == nil) != tc.valid || strings.Contains(summary, "private") {
			t.Errorf("%s valid=%v err=%v", tc.op, tc.valid, err)
		}
	}
	d.PanelAPI = func(context.Context, string, string, string, url.Values, []byte) (int, []byte, error) {
		return 200, []byte(`{"success":true,"enabled":true,"url":"https://monitor.invalid/private","error":"private"}`), nil
	}
	out, err := d.apiCall(ctx, ai.LocalCall{UserID: "u", Role: "admin", Arguments: map[string]any{"operation": "settings.heartbeat"}}, true)
	if err != nil || strings.Contains(fmt.Sprint(out), "private") || !strings.Contains(fmt.Sprint(out), "configured:true") {
		t.Fatal(out, err)
	}
}

func TestMemberFirewallPreviewCannotDispatch(t *testing.T) {
	calls := 0
	tool := previewFirewall(ai.LocalTool{Name: "fw_change", Prepare: func(context.Context, ai.LocalCall) (string, map[string]any, error) { return "preview", nil, nil }, Run: func(context.Context, ai.LocalCall) (any, error) { calls++; return nil, nil }})
	res, err := tool.Run(context.Background(), ai.LocalCall{Role: "member"})
	if !tool.ReadOnly || err != nil || calls != 0 || res.(map[string]any)["executed"] != false {
		t.Fatal(res, err, calls)
	}
}

func TestPanelPageOperations(t *testing.T) {
	d := &Deps{definitions: true}
	for _, tc := range []struct{ page, op string }{
		{"通知", "notifications.channels.update"}, {"服务", "services.unit.save"}, {"进程", "hosts.operations"}, {"传输", "transfers.create"}, {"主机分组", "hostgroups.create"}, {"主机标签", "hosttags.create"}, {"compose", "compose.save"}, {"模块开关", "settings.modules.update"}, {"部署", "gitdeploy.update"}, {"监控", "aiops.settings.save"},
	} {
		for _, role := range []string{"admin", "member"} {
			got, err := d.apiCatalog(context.Background(), ai.LocalCall{Role: role, UserID: "u", Arguments: map[string]any{"module": tc.page, "access": "write"}})
			if err != nil {
				t.Fatal(err)
			}
			items, _ := got.(map[string]any)["operations"].([]map[string]any)
			found := false
			for _, op := range items {
				if role != "admin" || op["approval"] != "admin" {
					t.Fatalf("unexpected route %v", op)
				}
				if op["operation"] == tc.op {
					found = true
				}
			}
			if role == "admin" && !found {
				t.Errorf("%s lacks %s", tc.page, tc.op)
			}
		}
	}
}

func BenchmarkPanelBatchPreflight(b *testing.B) {
	d := &Deps{}
	ctx := context.Background()
	calls := make([]ai.LocalCall, 20)
	for i := range calls {
		calls[i] = ai.LocalCall{UserID: "u", Role: "admin", Arguments: map[string]any{"operation": "hostgroups.update", "pathParams": map[string]any{"groupId": fmt.Sprint(i)}, "body": map[string]any{"name": fmt.Sprintf("group-%d", i)}}}
	}
	_ = panelCatalog()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, call := range calls {
			if _, _, err := d.prepareAPICall(ctx, call); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func TestPageDirectoryHasNoStaleEntries(t *testing.T) {
	for page, prefixes := range pageOperationPrefixes {
		for _, prefix := range prefixes {
			if len(filterPageOperations(panelCatalog(), []string{prefix}).operations) == 0 {
				t.Errorf("%s has stale prefix %s", page, prefix)
			}
		}
	}
}

func TestPanelFrozenParametersAndHiddenEntrance(t *testing.T) {
	d := &Deps{}
	body := map[string]any{"name": "before"}
	call := ai.LocalCall{UserID: "admin", Role: "admin", Arguments: map[string]any{"operation": "hostgroups.create", "body": body}}
	_, snapshot, err := d.prepareAPICall(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	body["name"] = "after"
	if objectArg(snapshot, "body")["name"] != "before" {
		t.Fatal("approved target changed")
	}
	d.PanelAPI = func(_ context.Context, _, method, _ string, _ url.Values, _ []byte) (int, []byte, error) {
		if method != "GET" {
			t.Fatal("unexpected write")
		}
		return 200, []byte(`{"success":true,"policy":{"entrancePath":"/private"}}`), nil
	}
	call.Arguments = map[string]any{"operation": "settings.security.update", "body": map[string]any{"policy": map[string]any{}}}
	if _, _, err = d.prepareAPICall(context.Background(), call); err == nil || !strings.Contains(err.Error(), "专用页面") {
		t.Fatal(err)
	}
}

func TestPanelCatalogDiscoveryAcrossAllRoutes(t *testing.T) {
	c := panelCatalog()
	d := &Deps{definitions: true}
	ctx := context.Background()
	for name, op := range c.operations {
		access := "write"
		if readOperation(op) {
			access = "read"
		}
		got, err := d.apiCatalog(ctx, ai.LocalCall{UserID: "u", Role: "admin", Arguments: map[string]any{"query": name, "method": op.Method, "access": access}})
		if err != nil {
			t.Fatal(name, err)
		}
		rows, _ := got.(map[string]any)["operations"].([]map[string]any)
		found := false
		for _, row := range rows {
			if row["operation"] == name && row["path"] == op.Path && row["method"] == op.Method && (access == "read" || row["approval"] == "admin") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("failed to discover %s", name)
		}
	}
	if !t.Failed() {
		t.Logf("resolved %d catalog operations without dispatch", len(c.operations))
	}
}

func TestPanelCallbackRedactionAndNoWriteBack(t *testing.T) {
	d := &Deps{PanelAPI: func(_ context.Context, _, method, _ string, _ url.Values, _ []byte) (int, []byte, error) {
		if method != "GET" {
			t.Fatal("unexpected mutation")
		}
		return 200, []byte(`{"success":true,"channels":[{"id":"a","url":"https://private.invalid/key","smtpPassword":"private"}]}`), nil
	}}
	call := ai.LocalCall{UserID: "u", Role: "admin", Arguments: map[string]any{"operation": "notifications.channels"}}
	out, err := d.apiCall(context.Background(), call, true)
	if err != nil || strings.Contains(fmt.Sprint(out), "private") {
		t.Fatal(out, err)
	}
	call.Arguments = map[string]any{"operation": "notifications.channels.update", "body": map[string]any{"channels": []any{map[string]any{"id": "a", "url": "[已隐藏]"}}}}
	if _, _, err := d.prepareAPICall(context.Background(), call); err == nil {
		t.Fatal("redacted marker was approved")
	}
}

func TestPanelApprovalBoundToSettings(t *testing.T) {
	for op, field := range settingsSnapshotKeys {
		t.Run(op, func(t *testing.T) {
			user := ai.LocalCall{UserID: "u", Role: "admin"}
			current := map[string]any{"success": true, field: map[string]any{"field": "old"}}
			switch field {
			case "heartbeat":
				current = map[string]any{"success": true, "enabled": true, "url": "https://example.invalid/private"}
			case "channels":
				current[field] = []any{map[string]any{"id": "c", "name": "old"}}
			}
			writes := 0
			d := &Deps{PanelAPI: func(_ context.Context, _, method, _ string, _ url.Values, body []byte) (int, []byte, error) {
				if method != "GET" {
					writes++
					if strings.Contains(string(body), settingsVersionKey) {
						t.Fatal("internal version reached handler")
					}
				}
				b, _ := json.Marshal(current)
				return 200, b, nil
			}}
			ctx := context.Background()
			operation := panelCatalog().operations[op]
			a, e := d.currentSettingsVersion(ctx, user.UserID, operation)
			if e != nil || a == "" {
				t.Fatal(e)
			}
			current["runtime"] = "another value"
			current["lastAt"] = "later"
			if b, e := d.currentSettingsVersion(ctx, user.UserID, operation); e != nil || b != a {
				t.Fatal("volatile state invalidated preview", e)
			}
			if field == "heartbeat" {
				current["enabled"] = false
			} else if field == "channels" {
				current[field] = []any{}
			} else {
				current[field] = map[string]any{"field": "new"}
			}
			user.Arguments = map[string]any{"operation": op, settingsVersionKey: a}
			if _, err := d.apiCall(ctx, user, false); !errors.Is(err, errSettingsChanged) || writes != 0 {
				t.Fatal("stale card", err, writes)
			}
			if _, _, err := d.prepareAPICall(ctx, user); !errors.Is(err, ai.ErrActionDenied) {
				t.Fatal("accepted user version", err)
			}
		})
	}
}

func TestSiteMoveChecksBothHosts(t *testing.T) {
	for _, id := range []string{"src", "dest"} {
		d := &Deps{HostAccess: func(_ context.Context, target string) string {
			if id == target {
				return ai.HostAIReadOnly
			}
			return ai.HostAIFull
		}}
		call := ai.LocalCall{UserID: "u", Role: "admin", Arguments: map[string]any{"operation": "siteMove", "body": map[string]any{"action": "start", "request": map[string]any{"sourceHost": "src", "targetHost": "dest", "domain": "example.invalid"}}}}
		if _, _, err := d.prepareAPICall(context.Background(), call); err == nil {
			t.Fatalf("allowed read-only host %s", id)
		}
	}
}

func TestPanelActionSpecificArguments(t *testing.T) {
	d := &Deps{HostAccess: func(context.Context, string) string { return ai.HostAIFull }}
	for _, test := range []struct {
		op         string
		path, body map[string]any
		allowed    bool
	}{
		{"gitdeploy.deploy", map[string]any{"appId": "a"}, nil, true},
		{"hostgroups.delete", map[string]any{"groupId": "g"}, nil, true},
		{"hostgroups.delete", map[string]any{"groupId": "g"}, map[string]any{"unknown": "x"}, false},
		{"wireguard", map[string]any{"hostId": "h"}, map[string]any{"action": "addPeer"}, false},
	} {
		args := map[string]any{"operation": test.op, "pathParams": test.path}
		if test.body != nil {
			args["body"] = test.body
		}
		if _, _, err := d.prepareAPICall(context.Background(), ai.LocalCall{UserID: "u", Role: "admin", Arguments: args}); (err == nil) != test.allowed {
			t.Fatal(test.op, test.allowed, err)
		}
	}
}
