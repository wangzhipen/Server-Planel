package k8s

import (
	"context"
	"strings"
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

// Each applied change is kept with its operator and a summary, and listed
// with the object's history.
func TestChangesRecordTheOperator(t *testing.T) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.objects["/apis/apps/v1/namespaces/shop/deployments/api"] = map[string]any{"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "api", "namespace": "shop", "uid": "d1"},
		"spec": map[string]any{"replicas": 1, "template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"app": "api"}},
			"spec": map[string]any{"containers": []any{map[string]any{"name": "api", "image": "api:1"}}}}}}
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	input := ActionInput{Target: Target{Resource: "deployments", Namespace: "shop", Name: "api"}, Action: "image", Image: "api:2", Container: "api", Preview: true}
	preview, err := service.Act(ctx, admin, cluster.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	input.Preview, input.Digest = false, preview.Plan.Digest
	if _, err := service.Act(ctx, admin, cluster.ID, input); err != nil {
		t.Fatal(err)
	}
	changes, err := service.Changes(ctx, admin, cluster.ID, input.Target)
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes: %+v %v", changes, err)
	}
	if changes[0].User != "alice" || changes[0].Verb != "update" || !strings.Contains(changes[0].Summary, "api:2") {
		t.Fatalf("change: %+v", changes[0])
	}
	if summary := changeSummary("--- a\n+++ b\n-  image: x:1\n+  image: x:2\n", []string{"password"}); summary != "+1 -1; image x:2; secret keys password" {
		t.Fatalf("summary: %q", summary)
	}
}
