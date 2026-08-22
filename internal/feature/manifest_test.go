package feature

import "testing"

func TestManifestIsBackendOwnedAndHashStable(t *testing.T) {
	manifest := Manifest()
	for _, name := range []string{"monitoring", "terminal", "files", "docker", "database", "ai"} {
		item, ok := manifest[name]
		if !ok || !item.Enabled || item.Version == "" {
			t.Fatalf("feature %q missing or disabled: %#v", name, item)
		}
	}
	if len(Hash()) != 64 {
		t.Fatalf("feature hash = %q", Hash())
	}
}
