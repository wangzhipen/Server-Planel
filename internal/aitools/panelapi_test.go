package aitools

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestPanelCatalogCoversModulesButNotSecrets(t *testing.T) {
	catalog := panelCatalog()
	for _, module := range []string{"database", "hosts", "sitessl", "cron", "docker", "backup", "software", "security"} {
		if len(catalog.modules[module]) == 0 {
			t.Fatalf("module %s has no operations", module)
		}
	}
	for _, module := range []string{"account", "credential", "mcp", "ai", "session"} {
		if len(catalog.modules[module]) != 0 {
			t.Fatalf("module %s must not be reachable", module)
		}
	}
	for name, operation := range catalog.operations {
		if excludedPath.MatchString(operation.Path) {
			t.Fatalf("%s (%s) should be excluded", name, operation.Path)
		}
	}
	if len(catalog.operations) < 200 {
		t.Fatalf("only %d operations", len(catalog.operations))
	}
	if risk := operationRisk(catalog.operations["database.delete"], nil); risk != "L3" {
		t.Fatalf("database.delete risk %s", risk)
	}
	if risk := operationRisk(catalog.operations["database.create"], nil); risk != "L2" {
		t.Fatalf("database.create risk %s", risk)
	}
	if risk := operationRisk(catalog.operations["database.databases"], nil); risk != "L1" {
		t.Fatalf("database.databases risk %s", risk)
	}
}

type recordedCall struct {
	user, method, path string
	query              url.Values
	body               string
}

func panelAPITestDeps(access string, calls *[]recordedCall) *Deps {
	return &Deps{
		HostAccess: func(context.Context, string) string { return access },
		PanelAPI: func(_ context.Context, userID, method, path string, query url.Values, body []byte) (int, []byte, error) {
			*calls = append(*calls, recordedCall{userID, method, path, query, string(body)})
			return 200, []byte(`{"success":true,"items":[{"name":"app","credentialId":"cred-1","password":"hunter2"}]}`), nil
		},
	}
}

func TestPanelAPIReadAndCallResolveRoutesAndHideSecrets(t *testing.T) {
	var calls []recordedCall
	deps := panelAPITestDeps(ai.HostAIFull, &calls)
	call := ai.LocalCall{UserID: "u1", Role: "admin", HostID: "host-1", Arguments: map[string]any{"operation": "database.databases"}}
	result, err := deps.apiCall(context.Background(), call, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].method != "GET" || calls[0].path != "/api/v8/hosts/host-1/database/databases" || calls[0].user != "u1" {
		t.Fatalf("calls=%+v", calls)
	}
	data, _ := json.Marshal(result)
	if strings.Contains(string(data), "hunter2") || !strings.Contains(string(data), "cred-1") {
		t.Fatalf("result=%s", data)
	}

	// Reads and writes must use the matching tool.
	if _, err := deps.apiCall(context.Background(), ai.LocalCall{UserID: "u1", HostID: "host-1", Arguments: map[string]any{"operation": "database.create"}}, true); err == nil {
		t.Fatal("panel_api_read ran a POST")
	}
	if _, err := deps.apiCall(context.Background(), ai.LocalCall{UserID: "u1", HostID: "host-1", Arguments: map[string]any{"operation": "database.databases"}}, false); err == nil {
		t.Fatal("panel_api_call ran a GET")
	}
	// Unknown operations and missing path parameters are reported, not guessed.
	if _, err := deps.apiCall(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"operation": "account.password"}}, false); err == nil {
		t.Fatal("excluded operation was callable")
	}
	if _, err := deps.apiCall(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"operation": "database.databases"}}, true); err == nil || !strings.Contains(err.Error(), "hostId") {
		t.Fatalf("missing hostId: %v", err)
	}

	write := ai.LocalCall{UserID: "u1", Role: "admin", HostID: "host-1", Arguments: map[string]any{"operation": "database.create", "body": map[string]any{"engine": "mysql", "credentialId": "id", "database": "shop", "password": "s3cret"}, "reason": "新站点需要数据库"}}
	summary, _, err := deps.prepareAPICall(context.Background(), write)
	if err != nil || strings.Contains(summary, "s3cret") || !strings.Contains(summary, "POST /api/v8/hosts/host-1/database/databases") || !strings.Contains(summary, "新站点需要数据库") {
		t.Fatalf("summary=%q err=%v", summary, err)
	}
	if _, err := deps.apiCall(context.Background(), write, false); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || calls[2].method != "GET" || calls[2].query.Get("credentialId") != "id" || calls[2].query.Has("password") {
		t.Fatalf("missing scoped read-back: %v", calls)
	}
	if last := calls[len(calls)-2]; last.method != "POST" || !strings.Contains(last.body, `"shop"`) {
		t.Fatalf("write call=%+v", last)
	}
}

func TestPanelAPIHonoursHostAIAccess(t *testing.T) {
	var calls []recordedCall
	write := ai.LocalCall{UserID: "u1", Role: "admin", HostID: "host-1", Arguments: map[string]any{"operation": "database.create", "body": map[string]any{"engine": "mysql", "credentialId": "id", "database": "shop"}}}
	read := ai.LocalCall{UserID: "u1", HostID: "host-1", Arguments: map[string]any{"operation": "database.databases"}}

	readOnly := panelAPITestDeps(ai.HostAIReadOnly, &calls)
	if _, err := readOnly.apiCall(context.Background(), read, true); err != nil {
		t.Fatalf("read on a read-only host: %v", err)
	}
	if _, err := readOnly.apiCall(context.Background(), write, false); err == nil {
		t.Fatal("write on a read-only host was allowed")
	}
	off := panelAPITestDeps(ai.HostAIOff, &calls)
	if _, err := off.apiCall(context.Background(), read, true); err == nil {
		t.Fatal("read on an AI-off host was allowed")
	}
	if len(calls) != 1 {
		t.Fatalf("refused calls reached the panel: %+v", calls)
	}
}

func TestPanelAPIToolsetByRole(t *testing.T) {
	var calls []recordedCall
	deps := panelAPITestDeps(ai.HostAIFull, &calls)
	names := func(role string) string {
		out := []string{}
		for _, tool := range deps.Toolset()(context.Background(), "u1", role, "", "") {
			out = append(out, tool.Name)
		}
		return strings.Join(out, ",")
	}
	if admin := names("admin"); !strings.Contains(admin, "panel_api_call") || !strings.Contains(admin, "panel_api_read") {
		t.Fatalf("admin tools: %s", admin)
	}
	if viewer := names("readonly"); strings.Contains(viewer, "panel_api_call") || !strings.Contains(viewer, "panel_api_read") {
		t.Fatalf("read-only tools: %s", viewer)
	}
}
