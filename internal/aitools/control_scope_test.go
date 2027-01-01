package aitools

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestPanelControlSelectedIncident(t *testing.T) {
	d := &Deps{definitions: true}
	out, err := d.runPanelAutomationPlan(context.Background(), ai.LocalCall{Role: "admin", HostID: "one", Arguments: map[string]any{"goal": "只读排查这台主机的 nginx 网站 502，不要改配置"}})
	if err != nil {
		t.Fatal(err)
	}
	plan := out.(map[string]any)
	if plan["scenario"] != "incident_triage" {
		t.Errorf("got scenario %s", plan["scenario"])
	}
	for _, stage := range plan["stages"].([]automationStage) {
		if stage.Risk != "read" {
			t.Errorf("proposed mutation %s", stage.TitleZh)
		}
		for _, name := range stage.Tools {
			switch name {
			case "list_hosts", "panel_overview", "k8s_workload_action":
				t.Errorf("selected host expanded to %s", name)
			}
		}
	}
	for _, route := range plan["matchedRoutes"].([]matchedAPIRoute) {
		if !readOperation(panelCatalog().operations[route.Operation]) {
			t.Errorf("proposed %s for diagnosis", route.Operation)
		}
	}
}

func TestPanelControlMapReflectsReadOnlyScope(t *testing.T) {
	for _, role := range []string{"admin", "readonly"} {
		d := &Deps{definitions: true, HostAccess: func(context.Context, string) string { return ai.HostAIReadOnly }}
		res, err := d.runPanelModuleMap(context.Background(), ai.LocalCall{UserID: "u", Role: role, HostID: "one", Arguments: map[string]any{"keyword": "hosts"}})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, mod := range res.(map[string]any)["modules"].([]moduleCapability) {
			for _, name := range mod.PrimaryTools {
				if name == "host_diagnose" {
					found = true
				}
				if name == "host_service_action" || name == "panel_api_call" {
					t.Errorf("%s advertised %s", role, name)
				}
			}
		}
		if !found {
			t.Errorf("%s lost diagnosis", role)
		}
	}
}
