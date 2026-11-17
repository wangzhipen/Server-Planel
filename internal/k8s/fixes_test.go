package k8s

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var fixAdmin = hosts.User{ID: "aiops-auto", Role: RoleAdmin}

func fireAlert(t *testing.T, service *Service, code, subject string) string {
	t.Helper()
	alert := Alert{ID: code + subject, ClusterID: "c1", Code: code, Zh: code, Subject: subject, State: "firing", Since: time.Now()}
	if err := service.Store.saveAlert(context.Background(), alert); err != nil {
		t.Fatal(err)
	}
	return alertID("c1", code, subject)
}

func fastFixes(t *testing.T) {
	poll, settle := fixPoll, fixSettle
	fixPoll, fixSettle = time.Millisecond, 0
	t.Cleanup(func() { fixPoll, fixSettle = poll, settle })
}

func ownedPod(memory *memoryStore, name, uid, phase string, ready bool, restarts int) {
	status := "False"
	if ready {
		status = "True"
	}
	memory.mu.Lock()
	defer memory.mu.Unlock()
	memory.objects["/api/v1/namespaces/shop/pods/"+name] = map[string]any{"metadata": map[string]any{"name": name, "namespace": "shop", "uid": uid,
		"ownerReferences": []any{map[string]any{"kind": "ReplicaSet", "name": "web-abc", "uid": "rs1", "controller": true}}},
		"status": map[string]any{"phase": phase, "conditions": []any{map[string]any{"type": "Ready", "status": status}},
			"containerStatuses": []any{map[string]any{"name": "web", "restartCount": float64(restarts)}}}}
}

func TestPodRestartFixDeletesThePodAndWaitsForASteadyOne(t *testing.T) {
	fastFixes(t)
	service, memory, _ := releaseCluster(t)
	key := fireAlert(t, service, "POD_CRASHLOOP", "shop/web-1 web")
	ownedPod(memory, "web-1", "p1", "Running", false, 7)
	ownedPod(memory, "web-2", "p2", "Running", true, 0) // the controller's replacement
	var said []string
	if err := service.Fix(context.Background(), fixAdmin, FixPodRestart, key, func(line string) { said = append(said, line) }); err != nil {
		t.Fatalf("fix: %v (%v)", err, said)
	}
	if memory.get("/api/v1/namespaces/shop/pods/web-1") != nil || memory.get("/api/v1/namespaces/shop/pods/web-2") == nil {
		t.Fatal("the crash-looping pod was not the one deleted")
	}

	// A replacement that restarts too: the fix gives the alert back.
	key = fireAlert(t, service, "POD_CRASHLOOP", "shop/web-2 web")
	ownedPod(memory, "web-3", "p3", "Running", true, 2)
	if err := service.Fix(context.Background(), fixAdmin, FixPodRestart, key, nil); err == nil || !strings.Contains(err.Error(), "新 Pod 也在重启") {
		t.Fatalf("restarting replacement: %v", err)
	}

	// A pod without a controller is left alone.
	addPod(memory, "bare", nil, 5)
	key = fireAlert(t, service, "POD_CRASHLOOP", "shop/bare web")
	if err := service.Fix(context.Background(), fixAdmin, FixPodRestart, key, nil); err == nil || memory.get("/api/v1/namespaces/shop/pods/bare") == nil {
		t.Fatalf("bare pod: %v", err)
	}
}

func TestFixesRefuseWhatTheyDoNotAnswer(t *testing.T) {
	fastFixes(t)
	service, memory, _ := releaseCluster(t)
	key := fireAlert(t, service, "NODE_MEMORY", "node1")
	if err := service.Fix(context.Background(), fixAdmin, FixPodRestart, key, nil); err == nil {
		t.Fatal("a fix ran for an alert it does not answer")
	}
	if err := service.Fix(context.Background(), fixAdmin, FixPodRestart, "000000000000000000000000", nil); err == nil {
		t.Fatal("a fix ran for an alert that is not firing")
	}
	// No previous revision: the rollback leaves the alert to a person.
	key = fireAlert(t, service, "REPLICAS_UNAVAILABLE", "shop/web")
	if err := service.Fix(context.Background(), fixAdmin, FixRollback, key, nil); err == nil {
		t.Fatal("rolled back without a previous revision")
	}
	if memory.get(shopDeployment) == nil {
		t.Fatal("deployment gone")
	}
}

func TestFailedPodsFixDeletesOnlyFailedPods(t *testing.T) {
	fastFixes(t)
	service, memory, _ := releaseCluster(t)
	key := fireAlert(t, service, "POD_FAILED", "shop")
	ownedPod(memory, "evicted-1", "e1", "Failed", false, 0)
	ownedPod(memory, "evicted-2", "e2", "Failed", false, 0)
	ownedPod(memory, "live", "l1", "Running", true, 0)
	if err := service.Fix(context.Background(), fixAdmin, FixFailedPods, key, nil); err != nil {
		t.Fatal(err)
	}
	if memory.get("/api/v1/namespaces/shop/pods/evicted-1") != nil || memory.get("/api/v1/namespaces/shop/pods/evicted-2") != nil || memory.get("/api/v1/namespaces/shop/pods/live") == nil {
		t.Fatal("wrong pods deleted")
	}
}
