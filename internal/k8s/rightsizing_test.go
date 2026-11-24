package k8s

import (
	"testing"
	"time"
)

func TestParseQuantities(t *testing.T) {
	if got := parseCPUMilli("2"); got != 2000 {
		t.Fatalf("2 cores = %d, want 2000", got)
	}
	if got := parseCPUMilli("150m"); got != 150 {
		t.Fatalf("150m = %d, want 150", got)
	}
	if got := parseCPUMilli("50000000n"); got != 50 {
		t.Fatalf("50000000n = %d, want 50", got)
	}
	if got := parseMemoryBytes("256Mi"); got != 256<<20 {
		t.Fatalf("256Mi = %d", got)
	}
	if got := parseMemoryBytes("1Gi"); got != 1<<30 {
		t.Fatalf("1Gi = %d", got)
	}
}

func TestBuildRightSizingReportClassifiesOverprovisionedIdleAndUnderprovisioned(t *testing.T) {
	workloads := []map[string]any{
		{
			"_kind":    "Deployment",
			"metadata": map[string]any{"name": "web", "namespace": "app"},
			"spec": map[string]any{
				"replicas": float64(2),
				"template": map[string]any{
					"spec": map[string]any{
						"containers": []any{
							map[string]any{
								"name": "web",
								"resources": map[string]any{
									"requests": map[string]any{"cpu": "2", "memory": "2Gi"},
								},
							},
						},
					},
				},
			},
		},
		{
			"_kind":    "Deployment",
			"metadata": map[string]any{"name": "worker", "namespace": "app"},
			"spec": map[string]any{
				"replicas": float64(1),
				"template": map[string]any{
					"spec": map[string]any{
						"containers": []any{
							map[string]any{
								"name": "worker",
								"resources": map[string]any{
									"requests": map[string]any{"cpu": "500m", "memory": "256Mi"},
								},
							},
						},
					},
				},
			},
		},
		{
			"_kind":    "Deployment",
			"metadata": map[string]any{"name": "noreq", "namespace": "app"},
			"spec": map[string]any{
				"replicas": float64(1),
				"template": map[string]any{
					"spec": map[string]any{
						"containers": []any{
							map[string]any{"name": "noreq"},
						},
					},
				},
			},
		},
	}
	usage := map[string]containerUsageSample{
		"Deployment/app/web/web":       {cpuMilli: 100, memoryBytes: 128 << 20, hasCPU: true, hasMemory: true},
		"Deployment/app/worker/worker": {cpuMilli: 2, memoryBytes: 20 << 20, hasCPU: true, hasMemory: true},
	}

	report := buildRightSizingReport("c1", "", "prometheus-7d", workloads, usage, time.Now().UTC())
	if report.Overprovisioned != 1 || report.Idle != 1 || report.Underprovisioned != 1 {
		t.Fatalf("unexpected counts: over=%d idle=%d under=%d items=%+v", report.Overprovisioned, report.Idle, report.Underprovisioned, report.Items)
	}
	if report.SavingsCPUMilli <= 0 || report.SavingsMemoryBytes <= 0 {
		t.Fatalf("expected positive savings, got cpu=%d mem=%d", report.SavingsCPUMilli, report.SavingsMemoryBytes)
	}
}

func TestRightSizingPatchObjectValidation(t *testing.T) {
	obj, err := rightSizingPatchObject(RightSizingApplyInput{
		Kind: "Deployment", Namespace: "app", Name: "web", Container: "web",
		CPURequest: "150m", CPULimit: "300m", MemoryRequest: "160Mi", MemoryLimit: "256Mi",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if str(obj, "kind") != "Deployment" {
		t.Fatalf("kind = %q", str(obj, "kind"))
	}
	if _, err := rightSizingPatchObject(RightSizingApplyInput{Kind: "Pod", Namespace: "app", Name: "x", Container: "c", CPURequest: "100m"}); err == nil {
		t.Fatalf("expected unsupported kind error")
	}
}
