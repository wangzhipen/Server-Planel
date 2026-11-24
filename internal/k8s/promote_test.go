package k8s

import (
	"testing"
)

func TestBuildPromotionDiffAndImageOnlyPatch(t *testing.T) {
	src := map[string]any{
		"metadata": map[string]any{"name": "api", "namespace": "dev"},
		"spec": map[string]any{
			"replicas": float64(1),
			"template": map[string]any{
				"spec": map[string]any{
					"containers": []any{
						map[string]any{
							"name":  "api",
							"image": "registry.local/api:v2.1.0",
							"env":   []any{map[string]any{"name": "FEATURE_X", "value": "1"}, map[string]any{"name": "DB_HOST", "value": "dev-db"}},
						},
					},
				},
			},
		},
	}
	dst := map[string]any{
		"metadata": map[string]any{"name": "api", "namespace": "prod"},
		"spec": map[string]any{
			"replicas": float64(3),
			"template": map[string]any{
				"spec": map[string]any{
					"containers": []any{
						map[string]any{
							"name":  "api",
							"image": "registry.local/api:v2.0.0",
							"env":   []any{map[string]any{"name": "DB_HOST", "value": "prod-db"}},
						},
					},
				},
			},
		},
	}

	input := PromotionInput{
		SourceClusterID: "c1", SourceNamespace: "dev", SourceName: "api",
		TargetClusterID: "c1", TargetNamespace: "prod", TargetName: "api",
		Kind: "Deployment",
	}
	diff := buildPromotionDiff(input, src, dst)
	if diff.ChangedContainers != 1 {
		t.Fatalf("expected 1 changed container, got %d", diff.ChangedContainers)
	}
	if len(diff.EnvKeysOnlySource) != 1 || diff.EnvKeysOnlySource[0] != "api:FEATURE_X" {
		t.Fatalf("unexpected env diff: %v", diff.EnvKeysOnlySource)
	}
	patch, err := promotionPatchObject(diff)
	if err != nil {
		t.Fatalf("promotionPatchObject: %v", err)
	}
	spec := mapOf(patch["spec"])
	if _, hasReplicas := spec["replicas"]; hasReplicas {
		t.Fatalf("promotion patch must not overwrite target replicas")
	}
	containers := anyList(dig(patch, "spec", "template", "spec", "containers"))
	if len(containers) != 1 || str(mapOf(containers[0]), "image") != "registry.local/api:v2.1.0" {
		t.Fatalf("unexpected containers patch: %+v", containers)
	}
	if _, hasEnv := mapOf(containers[0])["env"]; hasEnv {
		t.Fatalf("promotion patch must not overwrite target env/secrets")
	}
}
