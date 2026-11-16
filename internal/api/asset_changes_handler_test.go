package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/changetrack"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type changeHosts struct{}

func (changeHosts) AuthorizeHost(user hosts.User, id string) (hosts.Host, error) {
	if id != "h1" {
		return hosts.Host{}, hosts.ErrDenied
	}
	return hosts.Host{ID: "h1", Name: "web"}, nil
}

func changeCaller(handler *AssetChangesHandler) func(role, method, path, body string) (int, map[string]any) {
	gin.SetMode(gin.TestMode)
	return func(role, method, path, body string) (int, map[string]any) {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "u-" + role, Username: role, Role: role})
			c.Next()
		})
		RegisterAssetChangeRoutes(group, handler)
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		out := map[string]any{}
		_ = json.Unmarshal(recorder.Body.Bytes(), &out)
		return recorder.Code, out
	}
}

func outsideChanges(t *testing.T, log inventory.ChangeLog, at time.Time) []inventory.Change {
	t.Helper()
	ctx := context.Background()
	err := log.Record(ctx, "h1", []inventory.Change{
		{Category: "config", Key: "/etc/ssh/sshd_config", Kind: "changed", Before: "a 1", After: "b 2", Source: changetrack.SourceOutside, Sensitive: true},
		{Category: "config", Key: "/etc/ssh/sshd_config.d/x.conf", Kind: "added", After: "c 3", Source: changetrack.SourceOutside, Sensitive: true},
		{Category: "unit", Key: "nginx.service", Kind: "changed", Source: changetrack.SourcePanel, AuditID: "a1"},
	}, at)
	if err != nil {
		t.Fatal(err)
	}
	changes, _ := log.Query(ctx, inventory.ChangeQuery{HostID: "h1"})
	return changes
}

func changeID(changes []inventory.Change, key string) string {
	for _, change := range changes {
		if change.Key == key {
			return change.ID
		}
	}
	return ""
}

func TestChangeAnswersAndRules(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	log := inventory.NewMemoryChangeLog()
	changes := outsideChanges(t, log, now.Add(-time.Hour))
	reported := 0
	changed := 0
	profile := changetrack.ProfilePersonal
	handler := &AssetChangesHandler{
		Inventory: inventory.NewService(inventory.NewMemoryStore()).WithChangeLog(log), Hosts: changeHosts{},
		CanChange: func(user hosts.User, hostID string) bool { return user.Role != "user" },
		Rules:     &changetrack.MemoryRuleStore{}, Profile: func(context.Context) string { return profile },
		Report: func(ctx context.Context, host hosts.Host, list []inventory.Change, by hosts.User) (string, error) {
			reported = len(list)
			return "sec-1", nil
		},
		Changed: func() { changed++ }, Now: func() time.Time { return now },
	}
	call := changeCaller(handler)
	sshd := changeID(changes, "/etc/ssh/sshd_config")
	path := "/api/v8/hosts/h1/asset-changes/" + sshd + "/ack"

	if code, _ := call("readonly", http.MethodPost, path, `{"answer":"mine"}`); code != http.StatusForbidden {
		t.Fatalf("read-only answered: %d", code)
	}
	if code, _ := call("user", http.MethodPost, path, `{"answer":"mine"}`); code != http.StatusForbidden {
		t.Fatalf("a user without operate rights answered: %d", code)
	}
	if code, _ := call("admin", http.MethodPost, "/api/v8/hosts/h2/asset-changes/"+sshd+"/ack", `{"answer":"mine"}`); code != http.StatusForbidden {
		t.Fatalf("answered through another host: %d", code)
	}
	if code, _ := call("admin", http.MethodPost, path, `{"answer":"maybe"}`); code != http.StatusBadRequest {
		t.Fatalf("bad answer: %d", code)
	}
	panel := changeID(changes, "nginx.service")
	if code, _ := call("admin", http.MethodPost, "/api/v8/hosts/h1/asset-changes/"+panel+"/ack", `{"answer":"mine"}`); code != http.StatusNotFound {
		t.Fatalf("a panel change was answerable: %d", code)
	}
	profile = changetrack.ProfileBusiness
	if code, body := call("admin", http.MethodPost, path, `{"answer":"mine"}`); code != http.StatusBadRequest || body["message"] != "请写一句改动原因" {
		t.Fatalf("business without a reason: %d %v", code, body)
	}
	code, body := call("admin", http.MethodPost, path, `{"answer":"not_mine"}`)
	if code != http.StatusOK || body["securityEventId"] != "sec-1" || reported != 2 || changed != 1 {
		t.Fatalf("not mine: %d %v reported %d changed %d", code, body, reported, changed)
	}
	if list := body["changes"].([]any); len(list) != 2 {
		t.Fatalf("the change found with it was not answered too: %v", list)
	}
	if code, _ := call("admin", http.MethodPost, path, `{"answer":"mine","note":"me"}`); code != http.StatusConflict {
		t.Fatalf("answered twice: %d", code)
	}
	if pending, _ := log.Pending(context.Background(), now.Add(-24*time.Hour)); len(pending) != 0 {
		t.Fatalf("still pending: %+v", pending)
	}

	if code, _ := call("admin", http.MethodPost, "/api/v8/hosts/h1/change-ignore-rules", `{"category":"nope"}`); code != http.StatusBadRequest {
		t.Fatalf("bad rule saved: %d", code)
	}
	if code, _ := call("readonly", http.MethodPost, "/api/v8/hosts/h1/change-ignore-rules", `{"category":"cron"}`); code != http.StatusForbidden {
		t.Fatalf("read-only added a rule: %d", code)
	}
	code, body = call("admin", http.MethodPost, "/api/v8/hosts/h1/change-ignore-rules", `{"category":"config","pattern":"/etc/nginx/*"}`)
	if code != http.StatusOK {
		t.Fatalf("rule: %d %v", code, body)
	}
	id := body["rule"].(map[string]any)["id"].(string)
	if code, body := call("readonly", http.MethodGet, "/api/v8/hosts/h1/change-ignore-rules", ""); code != http.StatusOK || len(body["rules"].([]any)) != 1 {
		t.Fatalf("rules: %d %v", code, body)
	}
	if code, _ := call("admin", http.MethodDelete, "/api/v8/hosts/h1/change-ignore-rules/missing", ""); code != http.StatusNotFound {
		t.Fatalf("deleted a missing rule: %d", code)
	}
	if code, _ := call("admin", http.MethodDelete, "/api/v8/hosts/h1/change-ignore-rules/"+id, ""); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
}

func TestStateDiffComparesTwoTimes(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	ctx := context.Background()
	log := inventory.NewMemoryChangeLog()
	store := inventory.NewMemoryStore()
	service := inventory.NewService(store).WithChangeLog(log)
	if err := store.Replace(ctx, "h1", []inventory.Item{{Category: inventory.StateCategory, Key: "listen", Value: `{"tcp:0.0.0.0:22":"sshd","tcp:0.0.0.0:8080":"python3"}`}}); err != nil {
		t.Fatal(err)
	}
	if err := log.Record(ctx, "h1", []inventory.Change{{Category: "listen", Key: "tcp:0.0.0.0:8080", Kind: "added", After: "python3", Source: changetrack.SourceOutside}}, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	call := changeCaller(&AssetChangesHandler{Inventory: service, Hosts: changeHosts{}, Now: func() time.Time { return now }})
	code, body := call("readonly", http.MethodGet, "/api/v8/hosts/h1/state-diff", "")
	if code != http.StatusOK {
		t.Fatalf("diff: %d %v", code, body)
	}
	differences := body["differences"].([]any)
	if len(differences) != 1 || differences[0].(map[string]any)["key"] != "tcp:0.0.0.0:8080" {
		t.Fatalf("differences: %v", differences)
	}
	if code, _ := call("readonly", http.MethodGet, "/api/v8/hosts/h1/state-diff?from=2026-11-16T09:00:00Z&to=2026-11-16T08:00:00Z", ""); code != http.StatusBadRequest {
		t.Fatalf("reversed times accepted: %d", code)
	}
	if code, _ := call("readonly", http.MethodGet, "/api/v8/hosts/h1/state-diff?from=2026-11-16T09:00:00Z&to=2026-11-16T09:30:00Z", ""); code != http.StatusOK {
		t.Fatalf("an hour without changes: %d", code)
	}
	if code, _ := call("readonly", http.MethodGet, "/api/v8/hosts/h2/state-diff", ""); code != http.StatusForbidden {
		t.Fatalf("another host: %d", code)
	}
}

func TestAlertEvidenceStartsWithRecentChanges(t *testing.T) {
	if line := recentChangesEvidence(nil); line.Title != "此前 30 分钟没有发现改动" || line.ID != "E0" {
		t.Fatalf("no changes: %+v", line)
	}
	at := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	line := recentChangesEvidence([]inventory.Change{
		{Category: "config", Key: "/etc/nginx/nginx.conf", Kind: "changed", Source: changetrack.SourceOutside, ChangedAt: at},
		{Category: "unit", Key: "nginx.service", Kind: "changed", Source: changetrack.SourcePanel, ChangedAt: at},
	})
	if !strings.Contains(line.Title, "其中 1 项在面板外") || !strings.Contains(line.Detail, "/etc/nginx/nginx.conf changed [面板外") || strings.Contains(line.Detail, "nginx.service changed [") {
		t.Fatalf("changes: %+v", line)
	}
}
