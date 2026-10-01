package contracts

import (
	"strings"
	"testing"
)

func TestHostContractIsEmbeddedAndHasStableHash(t *testing.T) {
	if len(HostYAML()) == 0 || len(Hash()) != 64 {
		t.Fatalf("embedded host contract is empty: hash=%q", Hash())
	}
	if !strings.Contains(string(HostYAML()), "/api/v8/hosts") {
		t.Fatal("embedded host contract does not advertise the V8 host route")
	}
}

func TestV8ContractSourcesCoverPhaseTwoModules(t *testing.T) {
	sources := Sources()
	for _, name := range []string{"docker.yaml", "mcp.yaml", "ai.yaml"} {
		data, ok := sources[name]
		if !ok || len(data) == 0 {
			t.Fatalf("missing embedded contract source %q", name)
		}
	}
	joined := string(sources["docker.yaml"]) + string(sources["mcp.yaml"]) + string(sources["ai.yaml"])
	for _, marker := range []string{"/api/v8/hosts/{hostId}/docker", "/api/v8/mcp/invoke", "/api/v8/ai/chat"} {
		if !strings.Contains(joined, marker) {
			t.Fatalf("phase two contract is missing %s", marker)
		}
	}
	mcpSource := string(sources["mcp.yaml"])
	for _, tool := range []string{"linux.host.info", "linux.process.list", "docker.container.list", "docker.container.logs"} {
		if !strings.Contains(mcpSource, tool) {
			t.Fatalf("MCP tool contract is missing %s", tool)
		}
	}
}

func TestPluginContractIsEmbeddedAndCoversLifecycle(t *testing.T) {
	source, ok := Sources()["plugin.yaml"]
	if !ok || len(source) == 0 {
		t.Fatal("missing embedded plugin contract")
	}
	for _, marker := range []string{"/api/v8/plugins", "/api/v8/plugins/{pluginId}/state", "V8PluginInstallRequest", "V8PluginContract"} {
		if !strings.Contains(string(source), marker) {
			t.Fatalf("plugin contract is missing %s", marker)
		}
	}
}

func TestDeploymentContractIsEmbeddedAndCoversTaskLifecycle(t *testing.T) {
	source, ok := Sources()["deployment.yaml"]
	if !ok || len(source) == 0 {
		t.Fatal("missing embedded deployment contract")
	}
	for _, marker := range []string{"/api/v8/deployments/catalog", "/api/v8/deployments/plan", "/api/v8/deployments/{taskId}/rollback", "V8DeploymentManifest", "V8DeploymentTask"} {
		if !strings.Contains(string(source), marker) {
			t.Fatalf("deployment contract is missing %s", marker)
		}
	}
}

func TestContractHashIsIndependentOfCheckoutLineEndings(t *testing.T) {
	lf := map[string][]byte{"host.yaml": []byte("routes:\n  - /api/v8/hosts\n")}
	crlf := map[string][]byte{"host.yaml": []byte("routes:\r\n  - /api/v8/hosts\r\n")}
	if hashSources(lf) != hashSources(crlf) {
		t.Fatal("equivalent LF and CRLF contract sources produced different hashes")
	}
}
