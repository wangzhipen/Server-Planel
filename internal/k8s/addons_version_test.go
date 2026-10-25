package k8s

import "testing"

func TestAddonVersions(t *testing.T) {
	if !olderVersion("v1.15.3", "v1.16.0") || olderVersion("v1.16.0", "v1.15.3") || olderVersion("v3.1.6", "v3.1.6") || !olderVersion("v3.1", "v3.1.1") {
		t.Fatal("version order")
	}
	labelled := map[string]any{"metadata": map[string]any{"labels": map[string]any{AddonVersionLabel: "v3.1.6"}}}
	if got := installedAddonVersion(labelled, nil); got != "v3.1.6" {
		t.Fatalf("label: %q", got)
	}
	deployment := map[string]any{"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"image": "docker.m.daocloud.io/traefik:v3.1.4"}}}}}}
	if got := installedAddonVersion(map[string]any{}, []map[string]any{deployment}); got != "v3.1.4" {
		t.Fatalf("image tag: %q", got)
	}
	objects, err := addonObjects(Addons[0], 0)
	if err != nil || str(objects[0], "metadata", "labels", AddonVersionLabel) != Addons[0].Version {
		t.Fatalf("objects carry the version: %v", err)
	}
}
