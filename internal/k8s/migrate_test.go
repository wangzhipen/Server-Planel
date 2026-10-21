package k8s

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func migrationFixture(t *testing.T) (*Service, *memoryStore, Cluster) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	put := func(path string, object map[string]any) { api.memory.objects[path] = object }
	ready := []any{map[string]any{"type": "Ready", "status": "True"}}
	put("/api/v1/nodes/node-1", map[string]any{"metadata": map[string]any{"name": "node-1", "labels": map[string]any{hostnameLabel: "node-1"}}, "status": map[string]any{"conditions": ready}})
	put("/api/v1/nodes/node-2", map[string]any{"metadata": map[string]any{"name": "node-2", "labels": map[string]any{hostnameLabel: "node-2"}}, "status": map[string]any{"conditions": ready}})
	put("/api/v1/nodes/node-3", map[string]any{"metadata": map[string]any{"name": "node-3", "labels": map[string]any{hostnameLabel: "node-3"}}, "spec": map[string]any{"unschedulable": true}, "status": map[string]any{"conditions": ready}})
	put("/apis/storage.k8s.io/v1/storageclasses/local-path", map[string]any{"metadata": map[string]any{"name": "local-path", "annotations": map[string]any{"storageclass.kubernetes.io/is-default-class": "true"}}, "provisioner": "rancher.io/local-path", "volumeBindingMode": "WaitForFirstConsumer"})
	put("/apis/apps/v1/namespaces/shop/deployments/db", map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "db", "namespace": "shop"},
		"spec": map[string]any{"replicas": 1, "template": map[string]any{"spec": map[string]any{"nodeSelector": map[string]any{"disk": "ssd"},
			"volumes": []any{map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": "db-data"}}}}}}})
	put("/api/v1/persistentvolumes/pv-1", map[string]any{"metadata": map[string]any{"name": "pv-1"},
		"spec": map[string]any{"capacity": map[string]any{"storage": "5Gi"}, "hostPath": map[string]any{"path": "/var/lib/rancher/k3s/storage/pvc-1_shop_db-data"}, "claimRef": map[string]any{"namespace": "shop", "name": "db-data"},
			"nodeAffinity": map[string]any{"required": map[string]any{"nodeSelectorTerms": []any{map[string]any{"matchExpressions": []any{map[string]any{"key": hostnameLabel, "values": []any{"node-1"}}}}}}}}})
	put("/api/v1/namespaces/shop/persistentvolumeclaims/db-data", map[string]any{"metadata": map[string]any{"name": "db-data", "namespace": "shop"},
		"spec": map[string]any{"volumeName": "pv-1", "storageClassName": "local-path", "resources": map[string]any{"requests": map[string]any{"storage": "5Gi"}}}, "status": map[string]any{"phase": "Bound", "capacity": map[string]any{"storage": "5Gi"}}})
	// 3 GiB measured on node-1.
	nodeUsageCache.Store(cluster.ID, usageEntry{at: time.Now(), used: map[string]int64{"/var/lib/rancher/k3s/storage/pvc-1_shop_db-data": 3 << 30},
		disks: []Disk{{Path: "node-2:/var/lib/rancher/k3s/storage", Total: 10 << 30, Available: 2 << 30}}})
	t.Cleanup(func() { nodeUsageCache.Delete(cluster.ID) })
	return service, api.memory, cluster
}

func codes(check MigrationCheck) string {
	var out []string
	for _, finding := range check.Findings {
		out = append(out, finding.Code)
	}
	return strings.Join(out, ",")
}

// The precheck sizes the move, estimates the downtime and stops what
// cannot work: a target too small, a cordoned node, placement rules that
// exclude the node, a node without room.
func TestMigrationCheck(t *testing.T) {
	service, memory, cluster := migrationFixture(t)
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	params := MigrateParams{Kind: "Deployment", Namespace: "shop", Workload: "db", Volume: "data", TargetSize: "2Gi", CopyData: true}
	check, err := service.CheckMigration(ctx, admin, cluster.ID, params)
	if err != nil {
		t.Fatal(err)
	}
	if check.SourceBytes != 3<<30 || !check.Measured || !check.Blocked || !strings.Contains(codes(check), "BLOCK_TARGET_TOO_SMALL") || check.TargetClass != "local-path" {
		t.Fatalf("too small: %+v", check)
	}
	if len(check.Nodes) != 2 {
		t.Fatalf("ready nodes: %v", check.Nodes)
	}
	params.TargetSize = "10Gi"
	check, _ = service.CheckMigration(ctx, admin, cluster.ID, params)
	if check.Blocked || check.CopySeconds != (3<<30)/localCopyRate || check.DowntimeSeconds != check.CopySeconds+60 {
		t.Fatalf("local estimate: %+v %s", check, codes(check))
	}
	params.TargetNode = "node-3"
	if check, _ = service.CheckMigration(ctx, admin, cluster.ID, params); !strings.Contains(codes(check), "BLOCK_TARGET_NODE") {
		t.Fatalf("cordoned: %s", codes(check))
	}
	params.TargetNode = "node-2"
	check, _ = service.CheckMigration(ctx, admin, cluster.ID, params)
	if !check.Network || !strings.Contains(codes(check), "BLOCK_AFFINITY") || !strings.Contains(codes(check), "BLOCK_NODE_DISK") {
		t.Fatalf("node-2: %+v %s", check, codes(check))
	}
	delete(dig(memory.objects["/apis/apps/v1/namespaces/shop/deployments/db"], "spec", "template", "spec").(map[string]any), "nodeSelector")
	nodeUsageCache.Store(cluster.ID, usageEntry{at: time.Now(), used: map[string]int64{"/var/lib/rancher/k3s/storage/pvc-1_shop_db-data": 3 << 30}})
	check, _ = service.CheckMigration(ctx, admin, cluster.ID, params)
	if check.Blocked || check.CopySeconds != (3<<30)/networkCopyRate {
		t.Fatalf("network estimate: %+v %s", check, codes(check))
	}
	params.StartAt = time.Now().Add(-time.Hour)
	if _, err := service.StartMigration(ctx, admin, cluster.ID, params); err == nil {
		t.Fatal("a start in the past is refused")
	}
}

// A scheduled task waits without freezing its objects and can be
// cancelled before it starts.
func TestScheduledTaskWaits(t *testing.T) {
	service, _, cluster := migrationFixture(t)
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	run := &blockingRun{started: make(chan struct{})}
	runners["blocking"] = func(json.RawMessage) (taskRunner, error) { return run, nil }
	ctx := context.Background()
	task, err := service.startTask(ctx, admin, cluster, "blocking", "later", MigrateParams{StartAt: time.Now().Add(time.Hour)}, true, objectLock("shop", "Deployment", "db"))
	if err != nil || task.StartAt.IsZero() {
		t.Fatalf("scheduled: %+v %v", task, err)
	}
	scale := map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "db", "namespace": "shop"}, "spec": map[string]any{"replicas": 2}}
	if plan, _ := service.Plan(ctx, admin, cluster.ID, []map[string]any{scale}); plan.Blocked {
		t.Fatalf("not frozen before it starts: %+v", plan.Checks)
	}
	if _, err := service.TaskAction(ctx, admin, cluster.ID, task.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	waitState(t, service, task.ID, "cancelled")
	select {
	case <-run.started:
		t.Fatal("the task never started")
	default:
	}
}
