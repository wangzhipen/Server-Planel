package k8s

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestMonitorStackPolicy(t *testing.T) {
	tier, _ := TierByID("mini")
	objects := monitorObjects(tier, true, 0)
	member := Evaluate(PolicyContext{Role: RoleMember, Projects: []string{SystemNamespace}}, objects)
	if member.Allowed {
		t.Fatal("members cannot deploy the monitoring stack")
	}
	plain := Evaluate(PolicyContext{Role: RoleAdmin}, objects)
	if plain.Allowed {
		t.Fatal("server-panel-system stays locked without the panel flag")
	}
	panel := Evaluate(PolicyContext{Role: RoleAdmin, PanelSystem: true}, objects)
	if !panel.Allowed {
		t.Fatalf("admin panel change: %+v", panel.Denials)
	}
	codes := map[string]bool{}
	for _, item := range panel.Confirmations {
		codes[item.Code] = true
	}
	for _, want := range []string{"HOST_NETWORK", "HOST_PID", "HOST_PATH", "CLUSTER_SCOPED"} {
		if !codes[want] {
			t.Errorf("the admin must confirm %s", want)
		}
	}
	for _, object := range objects {
		if _, _, _, err := locate(object); err != nil {
			t.Errorf("%v", err)
		}
	}
	if next := nextMirror("quay.nju.edu.cn/prometheus/prometheus:v2.55.1"); next != "quay.m.daocloud.io/prometheus/prometheus:v2.55.1" {
		t.Fatalf("next mirror %q", next)
	}
	if nextMirror("registry.k8s.io/x:1") != "" {
		t.Fatal("the last mirror has no successor")
	}
}

func TestPrometheusProxyGuard(t *testing.T) {
	ok := "/api/v1/namespaces/server-panel-system/services/prometheus-server:9090/proxy/api/v1/query_range"
	if err := AllowPath("GET", ok, nil); err != nil {
		t.Fatalf("own Prometheus: %v", err)
	}
	for _, bad := range []string{
		"/api/v1/namespaces/server-panel-system/services/prometheus-server:9090/proxy/api/v1/admin/tsdb/delete_series",
		"/api/v1/namespaces/default/services/prometheus:9090/proxy/api/v1/query",
		"/api/v1/namespaces/server-panel-system/services/grafana:3000/proxy/api/v1/query",
	} {
		if err := AllowPath("GET", bad, nil); !errors.Is(err, ErrPathDenied) {
			t.Errorf("%s allowed", bad)
		}
	}
	if AllowPath("POST", ok, nil) == nil {
		t.Error("only reads go to Prometheus")
	}
	if !proxyAllowed("/api/v1/namespaces/monitoring/services/prometheus-k8s:9090/proxy/api/v1/query", "monitoring/prometheus-k8s:9090") {
		t.Error("the registered external Prometheus must be allowed")
	}
	if proxyAllowed("/api/v1/namespaces/monitoring/services/other:9090/proxy/api/v1/query", "monitoring/prometheus-k8s:9090") {
		t.Error("only the registered service")
	}
}

func TestAlertTransitions(t *testing.T) {
	service, _, cluster := newTestService(t)
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	var sent []string
	service.Notify = func(level, title, text string, resolved bool) { sent = append(sent, title) }
	ctx := context.Background()
	step := func(active bool) {
		service.transition(ctx, cluster, "POD_PENDING", "Pod 长时间等待调度", "Pod pending", "default/web-1", "warning", 1, active, 10*time.Minute)
	}
	step(true)
	if len(sent) != 0 {
		t.Fatal("pending alerts do not notify")
	}
	now = now.Add(11 * time.Minute)
	step(true)
	step(true)
	if len(sent) != 1 || !strings.Contains(sent[0], "等待调度") {
		t.Fatalf("one notification when firing: %v", sent)
	}
	if keys, err := service.FiringAlertKeys(ctx); err != nil || !keys[alertID(cluster.ID, "POD_PENDING", "default/web-1")] {
		t.Fatalf("firing keys %v err %v", keys, err)
	}
	now = now.Add(time.Minute)
	step(false)
	step(false)
	if keys, _ := service.FiringAlertKeys(ctx); len(keys) != 0 {
		t.Fatalf("resolved alert still listed as firing: %v", keys)
	}
	if len(sent) != 2 || !strings.Contains(sent[1], "已恢复") {
		t.Fatalf("one notification on recovery: %v", sent)
	}
	alerts, _ := service.Store.alerts(ctx, cluster.ID, true)
	if len(alerts) != 1 || alerts[0].State != "resolved" {
		t.Fatalf("alerts=%+v", alerts)
	}
	if got := subjectOf("{{namespace}}/{{deployment}}{{statefulset}}", map[string]string{"namespace": "dev", "statefulset": "db"}); got != "dev/db" {
		t.Fatalf("subject %q", got)
	}
}

func TestClusterAlertsNameTheHostTheyAreReachedThrough(t *testing.T) {
	service, _, cluster := newTestService(t)
	cluster.Mode, cluster.HostID = "agent", "host-a"
	var hosts []string
	service.Alerts = func(_, hostID, _, _, _ string, _ bool) { hosts = append(hosts, hostID) }
	service.transition(context.Background(), cluster, alertClusterLost, "集群失联", "Cluster unreachable", "", "critical", 1, true, 0)
	relayed := Cluster{ID: "c2", Mode: "direct", RelayHostID: "host-r"}
	direct := Cluster{ID: "c3", Mode: "direct"}
	if len(hosts) != 1 || hosts[0] != "host-a" || clusterAgentHost(relayed) != "host-r" || clusterAgentHost(direct) != "" {
		t.Fatalf("hosts %v relayed %q direct %q", hosts, clusterAgentHost(relayed), clusterAgentHost(direct))
	}
}

func TestCustomMonitoringTier(t *testing.T) {
	tier, ok := TierByID("custom:30:1024:20")
	if !ok || tier.Retention != "30d" || tier.Storage != "20Gi" || tier.SizeLimit != "16384MB" || tier.MemoryMB != 1024 || tier.TotalMB != 1324 {
		t.Fatalf("custom tier: %+v", tier)
	}
	for _, bad := range []string{"custom:0:1024:20", "custom:30:100:20", "custom:30:1024:600", "custom:30:1024", "large"} {
		if _, ok := TierByID(bad); ok {
			t.Fatalf("%s is not a tier", bad)
		}
	}
}

func TestRestartedCopyKeepsTheWholeSpec(t *testing.T) {
	live := map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "sp-prometheus", "namespace": SystemNamespace, "resourceVersion": "9", "managedFields": []any{}, "annotations": map[string]any{"deployment.kubernetes.io/revision": "3"}},
		"spec":     map[string]any{"selector": map[string]any{"matchLabels": map[string]any{"app": "p"}}, "template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"app": "p"}}, "spec": map[string]any{"containers": []any{map[string]any{"name": "p"}}}}},
		"status":   map[string]any{"replicas": 1},
	}
	out := restartedCopy(live, configAnnotation, "abc")
	if out["status"] != nil || str(out, "metadata", "resourceVersion") != "" || dig(out, "metadata", "managedFields") != nil {
		t.Fatalf("server fields kept: %#v", out)
	}
	if dig(out, "spec", "selector") == nil || dig(out, "spec", "template", "spec", "containers") == nil {
		t.Fatal("spec fields dropped")
	}
	if str(out, "spec", "template", "metadata", "annotations", configAnnotation) != "abc" {
		t.Fatal("digest not set")
	}
	if str(out, "metadata", "annotations", "deployment.kubernetes.io/revision") != "" {
		t.Fatal("revision annotation kept")
	}
}
