package aitools

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func drillDeps(answer string) (*Deps, *[]string) {
	calls := []string{}
	deps := &Deps{}
	deps.PanelAPI = func(_ context.Context, _ string, method, path string, _ url.Values, body []byte) (int, []byte, error) {
		calls = append(calls, method+" "+path+" "+string(body))
		switch {
		case method == "POST" && strings.HasSuffix(path, "/drills"):
			return 200, []byte(answer), nil
		case path == "/api/v8/backups/protection":
			return 200, []byte(`{"success":true,"protection":[{"policyId":"pol-site","name":"站点","state":"ok","lastRealRestore":{"at":"2026-11-10T02:00:00Z","recoveryMs":420000},"lastDrill":{"ok":true,"at":"2026-11-15T02:00:00Z"}}]}`), nil
		case path == "/api/v8/backups/drill-sandboxes":
			return 200, []byte(`{"success":true,"sandboxes":[{"id":"server","kind":"server","ready":true}],"running":""}`), nil
		}
		return 404, []byte(`{"success":false,"message":"not found"}`), nil
	}
	return deps, &calls
}

func TestDrillToolsAreForAdministratorsAndAlwaysAsk(t *testing.T) {
	deps, _ := drillDeps(`{}`)
	if tools := deps.drillTools(false); len(tools) != 0 {
		t.Fatalf("a non-administrator got drill tools: %d", len(tools))
	}
	tool, ok := findTool(deps.drillTools(true), "backup_drill_run")
	if !ok || !tool.AlwaysAsk || tool.ReadOnly || tool.Risk != "L2" {
		t.Fatalf("backup_drill_run: %+v", tool)
	}
	if summary := tool.Summary(map[string]any{"policyId": "pol-site"}); !strings.Contains(summary, "临时虚拟机") {
		t.Fatalf("summary %q", summary)
	}
	if status, ok := findTool(deps.drillTools(true), "backup_drill_status"); !ok || !status.ReadOnly {
		t.Fatalf("backup_drill_status: %+v", status)
	}
}

func TestDrillRunStartsAVMDrillAndReportsSkips(t *testing.T) {
	deps, calls := drillDeps(`{"success":true,"drill":{"id":"drill-1","status":"running"}}`)
	tool, _ := findTool(deps.drillTools(true), "backup_drill_run")
	out, err := tool.Run(context.Background(), ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"policyId": "pol-site"}})
	if err != nil {
		t.Fatal(err)
	}
	result := out.(map[string]any)
	if result["drillId"] != "drill-1" || result["mode"] != "vm" || !strings.Contains((*calls)[0], `/api/v8/backups/policies/pol-site/drills {"mode":"vm"}`) {
		t.Fatalf("result %+v calls %v", result, *calls)
	}

	skipped, _ := drillDeps(`{"success":true,"drill":{"id":"drill-2","status":"skipped","skip":"no_sandbox"}}`)
	tool, _ = findTool(skipped.drillTools(true), "backup_drill_run")
	out, err = tool.Run(context.Background(), ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"policyId": "pol-site"}})
	if err != nil || out.(map[string]any)["skipped"] != "no_sandbox" {
		t.Fatalf("skip not reported: %+v %v", out, err)
	}

	if _, err := tool.Run(context.Background(), ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{}}); err == nil {
		t.Fatal("a drill without a policy started")
	}
}

func TestDrillStatusQuotesTheLastRealRestore(t *testing.T) {
	deps, _ := drillDeps(`{}`)
	tool, _ := findTool(deps.drillTools(true), "backup_drill_status")
	out, err := tool.Run(context.Background(), ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	result := out.(map[string]any)
	rows := result["policies"].([]map[string]any)
	if len(rows) != 1 || rows[0]["lastRealRestore"] == nil || result["sandboxes"] == nil {
		t.Fatalf("status %+v", result)
	}
}
