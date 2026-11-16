package aitools

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func blueprintDeps(access string, plan map[string]any) (*Deps, *[]string) {
	calls := []string{}
	deps := &Deps{HostAccess: func(context.Context, string) string { return access }}
	deps.PanelAPI = func(_ context.Context, _ string, method, path string, _ url.Values, body []byte) (int, []byte, error) {
		calls = append(calls, method+" "+path)
		switch {
		case strings.HasSuffix(path, "/plan"):
			raw, _ := json.Marshal(plan)
			return 200, raw, nil
		case strings.HasSuffix(path, "/run"):
			if !strings.Contains(string(body), `"confirm":true`) {
				return 400, []byte(`{"success":false,"message":"需要确认计划后才能执行"}`), nil
			}
			return 200, []byte(`{"success":true,"run":{"id":"bp_1","status":"running"},"taskId":"blueprint-bp_1"}`), nil
		}
		return 404, []byte(`{"success":false}`), nil
	}
	return deps, &calls
}

func findTool(tools []ai.LocalTool, name string) (ai.LocalTool, bool) {
	for _, tool := range tools {
		if tool.Name == name {
			return tool, true
		}
	}
	return ai.LocalTool{}, false
}

func TestBlueprintRunAlwaysAsksAndChecksTheHost(t *testing.T) {
	good := map[string]any{"success": true, "missing": []any{}, "plan": map[string]any{"name": map[string]any{"zh": "WordPress"}, "values": map[string]any{"domain": "blog.example.com"}, "blocked": false,
		"checks": []any{map[string]any{"level": "warn", "message": map[string]any{"zh": "域名还没解析"}}},
		"steps":  []any{map[string]any{"title": map[string]any{"zh": "安装 Nginx"}, "skipped": true, "why": map[string]any{"zh": "已安装"}}, map[string]any{"title": map[string]any{"zh": "创建网站"}, "undoable": true}, map[string]any{"title": map[string]any{"zh": "申请证书"}, "undoable": true, "later": true}}}}
	deps, calls := blueprintDeps("full", good)
	if _, ok := findTool(deps.blueprintTools(false), "blueprint_run"); ok {
		t.Fatal("a view-only member was offered blueprint_run")
	}
	tool, ok := findTool(deps.blueprintTools(true), "blueprint_run")
	if !ok || !tool.AlwaysAsk || tool.ReadOnly || tool.Risk != "L2" {
		t.Fatalf("blueprint_run: %+v", tool)
	}
	call := ai.LocalCall{UserID: "u1", Role: "admin", HostID: "web01", Arguments: map[string]any{"hostId": "web01", "blueprint": "wordpress", "values": map[string]any{"domain": "blog.example.com"}}}
	summary, arguments, err := tool.Prepare(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"WordPress · blog.example.com", "⚠ 域名还没解析", "跳过：已安装", "创建网站（可撤销）", "稍后自动补"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("card lacks %q:\n%s", want, summary)
		}
	}
	result, err := tool.Run(context.Background(), ai.LocalCall{UserID: "u1", Role: "admin", HostID: "web01", Arguments: arguments})
	if err != nil || result.(map[string]any)["runId"] != "bp_1" {
		t.Fatalf("run: %v %v (%v)", result, err, *calls)
	}

	limited, _ := blueprintDeps("readonly", good)
	tool, _ = findTool(limited.blueprintTools(true), "blueprint_run")
	if _, _, err := tool.Prepare(context.Background(), call); err == nil || !strings.Contains(err.Error(), "完全") {
		t.Fatalf("a read-only AI host was accepted: %v", err)
	}

	missing, _ := blueprintDeps("full", map[string]any{"success": true, "missing": []any{map[string]any{"name": "domain", "ask": map[string]any{"zh": "域名"}}}})
	tool, _ = findTool(missing.blueprintTools(true), "blueprint_run")
	if _, _, err := tool.Prepare(context.Background(), call); err == nil || !strings.Contains(err.Error(), "域名") {
		t.Fatalf("missing parameter: %v", err)
	}

	blocked, _ := blueprintDeps("full", map[string]any{"success": true, "plan": map[string]any{"blocked": true, "checks": []any{map[string]any{"level": "block", "message": map[string]any{"zh": "同名站点已存在"}}}}})
	tool, _ = findTool(blocked.blueprintTools(true), "blueprint_run")
	if _, _, err := tool.Prepare(context.Background(), call); err == nil || !strings.Contains(err.Error(), "同名站点已存在") {
		t.Fatalf("blocked: %v", err)
	}
}

func TestBlueprintRoutesAreNotGenericPanelAPI(t *testing.T) {
	catalog := panelCatalog()
	for name := range catalog.operations {
		if strings.HasPrefix(name, "blueprints.") {
			t.Fatalf("%s is reachable through panel_api", name)
		}
	}
}
