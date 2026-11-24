package aitools

import (
	"context"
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
