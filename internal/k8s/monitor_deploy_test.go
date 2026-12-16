package k8s

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var monitorAdmin = hosts.User{ID: "u-admin", Role: RoleAdmin}

func monitorCluster(t *testing.T, nodeMemory string) (*Service, *fakeAPI) {
	t.Helper()
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.objects["/api/v1/nodes/node-1"] = map[string]any{"apiVersion": "v1", "kind": "Node", "metadata": map[string]any{"name": "node-1"}, "status": map[string]any{"allocatable": map[string]any{"memory": nodeMemory}}}
	api.memory.objects["/api/v1/namespaces/shop/pods/web-1"] = map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "web-1", "namespace": "shop"}, "spec": map[string]any{"nodeName": "node-1", "containers": []any{map[string]any{"name": "web", "resources": map[string]any{"requests": map[string]any{"memory": "512Mi"}}}}}, "status": map[string]any{"phase": "Running"}}
	api.memory.objects["/apis/storage.k8s.io/v1/storageclasses/local-path"] = map[string]any{"apiVersion": "storage.k8s.io/v1", "kind": "StorageClass", "metadata": map[string]any{"name": "local-path", "annotations": map[string]any{"storageclass.kubernetes.io/is-default-class": "true"}}}
	return service, api
}

func checkCodes(checks []Check) string {
	codes := []string{}
	for _, check := range checks {
		codes = append(codes, check.Code)
	}
	return strings.Join(codes, ",")
}

func TestMonitorPreflightSizesTheStackToTheFreeMemory(t *testing.T) {
	service, api := monitorCluster(t, "4Gi")
	api.memory.objects["/api/v1/namespaces/obs/services/prometheus-server"] = map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": map[string]any{"name": "prometheus-server", "namespace": "obs"}, "spec": map[string]any{"ports": []any{map[string]any{"port": 9090}}}}
	preflight, err := service.MonitorPreflight(context.Background(), monitorAdmin, "c1")
	if err != nil {
		t.Fatal(err)
	}
	if preflight.FreeMemoryMB != 4096-512 || preflight.DefaultStorage != "local-path" || !preflight.Allowed || preflight.Recommended == "" {
		t.Fatalf("preflight=%+v", preflight)
	}
	if preflight.Existing != "obs/prometheus-server" || preflight.ExistingPort != 9090 || !strings.Contains(checkCodes(preflight.Checks), "EXISTING") {
		t.Fatalf("a Prometheus already in the cluster must be offered: %+v", preflight)
	}

	small, _ := monitorCluster(t, "900Mi")
	tight, _ := small.MonitorPreflight(context.Background(), monitorAdmin, "c1")
	if tight.Allowed || !strings.Contains(checkCodes(tight.Checks), "NO_FIT") {
		t.Fatalf("388 MB free cannot take the smallest stack: %+v", tight)
	}
}

func TestMonitorDeployAppliesTheStackAndWaitsForIt(t *testing.T) {
	monitorPoll = 20 * time.Millisecond
	defer func() { monitorPoll = 10 * time.Second }()
	service, api := monitorCluster(t, "4Gi")
	ctx := context.Background()
	if _, _, err := service.MonitorPlan(ctx, hosts.User{ID: "u-ro", Role: "operator"}, "c1", "mini"); !errors.Is(err, ErrDenied) {
		t.Errorf("only administrators deploy monitoring: %v", err)
	}
	if _, _, err := service.MonitorPlan(ctx, monitorAdmin, "c1", "huge"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown tier must be refused: %v", err)
	}
	plan, objects, err := service.MonitorPlan(ctx, monitorAdmin, "c1", "mini")
	if err != nil || plan.Blocked {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
	if str(objects[0], "kind") != "Namespace" || str(objects[0], "metadata", "labels", "pod-security.kubernetes.io/enforce") != "privileged" {
		t.Fatalf("the system namespace comes first with its Pod Security level: %v", objects[0])
	}
	// The stack's pods are up already, so the wait ends at its first look.
	api.memory.objects["/api/v1/namespaces/"+SystemNamespace+"/pods/prometheus-0"] = map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "prometheus-0", "namespace": SystemNamespace, "labels": map[string]any{monitorLabel: monitorPart, "app": "prometheus"}}, "status": map[string]any{"containerStatuses": []any{map[string]any{"ready": true}}}}
	input := ApplyInput{Digest: plan.Digest}
	for _, need := range plan.Decision.Confirmations {
		input.Confirmed = append(input.Confirmed, fmt.Sprintf("%d:%s", need.Index, need.Code))
	}
	if _, err := service.MonitorApply(ctx, monitorAdmin, "c1", "mini", input); err != nil {
		t.Fatal(err)
	}
	config, _ := service.Store.monitorConfig(ctx, "c1")
	if config.Mode != "deployed" || config.Tier != "mini" || config.Namespace != SystemNamespace || config.Service != PrometheusService {
		t.Fatalf("config=%+v", config)
	}
	deployments := 0
	for path := range api.memory.objects {
		if strings.HasPrefix(path, "/apis/apps/v1/namespaces/"+SystemNamespace+"/") {
			deployments++
		}
	}
	if deployments == 0 {
		t.Fatal("the stack's workloads must be applied")
	}
	var task Task
	for _, item := range mustTasks(service.Store.tasks(ctx, "c1", "")) {
		if item.Kind == "monitor" {
			task = item
		}
	}
	if task.ID == "" {
		t.Fatal("the rollout wait must run as a task")
	}
	if done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack"); done.State != "succeeded" {
		t.Fatalf("monitor task %s: %s", done.State, done.Error)
	}
	status, err := service.MonitorStatus(ctx, monitorAdmin, "c1")
	if err != nil || len(status.Components) == 0 || status.Reachable {
		t.Fatalf("status lists the stack and says Prometheus does not answer yet: %+v %v", status, err)
	}

	// Removing it deletes the stack, not the cluster's own workloads.
	if err := service.RemoveMonitoring(ctx, monitorAdmin, "c1"); err != nil {
		t.Fatal(err)
	}
	for path := range api.memory.objects {
		if strings.HasPrefix(path, "/apis/apps/v1/namespaces/"+SystemNamespace+"/") {
			t.Errorf("%s is still there", path)
		}
	}
	if api.memory.get("/api/v1/namespaces/shop/pods/web-1") == nil {
		t.Error("the cluster's own pods must stay")
	}
	if config, _ := service.Store.monitorConfig(ctx, "c1"); config.Mode != "" {
		t.Errorf("the configuration must be forgotten: %+v", config)
	}
}

func TestConnectPrometheusGrantsOnlyThatServiceAndForgetsItAgain(t *testing.T) {
	service, api := monitorCluster(t, "4Gi")
	ctx := context.Background()
	for name, args := range map[string][3]any{
		"bad namespace": {"Obs NS", "prometheus-server", 9090},
		"bad service":   {"obs", "prom;rm", 9090},
		"bad port":      {"obs", "prometheus-server", 0},
	} {
		if _, err := service.ConnectPrometheus(ctx, monitorAdmin, "c1", args[0].(string), args[1].(string), args[2].(int)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := service.ConnectPrometheus(ctx, hosts.User{ID: "u-ro", Role: "operator"}, "c1", "obs", "prometheus-server", 9090); !errors.Is(err, ErrDenied) {
		t.Errorf("only administrators connect Prometheus: %v", err)
	}
	if _, err := service.ConnectPrometheus(ctx, monitorAdmin, "c1", "obs", "prometheus-server", 9090); err == nil {
		t.Fatal("a Prometheus that does not answer must not be connected")
	}
	if config, _ := service.Store.monitorConfig(ctx, "c1"); config.Mode != "" {
		t.Fatal("nothing may be saved when the query fails")
	}
	api.memory.objects["/api/v1/namespaces/obs/services/prometheus-server:9090/proxy/api/v1/query"] = map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": []any{}}}
	config, err := service.ConnectPrometheus(ctx, monitorAdmin, "c1", "obs", "prometheus-server", 9090)
	if err != nil || config.Mode != "external" || config.Namespace != "obs" || config.Port != 9090 {
		t.Fatalf("config=%+v err=%v", config, err)
	}
	role := api.memory.get("/apis/rbac.authorization.k8s.io/v1/namespaces/obs/roles/server-panel-prometheus")
	rules, _ := role["rules"].([]any)
	if len(rules) != 1 || !strings.Contains(fmt.Sprint(rules[0]), "prometheus-server:9090") || !strings.Contains(fmt.Sprint(rules[0]), "services/proxy") {
		t.Fatalf("the Role must allow only that service's proxy: %v", role)
	}
	if err := service.RemoveMonitoring(ctx, monitorAdmin, "c1"); err != nil {
		t.Fatal(err)
	}
	if api.memory.get("/apis/rbac.authorization.k8s.io/v1/namespaces/obs/roles/server-panel-prometheus") != nil || api.memory.get("/apis/rbac.authorization.k8s.io/v1/namespaces/obs/rolebindings/server-panel-prometheus") != nil {
		t.Error("forgetting the Prometheus takes the panel's access away again")
	}
}
