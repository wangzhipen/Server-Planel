package k8s

import (
	"testing"
	"time"
)

func TestEvaluateAvailabilityDetectsAllFiveChecks(t *testing.T) {
	workloads := []map[string]any{
		{
			"_kind":    "Deployment",
			"metadata": map[string]any{"name": "solo", "namespace": "app"},
			"spec": map[string]any{
				"replicas": float64(1),
				"selector": map[string]any{"matchLabels": map[string]any{"app": "solo"}},
				"template": map[string]any{
					"metadata": map[string]any{"labels": map[string]any{"app": "solo"}},
					"spec": map[string]any{
						"containers": []any{map[string]any{"name": "web", "ports": []any{map[string]any{"containerPort": float64(8080)}}}},
					},
				},
			},
		},
		{
			"_kind":    "Deployment",
			"metadata": map[string]any{"name": "clustered", "namespace": "app"},
			"spec": map[string]any{
				"replicas": float64(2),
				"selector": map[string]any{"matchLabels": map[string]any{"app": "clustered"}},
				"template": map[string]any{
					"metadata": map[string]any{"labels": map[string]any{"app": "clustered"}},
					"spec": map[string]any{
						"containers": []any{map[string]any{
							"name":           "api",
							"readinessProbe": map[string]any{"tcpSocket": map[string]any{"port": 80}},
							"livenessProbe":  map[string]any{"tcpSocket": map[string]any{"port": 80}},
						}},
						"volumes": []any{map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": "data-pvc"}}},
					},
				},
			},
		},
	}
	pods := []map[string]any{
		{
			"metadata": map[string]any{
				"name": "clustered-abc-1", "namespace": "app",
				"ownerReferences": []any{map[string]any{"controller": true, "kind": "ReplicaSet", "name": "clustered-abc"}},
			},
			"spec":   map[string]any{"nodeName": "node-1"},
			"status": map[string]any{"phase": "Running"},
		},
		{
			"metadata": map[string]any{
				"name": "clustered-abc-2", "namespace": "app",
				"ownerReferences": []any{map[string]any{"controller": true, "kind": "ReplicaSet", "name": "clustered-abc"}},
			},
			"spec":   map[string]any{"nodeName": "node-1"},
			"status": map[string]any{"phase": "Running"},
		},
	}
	pvcs := []map[string]any{
		{
			"metadata": map[string]any{"name": "data-pvc", "namespace": "app"},
			"spec":     map[string]any{"accessModes": []any{"ReadWriteOnce"}},
		},
	}

	report := evaluateAvailability("c1", "", 2, workloads, pods, nil, pvcs, time.Now().UTC())
	seen := map[string]bool{}
	for _, item := range report.Items {
		seen[item.Code] = true
	}
	for _, code := range []string{AvailSingleReplica, AvailNoProbes, AvailNoPDB, AvailSameNode, AvailLocalStorage} {
		if !seen[code] {
			t.Fatalf("expected finding %s, got %+v", code, report.Items)
		}
	}
	if report.Score >= 100 {
		t.Fatalf("expected degraded score, got %d", report.Score)
	}
}

func TestAvailabilityFixObjects(t *testing.T) {
	wl := map[string]any{
		"metadata": map[string]any{"name": "web", "namespace": "app"},
		"spec": map[string]any{
			"selector": map[string]any{"matchLabels": map[string]any{"app": "web"}},
			"template": map[string]any{
				"metadata": map[string]any{"labels": map[string]any{"app": "web"}},
				"spec": map[string]any{
					"containers": []any{map[string]any{"name": "web", "ports": []any{map[string]any{"containerPort": float64(8080)}}}},
				},
			},
		},
	}
	for _, action := range []string{"scale_two", "create_pdb", "spread_nodes", "add_probes"} {
		objs, _, err := availabilityFixObjectsForWorkload(wl, "Deployment", "app", "web", AvailabilityFixInput{FixAction: action, ProbePath: "/healthz"})
		if err != nil || len(objs) != 1 {
			t.Fatalf("action %s failed: objs=%v err=%v", action, objs, err)
		}
	}
}
