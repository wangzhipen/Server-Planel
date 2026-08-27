package plugin

import (
	"errors"
	"testing"
)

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

func TestPluginYAMLManifestParsesDeclarativeRuntimeMetadata(t *testing.T) {
	manifest, err := ParseManifest([]byte(`
name: Metrics
version: 1.0.0
description: Read-only host metrics
type: monitoring
frontend: true
backend: false
permissions:
  - host.read
mcpTools:
  - name: metrics.summary
    description: Read-only metrics summary
    permission: host.read
    readOnly: true
    inputSchema:
      type: object
      properties: {}
`))
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Name != "Metrics" || !manifest.Frontend || len(manifest.MCPTools) != 1 {
		t.Fatalf("manifest=%#v", manifest)
	}
	item, err := manifest.Plugin("metrics", "local")
	if err != nil {
		t.Fatal(err)
	}
	if item.ID != "metrics" || item.Status != "installed" || item.MCPTools[0].Name != "metrics.summary" {
		t.Fatalf("plugin=%#v", item)
	}
}

func TestPluginYAMLManifestRejectsExecutableOrSensitiveMetadata(t *testing.T) {
	for _, input := range []string{
		"name: Shell\nversion: 1\ntype: shell\npermissions: [host.read]\nmcpTools: [{name: shell.run, description: run, permission: host.read, readOnly: false}]\n",
		"name: Secrets\nversion: 1\ntype: monitoring\npermissions: [api_key.read]\n",
	} {
		if _, err := ParseManifest([]byte(input)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("manifest error=%v", err)
		}
	}
}
