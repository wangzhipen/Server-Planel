package ai

import (
	"context"
	"testing"
)

// A token bound to hosts, clusters or a tool list without the agent run
// cannot start one: the run would look beyond what the token may see.
func TestAgentRunFollowsTheTokenPolicy(t *testing.T) {
	open := MCPToken{UserID: "u1", Scope: "read"}
	if !agentRunExposed(open) {
		t.Fatal("an unrestricted token may start a run")
	}
	for name, token := range map[string]MCPToken{
		"host-bound":    {UserID: "u1", Scope: "operate", MCPTokenPolicy: MCPTokenPolicy{Hosts: []string{"h1"}}},
		"cluster-bound": {UserID: "u1", Scope: "operate", MCPTokenPolicy: MCPTokenPolicy{Clusters: []string{"c1"}}},
		"tool list":     {UserID: "u1", Scope: "operate", MCPTokenPolicy: MCPTokenPolicy{Tools: []string{"host_metrics"}}},
	} {
		if agentRunExposed(token) {
			t.Fatalf("%s token exposes the agent run", name)
		}
		service := NewService(streamTestDB(t), Config{})
		service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return nil })
		if _, err := service.CallServerToolFor(context.Background(), token, "u1", "admin", agentRunTool, map[string]any{"prompt": "看看磁盘"}); err != ErrToolNotExposed {
			t.Fatalf("%s token ran the agent: %v", name, err)
		}
	}
	listed := MCPToken{UserID: "u1", Scope: "read", MCPTokenPolicy: MCPTokenPolicy{Tools: []string{agentRunTool}}}
	if !agentRunExposed(listed) {
		t.Fatal("a tool list naming the agent run allows it")
	}
	service := NewService(streamTestDB(t), Config{})
	service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return nil })
	if _, err := service.CallServerToolFor(context.Background(), open, "u1", "admin", agentRunTool, map[string]any{"prompt": "  "}); err != ErrInvalid {
		t.Fatalf("empty prompt: %v", err)
	}
	if _, err := service.SetHostPolicies(context.Background(), map[string]string{"h-off": HostAIOff}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CallServerToolFor(context.Background(), open, "u1", "admin", agentRunTool, map[string]any{"prompt": "看看", "hostId": "h-off"}); err == nil {
		t.Fatal("a run on a host with AI access off must be refused")
	}
}
