package aitools

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
)

type apiRequest struct {
	user, method, path string
	query              url.Values
	body               map[string]any
}

// moduleDeps answers the panel routes the module tools use and records
// every request.
func moduleDeps(access map[string]string) (*Deps, *[]apiRequest) {
	deps := everyDeps()
	requests := &[]apiRequest{}
	deps.HostAccess = func(_ context.Context, hostID string) string {
		if value, ok := access[hostID]; ok {
			return value
		}
		return ai.HostAIFull
	}
	deps.PanelAPI = func(_ context.Context, userID, method, path string, query url.Values, body []byte) (int, []byte, error) {
		request := apiRequest{user: userID, method: method, path: path, query: query}
		_ = json.Unmarshal(body, &request.body)
		*requests = append(*requests, request)
		switch {
		case strings.HasSuffix(path, "/database/connection"):
			if strings.HasPrefix(path, "/api/v8/hosts/empty/") {
				return 200, []byte(`{"success":true,"connection":null}`), nil
			}
			return 200, []byte(`{"success":true,"connection":{"credentialId":"cred-1","username":"root","port":3307}}`), nil
		case strings.HasSuffix(path, "/database/sql"):
			return 200, []byte(`{"success":true,"rows":[["1"]],"password":"hunter2"}`), nil
		case strings.Contains(path, "/vmlab/instances/missing/"):
			return 404, []byte(`{"success":false,"message":"instance not found"}`), nil
		}
		return 200, []byte(`{"success":true}`), nil
	}
	return deps, requests
}

func moduleTool(t *testing.T, deps *Deps, role, name string) ai.LocalTool {
	t.Helper()
	for _, tool := range deps.Toolset()(context.Background(), "u1", role, "", "") {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("%s is not offered to %s", name, role)
	return ai.LocalTool{}
}

func TestDBQueryRunsReadOnlyWithTheSavedConnection(t *testing.T) {
	deps, requests := moduleDeps(nil)
	tool := moduleTool(t, deps, "admin", "db_query")
	result, err := tool.Run(context.Background(), ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"hostId": "h1", "sql": "select 1;", "database": "shop"}})
	if err != nil {
		t.Fatal(err)
	}
	last := (*requests)[len(*requests)-1]
	if last.path != "/api/v8/hosts/h1/database/sql" || last.user != "u1" || last.body["readOnly"] != true || last.body["credentialId"] != "cred-1" || last.body["sql"] != "select 1" || last.body["port"] != float64(3307) || last.body["database"] != "shop" {
		t.Fatalf("request %+v", last)
	}
	// Secrets in a response never reach the model.
	if data, _ := json.Marshal(result); strings.Contains(string(data), "hunter2") {
		t.Fatalf("secret leaked: %s", data)
	}
	// db_explain adds EXPLAIN once.
	explain := moduleTool(t, deps, "admin", "db_explain")
	for _, sql := range []string{"select * from orders", "EXPLAIN select * from orders"} {
		if _, err := explain.Run(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"hostId": "h1", "sql": sql}}); err != nil {
			t.Fatal(err)
		}
		if got := (*requests)[len(*requests)-1].body["sql"]; !strings.EqualFold(got.(string), "EXPLAIN select * from orders") {
			t.Fatalf("explain sql %v", got)
		}
	}
	// Without a saved connection the tool says what to do, and sends nothing.
	before := len(*requests)
	if _, err := tool.Run(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"hostId": "empty", "sql": "select 1"}}); err == nil || !strings.Contains(err.Error(), "保存") {
		t.Fatalf("missing connection: %v", err)
	}
	if len(*requests) != before+1 {
		t.Fatal("a query ran without a connection")
	}
}

func TestModuleToolsFollowTheHostAIAccess(t *testing.T) {
	deps, requests := moduleDeps(map[string]string{"ro": ai.HostAIReadOnly, "off": ai.HostAIOff})
	query := moduleTool(t, deps, "admin", "db_query")
	// A read-only SQL query is a POST, and still allowed on a read-only host.
	if _, err := query.Run(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"hostId": "ro", "sql": "select 1"}}); err != nil {
		t.Fatalf("read on read-only host: %v", err)
	}
	backup := moduleTool(t, deps, "admin", "db_backup_now")
	before := len(*requests)
	if _, err := backup.Run(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"hostId": "ro", "database": "shop"}}); err == nil {
		t.Fatal("change ran on a read-only host")
	}
	for _, request := range (*requests)[before:] {
		if strings.HasSuffix(request.path, "/database/backup") {
			t.Fatal("backup request was sent")
		}
	}
	if _, err := query.Run(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"hostId": "off", "sql": "select 1"}}); err == nil {
		t.Fatal("read on an AI-off host")
	}
	grow := moduleTool(t, deps, "admin", "storage_grow")
	if _, err := grow.Run(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"hostId": "off", "mountpoint": "/data"}}); err == nil {
		t.Fatal("change on an AI-off host")
	}
}

func TestModuleToolsByRole(t *testing.T) {
	deps, _ := moduleDeps(nil)
	names := func(role string) map[string]bool {
		out := map[string]bool{}
		for _, tool := range deps.Toolset()(context.Background(), "u1", role, "", "") {
			out[tool.Name] = !tool.ReadOnly
		}
		return out
	}
	readonly, member, admin := names("readonly"), names("member"), names("admin")
	for name, change := range readonly {
		if change {
			t.Fatalf("read-only account gets change tool %s", name)
		}
	}
	if !readonly["db_query"] && readonly["db_query"] {
		t.Fatal("unreachable")
	}
	if _, ok := readonly["db_query"]; !ok {
		t.Fatal("read-only account lacks db_query")
	}
	if write, ok := member["fw_change"]; !ok || write || !admin["fw_change"] {
		t.Fatal("firewall changes must be preview-only for members and approval-bound for admins")
	}
	for _, name := range []string{"db_backup_now", "backup_restore", "storage_grow", "user_list", "site_cert_issue"} {
		if _, ok := member[name]; ok {
			t.Fatalf("member gets admin tool %s", name)
		}
		if _, ok := admin[name]; !ok {
			t.Fatalf("admin lacks %s", name)
		}
	}
	// There is no tool that changes panel users.
	for name := range admin {
		if strings.HasPrefix(name, "user_") && name != "user_list" {
			t.Fatalf("user-changing tool %s", name)
		}
	}
	if moduleTool(t, deps, "admin", "backup_restore").Risk != "L3" {
		t.Fatal("restore is not L3")
	}
}

func TestServiceStopRequiresInactiveState(t *testing.T) {
	result := map[string]any{}
	for _, state := range []string{"inactive", "active", "failed", "unknown", "", "inactive\nfailed"} {
		v := serviceActionReceipt("nginx", "inactive", state+"\n", result)
		if v.OK != (state == "inactive") || result["statusAfter"] != state {
			t.Errorf("state %q, verification %+v, result %+v", state, v, result)
		}
	}
}

func TestDatabaseBackupVerificationRequiresMatchingReceipt(t *testing.T) {
	deps, _ := moduleDeps(nil)
	backup := moduleTool(t, deps, "admin", "db_backup_now")
	call := ai.LocalCall{HostID: "h", Arguments: map[string]any{"database": "shop", "engine": "pg"}}
	item := map[string]any{"ID": "id", "HostID": "h", "Database": "shop", "Engine": "postgresql", "SHA256": strings.Repeat("ab", 32)}
	body := map[string]any{"success": true, "backup": item}
	reply := map[string]any{"ok": true, "status": 200, "result": body}
	verified := func() bool { return backup.Verify(context.Background(), call, reply).OK }
	if !verified() {
		t.Fatal("valid backup receipt rejected")
	}
	for key, bad := range map[string]string{"ID": "", "HostID": "other", "Database": "other", "Engine": "mysql", "SHA256": strings.Repeat("x", 64)} {
		original := item[key]
		item[key] = bad
		if verified() {
			t.Errorf("accepted invalid %s", key)
		}
		item[key] = original
	}
	body["success"] = false
	if verified() {
		t.Fatal("accepted failed backup")
	}
}

func TestFirewallChangeRefusesLockoutAndUndoesByInverse(t *testing.T) {
	deps, _ := moduleDeps(nil)
	tool := moduleTool(t, deps, "admin", "fw_change")
	for _, port := range []string{"22", "22/tcp", "8443/tcp"} {
		if _, _, err := tool.Prepare(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"hostId": "h1", "action": "close", "port": port}}); err == nil {
			t.Fatalf("closing %s was allowed", port)
		}
	}
	for _, port := range []string{"abc", "70000/tcp", "53/icmp"} {
		if _, _, err := tool.Prepare(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"hostId": "h1", "action": "open", "port": port}}); err == nil {
			t.Fatalf("bad port %s accepted", port)
		}
	}
	summary, normalized, err := tool.Prepare(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"hostId": "h1", "action": "open", "port": "443"}})
	if err != nil || !strings.Contains(summary, "443/tcp") || normalized["port"] != "443/tcp" {
		t.Fatalf("open 443: %q %v %v", summary, normalized, err)
	}
	if tool.RiskFor(map[string]any{"action": "close"}) != "L3" || tool.RiskFor(map[string]any{"action": "open"}) != "L2" {
		t.Fatal("risk")
	}
	plan := tool.Undo(ai.LocalCall{HostID: "h1", Arguments: map[string]any{"action": "open", "port": "443/tcp"}}, map[string]any{})
	if plan.Tool != "fw_change" || plan.Arguments["action"] != "close" || plan.Arguments["port"] != "443/tcp" || plan.Arguments["hostId"] != "h1" {
		t.Fatalf("undo open: %+v", plan)
	}
	// Opening SSH cannot be undone by closing it.
	if plan := tool.Undo(ai.LocalCall{Arguments: map[string]any{"action": "open", "port": "22/tcp"}}, map[string]any{}); plan.Tool != "" || plan.Reason == "" {
		t.Fatalf("undo open 22: %+v", plan)
	}
	// The call reaches host_change's firewall action with the port as name.
	mapped := hostOpRequest(fwCall(ai.LocalCall{Arguments: map[string]any{"action": "open", "port": "443/tcp"}}).Arguments)
	if mapped.Area != "firewall" || mapped.Action != "open" || mapped.Name != "443:tcp" {
		t.Fatalf("mapped %+v", mapped)
	}
	// The name is what the firewall operation accepts, for a range and udp too.
	for in, want := range map[string]string{"8000-8010/udp": "8000-8010:udp", "53": "53"} {
		name := hostOpRequest(fwCall(ai.LocalCall{Arguments: map[string]any{"action": "open", "port": in}}).Arguments).Name
		if _, _, _, ok := operations.ParsePortSpec(name); name != want || !ok {
			t.Fatalf("%s mapped to %q", in, name)
		}
	}
}

func TestCronSavePreviewsTheNextRuns(t *testing.T) {
	deps, _ := moduleDeps(nil)
	tool := moduleTool(t, deps, "admin", "cron_save")
	summary, _, err := tool.Prepare(context.Background(), ai.LocalCall{Arguments: map[string]any{"hostId": "h1", "name": "cleanup", "schedule": "0 3 * * *", "command": "find /tmp -mtime +7 -delete"}})
	if err != nil || strings.Count(summary, ":00 ") != 5 || !strings.Contains(summary, "新建计划任务 cleanup") {
		t.Fatalf("summary %q, %v", summary, err)
	}
	if _, _, err := tool.Prepare(context.Background(), ai.LocalCall{Arguments: map[string]any{"name": "x", "schedule": "0 25 * * *", "command": "true"}}); err == nil {
		t.Fatal("invalid schedule accepted")
	}
	plan := tool.Undo(ai.LocalCall{HostID: "h1", Arguments: map[string]any{"name": "cleanup", "schedule": "0 3 * * *", "command": "x"}}, map[string]any{})
	if plan.Tool != "host_change" || plan.Arguments["action"] != "delete" || plan.Arguments["name"] != "cleanup" {
		t.Fatalf("undo create: %+v", plan)
	}
	if plan := tool.Undo(ai.LocalCall{Arguments: map[string]any{"name": "cleanup", "update": true}}, map[string]any{}); plan.Reason == "" {
		t.Fatalf("undo update: %+v", plan)
	}
}

func TestRestoreAndVMChangesSendWhatTheRoutesRequire(t *testing.T) {
	deps, requests := moduleDeps(nil)
	restore := moduleTool(t, deps, "admin", "backup_restore")
	summary, _, err := restore.Prepare(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"artifactId": "a1", "targetDatabase": "shop"}})
	if err != nil || !strings.Contains(summary, "覆盖") {
		t.Fatalf("restore preview %q %v", summary, err)
	}
	if (*requests)[len(*requests)-1].path != "/api/v8/backups/restore-plans" {
		t.Fatal("the preview did not ask for a plan")
	}
	if _, err := restore.Run(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"artifactId": "a1", "targetDatabase": "shop"}}); err != nil {
		t.Fatal(err)
	}
	last := (*requests)[len(*requests)-1]
	if last.path != "/api/v8/backups/artifacts/a1/restore" || last.body["confirm"] != true || last.body["safetyBackupReady"] != true || last.body["force"] != false || !strings.HasPrefix(last.body["idempotencyKey"].(string), "ai-") {
		t.Fatalf("restore request %+v", last)
	}
	power := moduleTool(t, deps, "admin", "vm_power")
	if _, err := power.Run(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"instanceId": "vm1", "action": "reboot"}}); err == nil {
		t.Fatal("unknown action accepted")
	}
	if _, err := power.Run(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{"instanceId": "missing", "action": "stop"}}); err == nil || !strings.Contains(err.Error(), "instance not found") {
		t.Fatalf("panel error not passed on: %v", err)
	}
	if plan := power.Undo(ai.LocalCall{Arguments: map[string]any{"instanceId": "vm1", "action": "start"}}, nil); plan.Tool != "vm_power" || plan.Arguments["action"] != "stop" {
		t.Fatalf("vm undo %+v", plan)
	}
}
