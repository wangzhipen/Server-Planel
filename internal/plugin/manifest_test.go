package plugin

import "testing"

func TestPluginManifestRejectsSecretAndCoreDatabaseCapabilities(t *testing.T) {
	for _, capability := range []string{"read-secret", "core.db.write", "permission-bypass"} {
		if valid(Plugin{ID: "demo", Name: "Demo", Version: "1", Capabilities: []string{capability}}) {
			t.Fatalf("capability %q should be rejected", capability)
		}
	}
	if !valid(Plugin{ID: "demo", Name: "Demo", Version: "1", Capabilities: []string{"ui:panel"}, Permissions: []string{"host:read"}}) {
		t.Fatal("safe manifest should be accepted")
	}
}
