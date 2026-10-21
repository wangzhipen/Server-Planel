package k8s

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A rollback restores the old pod template exactly, including dropping an
// environment variable someone added with kubectl since (an apply would
// keep fields it does not own).
func TestRollbackReplacesTheWholeTemplate(t *testing.T) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	old := map[string]any{"metadata": map[string]any{"labels": map[string]any{"app": "api", "pod-template-hash": "a1"}},
		"spec": map[string]any{"containers": []any{map[string]any{"name": "api", "image": "api:1"}}}}
	current := map[string]any{"metadata": map[string]any{"labels": map[string]any{"app": "api"}},
		"spec": map[string]any{"containers": []any{map[string]any{"name": "api", "image": "api:2", "env": []any{map[string]any{"name": "ADDED_BY_KUBECTL", "value": "1"}}}}}}
	api.memory.objects["/apis/apps/v1/namespaces/shop/deployments/api"] = map[string]any{"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "api", "namespace": "shop", "uid": "d1", "annotations": map[string]any{"deployment.kubernetes.io/revision": "2"}},
		"spec":     map[string]any{"replicas": 1, "template": current}}
	api.memory.objects["/apis/apps/v1/namespaces/shop/replicasets/api-a1"] = map[string]any{
		"metadata": map[string]any{"name": "api-a1", "namespace": "shop", "ownerReferences": []any{map[string]any{"uid": "d1"}}, "annotations": map[string]any{"deployment.kubernetes.io/revision": "1"}},
		"spec":     map[string]any{"template": old}}
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	input := ActionInput{Target: Target{Resource: "deployments", Namespace: "shop", Name: "api"}, Action: "rollback", Revision: 1, Preview: true}
	preview, err := service.Act(ctx, admin, cluster.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Plan.Objects[0].Action != "update" {
		t.Fatalf("plan: %+v", preview.Plan.Objects)
	}
	input.Preview, input.Digest = false, preview.Plan.Digest
	if _, err := service.Act(ctx, admin, cluster.ID, input); err != nil {
		t.Fatal(err)
	}
	stored := api.memory.objects["/apis/apps/v1/namespaces/shop/deployments/api"]
	containers := anyList(dig(stored, "spec", "template", "spec", "containers"))
	container := containers[0].(map[string]any)
	if container["image"] != "api:1" || container["env"] != nil {
		t.Fatalf("rolled back template: %+v", container)
	}
	if str(stored, "spec", "template", "metadata", "labels", "pod-template-hash") != "" {
		t.Fatal("the controller's hash label is not copied back")
	}
}
