package aitools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type recordedHeartbeat struct{ n int }

func (h *recordedHeartbeat) ByHost(context.Context, string) (agent.Record, error) {
	h.n++
	return agent.Record{Status: "online", LastHeartbeat: time.Now().Add(-3 * time.Minute), Version: "fixture"}, nil
}

func TestControlInventoryAndLimits(t *testing.T) {
	ctx := context.Background()
	heart := &recordedHeartbeat{}
	d := profileDeps(ai.HostAIFull)
	d.definitions = true
	d.Agents = heart
	call := ai.LocalCall{UserID: "u1", Role: "admin", HostID: "h1", Arguments: map[string]any{"view": "control"}}
	out, err := d.runPanelModuleMap(ctx, call)
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	if heart.n != 1 || m["scope"].(panelScope).AgentStatus != "stale" {
		t.Fatalf("heartbeat %v", m["scope"])
	}
	data, _ := json.Marshal(m)
	if len(data) > 16000 || strings.Contains(string(data), "host_service_action") || !strings.Contains(string(data), "code_read") || !m["scope"].(panelScope).AgentBlocked {
		t.Fatalf("control response %d bytes", len(data))
	}
	if _, err := d.runPanelModuleMap(ctx, ai.LocalCall{Role: "member", UserID: "u1", HostID: "h2"}); err == nil {
		t.Fatal("unassigned host")
	}
	d.HostAccess = func(context.Context, string) string { return ai.HostAIOff }
	if _, err := d.runPanelModuleMap(ctx, call); err == nil || heart.n != 1 {
		t.Fatal("disabled host queried")
	}
	d.HostAccess = func(context.Context, string) string { return ai.HostAIFull }
	for _, role := range []string{hosts.RoleReadOnly, hosts.RoleAuditor} {
		call.Role = role
		got, err := d.runPanelModuleMap(ctx, call)
		if err != nil {
			t.Fatal(err)
		}
		for _, board := range got.(map[string]any)["modules"].([]controlBoard) {
			if len(board.Changes) > 0 || board.ChangeRoutes > 0 {
				t.Errorf("%s can change %+v", role, board)
			}
		}
		call.Arguments = map[string]any{"query": "hosts.delete"}
		cat, err := d.apiCatalog(ctx, call)
		if err != nil || cat.(map[string]any)["total"] != 0 {
			t.Errorf("admin operation advertised %v err=%v", cat, err)
		}
		call.Arguments = map[string]any{"view": "control"}
	}
}

func TestControlMCPInventoryRestrictsTools(t *testing.T) {
	d := profileDeps(ai.HostAIFull)
	s := &ai.Service{}
	s.SetLocalTools(d.Toolset())
	token := ai.MCPToken{UserID: "u1", Scope: "read", MCPTokenPolicy: ai.MCPTokenPolicy{Tools: []string{"panel_module_map", "host_profile"}}}
	out, err := s.CallServerToolFor(context.Background(), token, "fixture", "admin", "panel_module_map", map[string]any{"view": "control"})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(out)
	if !strings.Contains(string(data), "host_profile") || strings.Contains(string(data), "list_hosts") || strings.Contains(string(data), "panel_api_call") {
		t.Fatalf("wrong MCP scope %s", data)
	}
}

func BenchmarkPanelControlInventory(b *testing.B) {
	d := profileDeps(ai.HostAIFull)
	s := &ai.Service{}
	s.SetLocalTools(d.Toolset())
	_ = panelCatalog()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, err := s.CallServerTool(context.Background(), "u1", "admin", "panel_module_map", map[string]any{"view": "control"}, true)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkControlReadOnlyBoards(b *testing.B) {
	d := profileDeps(ai.HostAIReadOnly)
	d.definitions = true
	ctx := context.Background()
	scope, err := d.controlScope(ctx, ai.LocalCall{UserID: "u1", Role: "admin", HostID: "h1"}, false)
	if err != nil {
		b.Fatal(err)
	}
	_ = panelCatalog()
	mods := allPanelModules()
	for i := range mods {
		mods[i].PrimaryTools = scope.allowed(mods[i].PrimaryTools...)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		boards, err := scope.controlView(mods)
		if err != nil || len(boards) != len(mods) {
			b.Fatal(err)
		}
	}
}
