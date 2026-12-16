package k8s

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// fakeControllers stands in for the cluster's controllers while a
// migration runs: workloads report their replicas ready, a copy Job gets a
// pod whose log says how the copy went.
func fakeControllers(t *testing.T, memory *memoryStore, copyLog string, copyFails bool) {
	t.Helper()
	savedPoll := waitForPoll
	waitForPoll = 10 * time.Millisecond
	t.Cleanup(func() { waitForPoll = savedPoll })
	memory.applied = func(m *memoryStore, path string, object map[string]any) {
		switch str(object, "kind") {
		case "Deployment", "StatefulSet":
			// Server-side apply keeps the fields this apply does not name.
			if current, ok := m.objects[path]; ok {
				merged := deepCopy(current).(map[string]any)
				mergePatch(merged, object)
				for key := range object {
					delete(object, key)
				}
				for key, value := range merged {
					object[key] = value
				}
			}
			replicas := intOf(dig(object, "spec", "replicas"), 1)
			object["status"] = map[string]any{"replicas": replicas, "readyReplicas": replicas}
		case "Job":
			name := str(object, "metadata", "name")
			pod := "/api/v1/namespaces/shop/pods/" + name + "-abcde"
			m.objects[pod] = map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": name + "-abcde", "namespace": "shop", "labels": map[string]any{"job-name": name}}}
			m.logs[pod] = copyLog
			if copyFails {
				object["status"] = map[string]any{"failed": 1}
			}
		}
	}
}

func migrationTask(t *testing.T, service *Service, params MigrateParams) Task {
	t.Helper()
	task, err := service.StartMigration(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", params)
	if err != nil {
		t.Fatal(err)
	}
	return waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
}

func TestMigratingADeploymentCopiesVerifiesAndSwitchesTheClaim(t *testing.T) {
	service, memory, _ := migrationFixture(t)
	fakeControllers(t, memory, "@@COUNT 120 120 3221225472 3221225472\n@@CHECKSUM ok\n@@DONE\n", false)
	done := migrationTask(t, service, MigrateParams{Kind: "Deployment", Namespace: "shop", Workload: "db", Volume: "data", TargetSize: "10Gi", CopyData: true, Checksum: true})
	if done.State != "succeeded" {
		t.Fatalf("migration %s: %s\n%s", done.State, done.Error, strings.Join(done.Log, "\n"))
	}
	target := done.Data["target"]
	if !strings.HasPrefix(target, "db-data-m") {
		t.Fatalf("target claim %q", target)
	}
	claim := memory.get("/api/v1/namespaces/shop/persistentvolumeclaims/" + target)
	if str(claim, "spec", "resources", "requests", "storage") != "10Gi" || fmt.Sprint(dig(claim, "spec", "accessModes")) != "[ReadWriteOnce]" {
		t.Fatalf("the new claim: %v", claim)
	}
	var job map[string]any
	for path, object := range memory.objects {
		if strings.Contains(path, "/jobs/sp-copy-") {
			job = object
		}
	}
	spec := dig(job, "spec", "template", "spec")
	text := fmt.Sprint(spec)
	if !strings.Contains(text, "claimName:db-data readOnly:true") || !strings.Contains(text, "claimName:"+target) || !strings.Contains(text, "md5sum") {
		t.Fatalf("the copy reads the old claim read-only, writes the new one and compares checksums: %s", text)
	}
	deployment := memory.get("/apis/apps/v1/namespaces/shop/deployments/db")
	if intOf(dig(deployment, "spec", "replicas"), 0) != 1 {
		t.Errorf("the replicas come back: %v", deployment)
	}
	if memory.get("/api/v1/namespaces/shop/persistentvolumeclaims/db-data") == nil {
		t.Error("the old claim is kept until the user deletes it")
	}
	if !strings.Contains(strings.Join(done.Log, "\n"), "逐文件校验和一致") {
		t.Error("the log must say the checksums matched")
	}
}

func TestAFailedCopyRemovesTheNewClaimAndRestartsTheWorkload(t *testing.T) {
	service, memory, _ := migrationFixture(t)
	fakeControllers(t, memory, "@@COUNT 120 119 3221225472 3221220000\n@@FAIL count\n", true)
	done := migrationTask(t, service, MigrateParams{Kind: "Deployment", Namespace: "shop", Workload: "db", Volume: "data", TargetSize: "10Gi", CopyData: true})
	if done.State != "rolledBack" || !strings.Contains(done.Error, "文件数量不一致") {
		t.Fatalf("a failed copy before the switch rolls back: %s %s", done.State, done.Error)
	}
	if target := done.Data["target"]; target == "" || memory.get("/api/v1/namespaces/shop/persistentvolumeclaims/"+target) != nil {
		t.Fatalf("the new claim %q must be removed again", target)
	}
	if intOf(dig(memory.get("/apis/apps/v1/namespaces/shop/deployments/db"), "spec", "replicas"), 0) != 1 {
		t.Error("the workload must run again with its old replicas")
	}
	if memory.get("/api/v1/namespaces/shop/persistentvolumeclaims/db-data") == nil {
		t.Error("the old claim must be untouched")
	}
}

func TestMigratingAStatefulSetRecreatesItWithTheNewTemplate(t *testing.T) {
	service, memory, _ := migrationFixture(t)
	memory.objects["/apis/apps/v1/namespaces/shop/statefulsets/cache"] = map[string]any{"apiVersion": "apps/v1", "kind": "StatefulSet", "metadata": map[string]any{"name": "cache", "namespace": "shop", "uid": "sts-1", "resourceVersion": "9"},
		"spec": map[string]any{"replicas": 2, "serviceName": "cache",
			"template":             map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "redis", "image": "redis:7", "volumeMounts": []any{map[string]any{"name": "data", "mountPath": "/data"}}}}}},
			"volumeClaimTemplates": []any{map[string]any{"metadata": map[string]any{"name": "data"}, "spec": map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}}}}}}}
	for index := 0; index < 2; index++ {
		name := fmt.Sprintf("data-cache-%d", index)
		memory.objects["/api/v1/namespaces/shop/persistentvolumeclaims/"+name] = map[string]any{"metadata": map[string]any{"name": name, "namespace": "shop"}, "spec": map[string]any{"storageClassName": "local-path", "resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}}}, "status": map[string]any{"phase": "Bound"}}
	}
	fakeControllers(t, memory, "@@COUNT 3 3 100 100\n@@DONE\n", false)
	done := migrationTask(t, service, MigrateParams{Kind: "StatefulSet", Namespace: "shop", Workload: "cache", Volume: "data", TargetSize: "5Gi", CopyData: true})
	if done.State != "succeeded" {
		t.Fatalf("migration %s: %s\n%s", done.State, done.Error, strings.Join(done.Log, "\n"))
	}
	template := done.Data["template"]
	sts := memory.get("/apis/apps/v1/namespaces/shop/statefulsets/cache")
	if !hasTemplate(sts, template) || hasTemplate(sts, "data") || dig(sts, "metadata", "uid") != nil {
		t.Fatalf("the StatefulSet is recreated with template %s only: %v", template, sts)
	}
	if !strings.Contains(fmt.Sprint(dig(sts, "spec", "template")), "name:"+template) {
		t.Error("the container mounts the new template")
	}
	if intOf(dig(sts, "spec", "replicas"), 0) != 2 {
		t.Error("both replicas come back")
	}
	for index := 0; index < 2; index++ {
		if memory.get(fmt.Sprintf("/api/v1/namespaces/shop/persistentvolumeclaims/%s-cache-%d", template, index)) == nil {
			t.Errorf("replica %d's new claim is missing", index)
		}
		if memory.get(fmt.Sprintf("/api/v1/namespaces/shop/persistentvolumeclaims/data-cache-%d", index)) == nil {
			t.Errorf("replica %d's old claim must be kept", index)
		}
	}
	jobs := 0
	for path := range memory.objects {
		if strings.Contains(path, "/jobs/sp-copy-") {
			jobs++
		}
	}
	if jobs != 2 {
		t.Errorf("one copy per replica, got %d", jobs)
	}
	orphaned := false
	for _, path := range memory.deletes {
		orphaned = orphaned || path == "/apis/apps/v1/namespaces/shop/statefulsets/cache"
	}
	if !orphaned {
		t.Error("the old StatefulSet must be deleted (keeping its pods and claims)")
	}
}

func TestStartMigrationChecksItsInput(t *testing.T) {
	service, _, _ := migrationFixture(t)
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	for name, params := range map[string]MigrateParams{
		"kind":      {Kind: "DaemonSet", Namespace: "shop", Workload: "db", Volume: "data", TargetSize: "10Gi"},
		"namespace": {Kind: "Deployment", Namespace: "Shop!", Workload: "db", Volume: "data", TargetSize: "10Gi"},
		"size":      {Kind: "Deployment", Namespace: "shop", Workload: "db", Volume: "data", TargetSize: "lots"},
		"class":     {Kind: "Deployment", Namespace: "shop", Workload: "db", Volume: "data", TargetSize: "10Gi", TargetClass: "a b"},
		"node":      {Kind: "Deployment", Namespace: "shop", Workload: "db", Volume: "data", TargetSize: "10Gi", TargetNode: "Node_1"},
		"too small": {Kind: "Deployment", Namespace: "shop", Workload: "db", Volume: "data", TargetSize: "2Gi", CopyData: true},
	} {
		if _, err := service.StartMigration(ctx, admin, "c1", params); err == nil {
			t.Errorf("%s: must be refused", name)
		}
	}
	if _, err := service.StartMigration(ctx, hosts.User{ID: "u-ro", Role: RoleReadOnly}, "c1", MigrateParams{Kind: "Deployment", Namespace: "shop", Workload: "db", Volume: "data", TargetSize: "10Gi"}); err == nil {
		t.Error("read-only users cannot migrate")
	}
}
