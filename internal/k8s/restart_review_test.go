package k8s

import (
	"context"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// The digest reviewed in the preview covers the patch, so a restart applied a
// moment later must carry the same time.
func TestRestartAppliesTheChangeThatWasPreviewed(t *testing.T) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.objects["/apis/apps/v1/namespaces/shop/deployments/api"] = map[string]any{"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "api", "namespace": "shop", "uid": "d1"},
		"spec": map[string]any{"replicas": 1, "template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"app": "api"}},
			"spec": map[string]any{"containers": []any{map[string]any{"name": "api", "image": "api:1"}}}}}}
	now := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	input := ActionInput{Target: Target{Resource: "deployments", Namespace: "shop", Name: "api"}, Action: "restart", Preview: true}
	preview, err := service.Act(ctx, admin, cluster.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(20 * time.Second)
	input.Preview, input.Digest = false, preview.Plan.Digest
	if _, err = service.Act(ctx, admin, cluster.ID, input); err != nil {
		t.Fatalf("apply after review: %v", err)
	}
	// The next restart is a new change with its own time.
	now = now.Add(time.Minute)
	if got := service.restartStamp("u-admin/" + cluster.ID + "/Deployment/shop/api"); got != now.Format(time.RFC3339) {
		t.Fatalf("stamp = %s", got)
	}
}

func TestRestartStampGoesStale(t *testing.T) {
	now := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	service := &Service{Now: func() time.Time { return now }}
	first := service.restartStamp("k")
	now = now.Add(time.Minute)
	if service.restartStamp("k") != first {
		t.Fatal("a review in progress keeps its time")
	}
	now = now.Add(restartStampTTL)
	if service.restartStamp("k") == first {
		t.Fatal("a stale review gets a new time")
	}
}
