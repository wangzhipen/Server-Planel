package main

import (
	"strings"
	"testing"

	v8contracts "github.com/dapenginfo/server-panel-v4/contracts"
	"github.com/goccy/go-yaml"
)

func TestContractGeneratorBuildsModelsAndClientFromHostContract(t *testing.T) {
	source := contractSource{}
	if err := yaml.Unmarshal(v8contracts.HostYAML(), &source); err != nil {
		t.Fatal(err)
	}
	model := generatedGoModels(source)
	if !strings.Contains(model, "type V8Host struct") || strings.Contains(model, "CredentialID") {
		t.Fatalf("generated model does not match contract: %s", model)
	}
	client := generatedClient(v8contracts.Hash())
	if !strings.Contains(client, "getHost") || !strings.Contains(client, "getDashboardOperations") || !strings.Contains(client, "getServiceLogs") || !strings.Contains(client, "serviceAction") || !strings.Contains(client, "createCredential") || !strings.Contains(client, "updateCredential") || !strings.Contains(client, "deleteCredential") || !strings.Contains(client, v8contracts.Hash()) {
		t.Fatalf("generated client is incomplete: %s", client)
	}
	routes := generatedGoRoutes(source, v8contracts.Hash())
	if !strings.Contains(routes, `Name: "hosts.list"`) || !strings.Contains(routes, `Path: "/api/v8/hosts/{hostId}"`) {
		t.Fatalf("generated routes are incomplete: %s", routes)
	}
}

func TestHostInputPreservesEnabledPresenceWithoutChangingOtherOptionalBooleans(t *testing.T) {
	source := allContractSource()
	model := generatedGoModels(source)
	if !strings.Contains(model, "Enabled *bool `json:\"enabled\"`") {
		t.Fatal("explicit false cannot be distinguished from omitted enabled")
	}
	types := generatedTypes(source)
	if !strings.Contains(types, "enabled?: boolean") {
		t.Fatal("client cannot omit management state")
	}
}

func TestContractGeneratorMergesPhaseTwoSources(t *testing.T) {
	source := allContractSource()
	model := generatedGoModels(source)
	for _, marker := range []string{"type V8DockerSnapshot struct", "type V8MCPInvokeRequest struct", "type V8AIChatRequest struct"} {
		if !strings.Contains(model, marker) {
			t.Fatalf("generated model is missing %s", marker)
		}
	}
	routes := generatedGoRoutes(source, "phase-two-hash")
	for _, marker := range []string{"/api/v8/hosts/{hostId}/docker", "/api/v8/hosts/{hostId}/services/{serviceName}/action", "/api/v8/mcp/invoke", "/api/v8/ai/chat", "/api/v8/credentials/{credentialId}"} {
		if !strings.Contains(routes, marker) {
			t.Fatalf("generated routes are missing %s", marker)
		}
	}
	if got := ginPath("/api/v8/hosts/{hostId}/docker"); got != "/hosts/:hostId/docker" {
		t.Fatalf("generated Gin path is not group-relative: %q", got)
	}
	client := generatedClient(v8contracts.Hash())
	for _, marker := range []string{
		`request("/api/v8/vmlab/networks", options)`,
		`function startVMLabInstance(instanceID, payload, options)`,
		`function stopVMLabInstance(instanceID, payload, options)`,
		`function restartVMLabInstance(instanceID, payload, options)`,
		`function reconcileVMLabInstance(instanceID, options)`,
		`/api/v8/vmlab/instances/{instanceId}/start`,
		`/api/v8/vmlab/instances/{instanceId}/stop`,
		`/api/v8/vmlab/instances/{instanceId}/reconcile`,
	} {
		if !strings.Contains(client, marker) {
			t.Fatalf("generated VMLab client is missing route behavior %q", marker)
		}
	}
	if strings.Contains(client, `path("vmlab.`) {
		t.Fatal("generated VMLab client contains an unresolved route lookup")
	}
}

func TestGeneratedHostClientOnlyInvalidatesContextForHostAuthorizationDenial(t *testing.T) {
	client := generatedClient(v8contracts.Hash())
	for _, marker := range []string{
		`error && error.body && typeof error.body.message === "string"`,
		`if (message === "host access denied"`,
		`window.dispatchEvent(new CustomEvent("server-panel:host-access-error"`,
	} {
		if !strings.Contains(client, marker) {
			t.Fatalf("generated client does not guard host-context invalidation with %q", marker)
		}
	}
	if strings.Contains(client, `error.status === 403 || error.status === 404`) {
		t.Fatal("generated client invalidates host context based only on a generic HTTP status")
	}
}
