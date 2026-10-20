package helmlite

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRealCharts renders downloaded charts when HELMLITE_CHARTS names a
// folder of .tgz files, writing <chart>.ours.json next to them for a
// comparison with the Helm SDK. Values come from <chart>.values.yaml.
func TestRealCharts(t *testing.T) {
	dir := os.Getenv("HELMLITE_CHARTS")
	if dir == "" {
		t.Skip("HELMLITE_CHARTS is not set")
	}
	archives, _ := filepath.Glob(filepath.Join(dir, "*.tgz"))
	for _, archive := range archives {
		data, _ := os.ReadFile(archive)
		chart, err := LoadArchive(data)
		if err != nil {
			t.Fatalf("%s: %v", archive, err)
		}
		userText, _ := os.ReadFile(strings.TrimSuffix(archive, ".tgz") + ".values.yaml")
		user, err := ParseValues(string(userText))
		if err != nil {
			t.Fatal(err)
		}
		values, warnings, err := Prepare(chart, user)
		if err != nil {
			t.Fatalf("%s: %v", archive, err)
		}
		rendered, err := Render(chart, values, Options{Release: ReleaseInfo{Name: "demo", Namespace: "apps", Revision: 1, IsInstall: true}, KubeVersion: "v1.30.4+k3s1", APIVersions: []string{"v1", "apps/v1", "batch/v1", "networking.k8s.io/v1", "policy/v1", "autoscaling/v2"}})
		if err != nil {
			t.Fatalf("%s: %v", archive, err)
		}
		manifests, _, err := Split(rendered, "apps", func(string, string) bool { return true })
		if err != nil {
			t.Fatalf("%s: %v", archive, err)
		}
		t.Logf("%s: %d templates, %d objects, warnings %v", filepath.Base(archive), len(rendered), len(manifests), warnings)
		out, _ := json.MarshalIndent(rendered, "", " ")
		_ = os.WriteFile(strings.TrimSuffix(archive, ".tgz")+".ours.json", out, 0o600)
	}
}
