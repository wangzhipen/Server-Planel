package ai

import (
	"context"
	"errors"
	"testing"
)

func TestMCPTokenK8sScope(t *testing.T) {
	var seen K8sScope
	service := &Service{}
	service.SetLocalTools(func(ctx context.Context, userID, role, hostID, contextType string) []LocalTool {
		run := func(ctx context.Context, call LocalCall) (any, error) {
			seen, _ = K8sScopeFrom(ctx)
			return "ok", nil
		}
		return []LocalTool{
			{Name: "list_hosts", ReadOnly: true, Parameters: map[string]any{"type": "object", "properties": map[string]any{}}, Run: run},
			{Name: "k8s_list", ReadOnly: true, Parameters: map[string]any{"type": "object", "properties": map[string]any{"clusterId": map[string]any{}}}, Run: run},
		}
	})
	ctx := context.Background()
	bound := MCPToken{UserID: "u", Scope: "read", MCPTokenPolicy: MCPTokenPolicy{Clusters: []string{"c1"}, Projects: []string{"web"}}}

	tools := service.ServerToolsFor(ctx, bound, "admin")
	if len(tools) != 1 || tools[0].Name != "k8s_list" {
		t.Fatalf("a cluster-bound token lists only K8s tools, got %+v", tools)
	}
	if _, err := service.CallServerToolFor(ctx, bound, "alice", "admin", "list_hosts", nil); !errors.Is(err, ErrClusterNotAllowed) {
		t.Fatalf("host tool through a cluster-bound token: %v", err)
	}
	if _, err := service.CallServerToolFor(ctx, bound, "alice", "admin", "k8s_list", map[string]any{"clusterId": "c2"}); !errors.Is(err, ErrClusterNotAllowed) {
		t.Fatalf("other cluster: %v", err)
	}
	if _, err := service.CallServerToolFor(ctx, bound, "alice", "admin", "k8s_list", map[string]any{"clusterId": "c1"}); err != nil {
		t.Fatal(err)
	}
	if !seen.ReadOnly || !seen.AllowsNamespace("web") || seen.AllowsNamespace("kube-system") || seen.AllowsNamespace("") {
		t.Fatalf("scope passed to the tool: %+v", seen)
	}

	// An unbound operate token still carries a (non read-only) scope.
	if _, err := service.CallServerToolFor(ctx, MCPToken{UserID: "u", Scope: "operate"}, "alice", "admin", "k8s_list", map[string]any{"clusterId": "c9"}); err != nil {
		t.Fatal(err)
	}
	if seen.ReadOnly || !seen.AllowsCluster("c9") || !seen.AllowsNamespace("any") {
		t.Fatalf("unbound scope: %+v", seen)
	}
}
