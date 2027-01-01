package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aitools"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hostmeta"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	_ "modernc.org/sqlite"
)

// Only the model is simulated. The batch must go through the same gateway,
// account handlers and group storage used for individual panel requests.
func TestAIBatchThroughPanelGateway(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	services := NewTestServices()
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "fixture", Enabled: true})
	services.Auth = auth.NewService(store, 0)
	services.HostMeta = hostmeta.NewService(db)
	services.Settings = settings.NewService(gateStore{})
	old, err := services.HostMeta.CreateGroup(ctx, "old", "")
	if err != nil {
		t.Fatal(err)
	}
	obsolete, err := services.HostMeta.CreateGroup(ctx, "obsolete", "")
	if err != nil {
		t.Fatal(err)
	}
	tag, err := services.HostMeta.CreateTag(ctx, "old-tag", "")
	if err != nil {
		t.Fatal(err)
	}
	login, err := services.Settings.LoginPageSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	initialLogin := login.Title
	login.Title = "Test sign in"
	loginJSON, err := json.Marshal(login)
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(services)
	check := func(after bool) {
		t.Helper()
		modules, err := services.Settings.Modules(ctx)
		if err != nil || modules.K8s != after || modules.Plugins || modules.MCP || modules.SSO != after {
			t.Fatalf("after %v, modules=%+v err=%v", after, modules, err)
		}
		tags, err := services.HostMeta.Tags(ctx)
		if err != nil || len(tags) != 1 || (!after && tags[0].ID != tag.ID) || (after && tags[0].Name != "new-tag") {
			t.Fatalf("after %v tags=%v %v", after, tags, err)
		}
		current, e := services.Settings.LoginPageSettings(ctx)
		if e != nil || (!after && current.Title != initialLogin) || (after && current.Title != login.Title) {
			t.Fatalf("after %v title=%q %v", after, current.Title, e)
		}
		groups, err := services.HostMeta.Groups(ctx)
		if err != nil || len(groups) != 2 {
			t.Fatalf("groups %v %v", groups, err)
		}
		names := map[string]string{}
		for _, group := range groups {
			names[group.Name] = group.ID
		}
		if after {
			if names["updated"] != old.ID || names["created"] == "" || names["obsolete"] != "" {
				t.Fatalf("after: %v", names)
			}
		} else if names["old"] != old.ID || names["obsolete"] != obsolete.ID {
			t.Fatalf("before: %v", names)
		}
	}
	input := fmt.Sprintf(`{"title":"主机分组整理","items":[{"operation":"hostgroups.create","body":{"name":"created"}},{"operation":"hostgroups.update","pathParams":{"groupId":%q},"body":{"name":"updated"}},{"operation":"hostgroups.delete","pathParams":{"groupId":%q}},{"operation":"hosttags.create","body":{"name":"new-tag"}},{"operation":"hosttags.delete","pathParams":{"tagId":%q}},{"operation":"settings.system.login.update","body":{"login":%s}},{"operation":"settings.modules.update","body":{"modules":{"k8s":true,"vmlab":false,"mcp":false,"plugins":false,"sso":true,"auditKeep":false}}}]}`, old.ID, obsolete.ID, tag.ID, loginJSON)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []struct{ Function struct{ Name string } }
			Messages []struct{ Role string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		for _, m := range req.Messages {
			if m.Role == "tool" {
				fmt.Fprint(w, `{"choices":[{"message":{"content":"done"},"finish_reason":"stop"}]}`)
				return
			}
		}
		for _, tool := range req.Tools {
			if strings.Contains(tool.Function.Name, "panel_api_batch") {
				fmt.Fprintf(w, `{"choices":[{"message":{"tool_calls":[{"id":"batch","type":"function","function":{"name":%q,"arguments":%q}}]},"finish_reason":"tool_calls"}]}`, tool.Function.Name, input)
				return
			}
		}
		t.Error("batch not selected for Chinese request")
		http.Error(w, "no batch", 400)
	}))
	defer model.Close()
	svc := ai.NewService(db, ai.Config{ProviderID: "fixture", BaseURL: model.URL, APIKey: "fixture", Model: "fixture", AllowHTTP: true, AllowPrivate: true})
	deps := &aitools.Deps{AI: svc, PanelAPI: server.CallAPIAs}
	svc.SetLocalTools(deps.Toolset())
	propose := func() string {
		t.Helper()
		var stream strings.Builder
		err := svc.Stream(ctx, "admin-1", ai.ChatRequest{ProviderID: "fixture", Model: "fixture", UserRole: "admin", Autonomy: "auto", Messages: []ai.ChatMessage{{Role: "user", Content: "批量新增、修改和删除主机分组，更新模块设置"}}}, &stream)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(stream.String(), "\n") {
			var row struct {
				Result struct{ ConfirmationToken, Risk string }
			}
			if strings.HasPrefix(line, "data:") && json.Unmarshal([]byte(line[5:]), &row) == nil && row.Result.ConfirmationToken != "" && row.Result.Risk == "L3" {
				return row.Result.ConfirmationToken
			}
		}
		t.Fatal("missing L3 confirmation")
		return ""
	}
	token := propose()
	check(false)
	svc.RejectAction("admin-1", token)
	if _, err = svc.ConfirmAction(ctx, "admin-1", "admin", token); !errors.Is(err, ai.ErrActionNotFound) {
		t.Fatal("rejected", err)
	}
	check(false)
	// A change by another administrator while waiting invalidates even
	// the earlier group steps. A fresh card still works.
	token = propose()
	previous, err := services.Settings.Modules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changed := previous
	changed.Plugins = true
	if _, err = services.Settings.SaveModules(ctx, changed); err != nil {
		t.Fatal(err)
	}
	stale, err := svc.ConfirmAction(ctx, "admin-1", "admin", token)
	if err != nil || stale["status"] != "failed" || !strings.Contains(fmt.Sprint(stale["error"]), "设置已变更") {
		t.Fatalf("stale approval %v %v", stale, err)
	}
	if current, err := services.Settings.Modules(ctx); err != nil || !current.Plugins {
		t.Fatal("concurrent setting overwritten", err)
	}
	if _, err = services.Settings.SaveModules(ctx, previous); err != nil {
		t.Fatal(err)
	}
	check(false)
	token = propose()
	check(false)
	res, err := svc.ConfirmAction(ctx, "admin-1", "admin", token)
	if err != nil || res["status"] != "success" {
		t.Fatalf("confirmed: %v %v", res, err)
	}
	check(true)
	t.Log("read back hostgroups.create hostgroups.update hostgroups.delete hosttags.create hosttags.delete settings.system.login.update settings.modules.update")
	if _, err = svc.ConfirmAction(ctx, "admin-1", "admin", token); !errors.Is(err, ai.ErrActionNotFound) {
		t.Fatal("replayed", err)
	}
	check(true)
	tags, _ := services.HostMeta.Tags(ctx)
	input = fmt.Sprintf(`{"title":"调整测试标签","items":[{"operation":"hostgroups.create","body":{"name":"auto-group"}},{"operation":"hosttags.update","pathParams":{"tagId":%q},"body":{"name":"auto-tag"}}]}`, tags[0].ID)
	var stream strings.Builder
	err = svc.Stream(ctx, "admin-1", ai.ChatRequest{ProviderID: "fixture", Model: "fixture", UserRole: "admin", PermissionMode: "auto", Autonomy: "auto", Messages: []ai.ChatMessage{{Role: "user", Content: "批量新增分组和修改标签，用 panel_api_batch"}}}, &stream)
	tags, _ = services.HostMeta.Tags(ctx)
	groups, _ := services.HostMeta.Groups(ctx)
	found := false
	for _, g := range groups {
		if g.Name == "auto-group" {
			found = true
		}
	}
	if err != nil || strings.Contains(stream.String(), "confirmation_required") || !found || len(tags) != 1 || tags[0].Name != "auto-tag" {
		t.Fatalf("automatic batch: err=%v found=%v tags=%v stream=%.1200s", err, found, tags, stream.String())
	}
	t.Log("automatic batch read back hostgroups.create and hosttags.update without a confirmation")
}
