package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	v8contracts "github.com/dapenginfo/server-panel-v4/contracts"
	v8generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/contract"
	"github.com/goccy/go-yaml"
)

type contractSource struct {
	Routes []routeDefinition           `yaml:"routes"`
	Schema map[string]schemaDefinition `yaml:"schema"`
}

type routeDefinition struct {
	Name       string `yaml:"name"`
	Method     string `yaml:"method"`
	Path       string `yaml:"path"`
	Request    string `yaml:"request"`
	Response   string `yaml:"response"`
	Permission string `yaml:"permission"`
}

type schemaDefinition struct {
	Fields   map[string]string `yaml:"fields"`
	Presence []string          `yaml:"presence"`
}

func main() {
	source := allContractSource()
	if len(source.Schema) == 0 || len(source.Routes) == 0 {
		panic("V8 contract has no routes or schema definitions")
	}

	hash := v8contracts.Hash()
	client := generatedClient(source, hash)
	types := generatedTypes(source)
	model := generatedGoModels(source)
	routes := generatedGoRoutes(source, hash)
	// Single canonical frontend client + single embedded static runtime copy.
	for _, path := range []string{
		filepath.Join("frontend", "src", "api", "generated", "v8.js"),
		filepath.Join("web", "static", "generated", "v8-api.js"),
	} {
		writeFile(path, []byte(client))
	}
	writeFile(filepath.Join("frontend", "src", "api", "generated", "v8.d.ts"), []byte(types))
	writeFile(filepath.Join("internal", "api", "generated", "host.go"), []byte(model))
	writeFile(filepath.Join("internal", "api", "generated", "routes.go"), []byte(routes))
	// Render api-contract.js directly from the in-memory contractSource instead
	// of calling contract.JavaScript(), which would read the previously compiled
	// internal/api/generated package and write a stale file on the first run.
	writeFile(filepath.Join("web", "static", "generated", "api-contract.js"), []byte(generatedAPIContractJS(source)))
}

func generatedAPIContractJS(source contractSource) string {
	raw := make([]v8generated.Route, 0, len(source.Routes))
	for _, route := range source.Routes {
		raw = append(raw, v8generated.Route{
			Name:       route.Name,
			Method:     route.Method,
			Path:       route.Path,
			Request:    route.Request,
			Response:   route.Response,
			Permission: route.Permission,
		})
	}
	return contract.JavaScriptFromRoutes(contract.RoutesFromGenerated(raw))
}

func allContractSource() contractSource {
	merged := contractSource{Schema: map[string]schemaDefinition{}}
	sources := v8contracts.Sources()
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		current := contractSource{}
		if err := yaml.Unmarshal(sources[name], &current); err != nil {
			panic(fmt.Errorf("parse %s: %w", name, err))
		}
		merged.Routes = append(merged.Routes, current.Routes...)
		for schemaName, schema := range current.Schema {
			if _, exists := merged.Schema[schemaName]; exists {
				panic("duplicate V8 contract schema: " + schemaName)
			}
			merged.Schema[schemaName] = schema
		}
	}
	return merged
}

func writeFile(path string, data []byte) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		panic(err)
	}
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		return
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		panic(err)
	}
}
