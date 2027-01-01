package ai

import "context"

// Only report tools from this invocation's already filtered catalogue.
// In particular, discovery must never re-list MCP servers or confer rights.
type PanelToolInfo struct {
	ReadOnly bool
	Verify   bool
	Undo     bool
}

type panelInventoryKey struct{}

func PanelInventory(ctx context.Context) map[string]PanelToolInfo {
	inventory, _ := ctx.Value(panelInventoryKey{}).(map[string]PanelToolInfo)
	return inventory
}

func needsPanelInventory(name string) bool {
	switch name {
	case "panel_module_map", "panel_automation_plan", "panel_api_catalog":
		return true
	}
	return false
}

func DescribePanelTool(t LocalTool) PanelToolInfo {
	return PanelToolInfo{ReadOnly: t.ReadOnly, Verify: t.Verify != nil, Undo: t.Undo != nil || t.Revert != nil}
}

func withPanelInventory(ctx context.Context, tools []MCPTool, input ChatRequest) context.Context {
	inventory := make(map[string]PanelToolInfo, len(tools))
	for _, tool := range tools {
		if tool.local != nil && !tool.client {
			if !tool.ReadOnly && (input.PermissionMode == PermissionPlan || input.SubAgent != nil || input.Headless && input.Autonomy != HeadlessAuto && input.Autonomy != HeadlessConfirm) {
				continue
			}
			inventory[tool.Name] = DescribePanelTool(*tool.local)
		}
	}
	return context.WithValue(ctx, panelInventoryKey{}, inventory)
}
