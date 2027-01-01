package ai

import (
	"context"
	"testing"
)

func TestControlInspectionNeedsEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, tool string
		evidence   any
		expected   string
	}{
		{"empty", "host.health", map[string]any{}, "WARNING"},
		{"empty metrics", "monitor.current", map[string]any{"hostId": "h", "sample": map[string]any{}}, "WARNING"},
		{"no history", "monitor.range", map[string]any{"points": []any{}}, "WARNING"},
		{"unhealthy", "host.health", map[string]any{"healthy": false}, "WARNING"},
		{"unavailable", "host.health", map[string]any{"status": "unavailable"}, "WARNING"},
		{"failed", "host.health", map[string]any{"ok": false, "healthy": true}, "WARNING"},
		{"explicit health", "host.health", map[string]any{"healthy": true}, "HEALTHY"},
		{"healthy status", "host.health", map[string]any{"status": "healthy"}, "HEALTHY"},
		{"only processes", "process.list", map[string]any{"processes": []any{"main"}}, "OBSERVED"},
		{"alerts cleared", "monitor.alerts", map[string]any{"alerts": []any{}, "total": 0}, "OBSERVED"},
		{"error envelope", "host.info", map[string]any{"error": "missing sample"}, "WARNING"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewInspectionEngine(MCPBridge{
				Tools: func(context.Context) []MCPTool { return []MCPTool{{Name: tc.tool, ReadOnly: true}} },
				Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
					return tc.evidence, nil
				},
			})
			got := e.InspectHost(context.Background(), "u", "admin", "h")
			if got.Status != tc.expected {
				t.Errorf("status=%s want=%s", got.Status, tc.expected)
			}
		})
	}
}

func TestControlInspectionHonorsDisabledHost(t *testing.T) {
	ctx := context.Background()
	s := NewService(streamTestDB(t), Config{})
	if _, err := s.SetHostPolicies(ctx, map[string]string{"off": HostAIOff}); err != nil {
		t.Fatal(err)
	}
	s.SetInspectionEngine(NewInspectionEngine(MCPBridge{Tools: func(context.Context) []MCPTool { t.Fatal("inspected a disabled host"); return nil }, Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) { return nil, nil }}))
	if got := s.InspectHost(ctx, "u", "admin", "off"); got.Status != "ERROR" || len(got.Tools) > 0 {
		t.Fatal(got)
	}
}

func TestControlDiagnosticScope(t *testing.T) {
	ctx := context.Background()
	s := NewService(streamTestDB(t), Config{})
	in := ChatRequest{Headless: true, UserID: "u", UserRole: "admin", HostID: "h", ContextType: "ai-diagnostic.host"}
	count := 0
	s.SetLocalTools(func(ctx context.Context, _, _, _, _ string) []LocalTool {
		if !PanelToolsOnly(ctx) {
			t.Fatal("external discovery during diagnostic")
		}
		read := LocalTool{Name: "host_metrics", ReadOnly: true, Parameters: map[string]any{"properties": map[string]any{"hostId": map[string]any{}}}, Run: func(context.Context, LocalCall) (any, error) { count++; return "ok", nil }}
		return []LocalTool{read, {Name: "mutate", Run: read.Run}, {Name: "project_write", ReadOnly: true, Run: read.Run}, {Name: "list_hosts", ReadOnly: true, Run: read.Run}}
	})
	tools := s.runTools(ctx, in, false).tools
	if len(tools) != 1 || tools[0].Name != "host_metrics" {
		for _, tool := range tools {
			t.Log(tool.Name)
		}
		t.Fatal("unexpected diagnostic catalogue")
	}
	if _, err, _ := s.invokeTool(ctx, "u", in, "host_metrics", map[string]any{"hostId": "other"}, tools); err == nil {
		t.Error("diagnostic changed target")
	}
	if _, err, _ := s.invokeTool(ctx, "u", in, "host_metrics", nil, tools); err != nil || count != 1 {
		t.Fatalf("reads=%d err=%v", count, err)
	}
}
