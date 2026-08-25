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
	if !strings.Contains(client, "getHost") || !strings.Contains(client, v8contracts.Hash()) {
		t.Fatalf("generated client is incomplete: %s", client)
	}
	routes := generatedGoRoutes(source, v8contracts.Hash())
	if !strings.Contains(routes, `Name: "hosts.list"`) || !strings.Contains(routes, `Path: "/api/v8/hosts/{hostId}"`) {
		t.Fatalf("generated routes are incomplete: %s", routes)
	}
}
