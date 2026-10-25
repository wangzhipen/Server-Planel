package k8s

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestDrainEvictsAllButDaemonSetPods(t *testing.T) {
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	seed := func(path string, object map[string]any) { api.memory.objects[path] = object }
	seed("/api/v1/nodes/n1", map[string]any{"apiVersion": "v1", "kind": "Node", "metadata": map[string]any{"name": "n1"}})
	seed("/api/v1/namespaces/shop/pods/web-1", map[string]any{"kind": "Pod", "metadata": map[string]any{"name": "web-1", "namespace": "shop", "ownerReferences": []any{map[string]any{"kind": "ReplicaSet", "name": "web-5d"}}}, "spec": map[string]any{"nodeName": "n1"}, "status": map[string]any{"phase": "Running"}})
	seed("/api/v1/namespaces/shop/pods/agent-x", map[string]any{"kind": "Pod", "metadata": map[string]any{"name": "agent-x", "namespace": "shop", "ownerReferences": []any{map[string]any{"kind": "DaemonSet", "name": "agent"}}}, "spec": map[string]any{"nodeName": "n1"}, "status": map[string]any{"phase": "Running"}})
	ctx := context.Background()
	if _, err := service.Drain(ctx, hosts.User{ID: "u-op", Role: "operator"}, "c1", "n1"); !errors.Is(err, ErrDenied) {
		t.Fatalf("operators must not drain: %v", err)
	}
	result, err := service.Drain(ctx, hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", "n1")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Evicted) != 1 || result.Evicted[0] != "shop/web-1" || len(result.Skipped) != 1 || len(result.Failed) != 0 {
		t.Fatalf("result = %+v", result)
	}
	if unschedulable, _ := dig(api.memory.objects["/api/v1/nodes/n1"], "spec", "unschedulable").(bool); !unschedulable {
		t.Fatal("node not cordoned")
	}
	evictions := 0
	for _, object := range api.memory.created {
		if object["kind"] == "Eviction" {
			evictions++
		}
	}
	if evictions != 1 {
		t.Fatalf("evictions = %d", evictions)
	}
}
