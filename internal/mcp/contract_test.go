package mcp

import (
	"testing"

	v8contracts "github.com/dapenginfo/server-panel-v4/contracts"
	"github.com/goccy/go-yaml"
)

func TestBuiltinToolSchemasAreAdvertisedByV8Contract(t *testing.T) {
	var source struct {
		Tools []struct {
			Name       string `yaml:"name"`
			Connector  string `yaml:"connector"`
			Permission string `yaml:"permission"`
			ReadOnly   bool   `yaml:"readOnly"`
		} `yaml:"tools"`
	}
	if err := yaml.Unmarshal(v8contracts.Sources()["mcp.yaml"], &source); err != nil {
		t.Fatal(err)
	}
	advertised := map[string]struct {
		connector, permission string
		readOnly              bool
	}{}
	for _, tool := range source.Tools {
		advertised[tool.Name] = struct {
			connector, permission string
			readOnly              bool
		}{tool.Connector, tool.Permission, tool.ReadOnly}
	}
	for _, manifest := range BuiltinManifests() {
		for _, tool := range manifest.Tools {
			item, ok := advertised[tool.Name]
			if !ok || item.connector != tool.Connector || item.permission != tool.Permission || item.readOnly != tool.ReadOnly {
				t.Fatalf("builtin MCP tool %s is not aligned with contracts/mcp.yaml", tool.Name)
			}
		}
	}
}
