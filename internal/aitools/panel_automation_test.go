package aitools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestPanelModuleMapAndAutomationPlan(t *testing.T) {
	d := &Deps{}
	res, err := d.runPanelModuleMap(context.Background(), ai.LocalCall{Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("runPanelModuleMap failed: %v", err)
	}
	m := res.(map[string]any)
	mods := m["modules"].([]moduleCapability)
	if len(mods) < 12 {
		t.Fatalf("expected full panel module map (>=12 modules), got %d", len(mods))
	}

	filtered, err := d.runPanelModuleMap(context.Background(), ai.LocalCall{Arguments: map[string]any{"keyword": "k8s"}})
	if err != nil {
		t.Fatalf("filtered runPanelModuleMap failed: %v", err)
	}
	if len(filtered.(map[string]any)["modules"].([]moduleCapability)) == 0 {
		t.Fatal("expected k8s module match")
	}

	cases := []struct {
		goal string
		want string
	}{
		{"帮我给站点配反代并申请 HTTPS 证书", "site_launch"},
		{"排查主站 502 故障原因", "incident_triage"},
		{"全面扫描安全漏洞并收紧防火墙端口", "security_harden"},
		{"检查 MySQL 慢查询并立即备份", "db_ops"},
		{"对 K8s 集群做规格优化和高可用巡检", "k8s_delivery"},
		{"执行集群备份还原演练并导出交接手册", "backup_assurance"},
	}
	for _, tc := range cases {
		out, err := d.runPanelAutomationPlan(context.Background(), ai.LocalCall{Arguments: map[string]any{"goal": tc.goal}})
		if err != nil {
			t.Fatalf("plan for %q failed: %v", tc.goal, err)
		}
		got := out.(map[string]any)["scenario"].(string)
		if got != tc.want {
			t.Fatalf("goal %q: want scenario %q, got %q", tc.goal, tc.want, got)
		}
		routes := out.(map[string]any)["matchedRoutes"].([]matchedAPIRoute)
		if len(routes) == 0 {
			t.Fatalf("goal %q: expected matched V8 catalog routes, got 0", tc.goal)
		}
	}
}

// Audit F-01: every module and tool the map names must exist, and every
// catalog module must be reachable from some board.
func TestPanelModuleMapMatchesCatalogAndTools(t *testing.T) {
	catalog := panelCatalog()
	// Some tool groups (K8s, projects, alert tuning) are offered only when
	// their service is wired, so the names are also read from the source.
	tools := map[string]bool{}
	for _, tool := range Definitions("admin", "") {
		tools[tool.Name] = true
	}
	sources, _ := filepath.Glob("*.go")
	toolName := regexp.MustCompile(`Name:\s+"([a-z0-9_]+)"`)
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range toolName.FindAllStringSubmatch(string(data), -1) {
			tools[match[1]] = true
		}
	}
	covered := map[string]bool{}
	for _, board := range allPanelModules() {
		if board.PanelAPIModule == "" || catalog.modules[board.PanelAPIModule] == nil {
			t.Errorf("%s: panelApiModule %q is not a catalog module", board.Module, board.PanelAPIModule)
		}
		for _, module := range board.APIModules() {
			if catalog.modules[module] == nil {
				t.Errorf("%s: %q is not a catalog module", board.Module, module)
			}
			covered[module] = true
		}
		for _, name := range board.PrimaryTools {
			if !tools[name] {
				t.Errorf("%s: tool %q does not exist", board.Module, name)
			}
		}
		for _, prefix := range board.OperationPrefixes {
			found := false
			for _, operation := range catalog.operations {
				if operationPrefixMatches(operation.Name, prefix) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s: no operation starts with %q", board.Module, prefix)
			}
		}
		// Looking a board up by its own name in the catalog finds operations.
		result, err := (&Deps{}).apiCatalog(context.Background(), ai.LocalCall{Arguments: map[string]any{"module": board.Module}})
		if err != nil {
			t.Fatal(err)
		}
		if operations, _ := result.(map[string]any)["operations"].([]map[string]any); len(operations) == 0 {
			t.Errorf("module=%s finds nothing in the catalog", board.Module)
		}
	}
	for module := range catalog.modules {
		if !covered[module] {
			t.Errorf("catalog module %q is on no board of the module map", module)
		}
	}
}

// The whole map can be read page by page, and each page fits the assistant's
// tool result (it used to be cut with no way to read the rest).
func TestPanelModuleMapPages(t *testing.T) {
	d := &Deps{}
	seen, total := 0, 0
	for page := 1; page < 20; page++ {
		res, err := d.runPanelModuleMap(context.Background(), ai.LocalCall{Arguments: map[string]any{"page": float64(page), "pageSize": float64(5)}})
		if err != nil {
			t.Fatal(err)
		}
		m := res.(map[string]any)
		encoded, _ := json.Marshal(m)
		if len(encoded) > 16000 {
			t.Fatalf("page %d is %d bytes", page, len(encoded))
		}
		total = m["total"].(int)
		seen += len(m["modules"].([]moduleCapability))
		if m["hasMore"] != true {
			break
		}
	}
	if seen != total || total == 0 {
		t.Fatalf("pages hold %d of %d modules", seen, total)
	}
	whole, _ := d.runPanelModuleMap(context.Background(), ai.LocalCall{Arguments: map[string]any{}})
	encoded, _ := json.Marshal(whole)
	if len(encoded) > 16000 {
		t.Fatalf("the default page is %d bytes", len(encoded))
	}
}
