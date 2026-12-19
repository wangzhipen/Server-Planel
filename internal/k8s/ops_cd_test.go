package k8s

import (
	"strings"
	"testing"
)

func TestBuildLogRetentionObjectsAndLogsQL(t *testing.T) {
	objs := buildLogRetentionObjects(LogRetentionInstallInput{RetentionDays: 14, DiskLimitGiB: 25})
	if len(objs) != 8 {
		t.Fatalf("expected 8 objects (Namespace, Service, StatefulSet, ServiceAccount, ClusterRole, ClusterRoleBinding, ConfigMap, DaemonSet), got %d", len(objs))
	}
	q := buildLogsQL(LogRetentionQueryInput{Namespace: "prod", Pod: "api-", Keyword: "panic", SinceMinutes: 120})
	for _, want := range []string{"_time:120m", `kubernetes.namespace_name:="prod"`, `kubernetes.pod_name:"api-"`, `"panic"`} {
		if !strings.Contains(q, want) {
			t.Fatalf("query %q missing %q", q, want)
		}
	}
	lines := parseVictoriaLogsJSONLines([]byte(`{"_time":"2026-11-24T10:00:00Z","_msg":"boom","kubernetes.namespace_name":"prod","kubernetes.pod_name":"api-1","kubernetes.container_name":"app"}` + "\n"))
	if len(lines) != 1 || lines[0].Pod != "api-1" || lines[0].Message != "boom" {
		t.Fatalf("unexpected parsed log lines: %+v", lines)
	}
}

func TestInspectObjectDrift(t *testing.T) {
	// Panel-only managed object should not report drift.
	clean := map[string]any{
		"metadata": map[string]any{
			"name":      "web",
			"namespace": "prod",
			"managedFields": []any{
				map[string]any{"manager": "server-panel", "time": "2026-11-24T09:00:00Z"},
				map[string]any{"manager": "kube-controller-manager", "subresource": "status"},
			},
		},
	}
	if _, drifted := inspectObjectDrift("Deployment", clean); drifted {
		t.Fatal("expected no drift for panel-only managed object")
	}

	// kubectl edit on a Secret should flag high severity sensitive drift.
	driftedSecret := map[string]any{
		"metadata": map[string]any{
			"name":      "db-creds",
			"namespace": "prod",
			"managedFields": []any{
				map[string]any{"manager": "server-panel", "time": "2026-11-24T09:00:00Z"},
				map[string]any{"manager": "kubectl-edit", "time": "2026-11-24T10:00:00Z"},
			},
		},
	}
	item, drifted := inspectObjectDrift("Secret", driftedSecret)
	if !drifted || !item.Sensitive || item.Severity != "high" {
		t.Fatalf("expected high-severity sensitive drift, got %+v (drifted=%v)", item, drifted)
	}
}

func TestBuildClusterDBObjects(t *testing.T) {
	objs, err := buildClusterDBObjects(ClusterDBInput{
		Namespace:  "prod",
		Name:       "orders-db",
		Engine:     "postgres",
		StorageGiB: 20,
		Replicas:   2,
	})
	if err != nil {
		t.Fatalf("buildClusterDBObjects failed: %v", err)
	}
	// Secret, Service, StatefulSet, CronJob, PodDisruptionBudget
	if len(objs) != 5 {
		t.Fatalf("expected 5 objects for multi-replica cluster DB, got %d", len(objs))
	}
	if _, err := buildClusterDBObjects(ClusterDBInput{Name: "INVALID_NAME", Engine: "postgres"}); err == nil {
		t.Fatal("expected invalid name error")
	}
	if _, err := buildClusterDBObjects(ClusterDBInput{Name: "db1", Engine: "oracle"}); err == nil {
		t.Fatal("expected unsupported engine error")
	}
}

func TestVerifyManifestObjects(t *testing.T) {
	issues := verifyManifestObjects([]map[string]any{
		{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "api"}},
		{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": map[string]any{"name": "data"}, "spec": map[string]any{}},
		{"kind": "Service", "metadata": map[string]any{"name": "broken"}},
	}, "sp-verify-12345678")
	if len(issues) != 2 {
		t.Fatalf("expected 2 issues (missing StorageClass + missing apiVersion), got %d: %+v", len(issues), issues)
	}
}

func TestNodeReadyAndMatchHost(t *testing.T) {
	node := map[string]any{
		"status": map[string]any{
			"conditions": []any{
				map[string]any{"type": "Ready", "status": "False", "reason": "KubeletNotReady", "message": "node down"},
			},
			"addresses": []any{
				map[string]any{"type": "InternalIP", "address": "10.0.0.12"},
			},
		},
	}
	ready, reason, _ := nodeReadyCondition(node)
	if ready || reason != "KubeletNotReady" {
		t.Fatalf("unexpected ready condition: ready=%v reason=%q", ready, reason)
	}
	if ip := nodeInternalIP(node); ip != "10.0.0.12" {
		t.Fatalf("unexpected internal IP: %q", ip)
	}
	hostID := matchClusterHostID(Cluster{HostID: "host-a", ServerHosts: []string{"host-a", "10.0.0.12"}}, "node-2", "10.0.0.12")
	if hostID != "10.0.0.12" {
		t.Fatalf("expected matched host 10.0.0.12, got %q", hostID)
	}
}
