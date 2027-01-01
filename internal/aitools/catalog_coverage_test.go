package aitools

import (
	"sort"
	"strings"
	"testing"
)

// Every object reached from the API catalog must have a description.
// Catch drift in both directions, including stale projections of map fields.
func TestCatalogDescribesRequestObjects(t *testing.T) {
	var missing, stale []string
	used := map[string]bool{}
	for _, op := range panelCatalog().operations {
		if op.Request != "" && op.Fields == nil {
			missing = append(missing, op.Name+": request "+op.Request+" has no schema in the contract")
		}
		view, _ := catalogEntry(op)["bodyObjects"].(map[string]any)
		for field, typ := range op.Fields {
			base := strings.TrimSuffix(strings.TrimSuffix(typ, "?"), "[]")
			switch base {
			case "string", "integer", "boolean", "number":
				continue
			}
			key := op.Request + "." + field
			used[key] = true
			if view[field] == nil {
				missing = append(missing, op.Name+": "+key+" is an untyped object")
			}
		}
	}
	for request, fields := range panelObjectFields {
		for field := range fields {
			key := request + "." + field
			if !used[key] || nestedRequestTypes[request][field] != nil {
				stale = append(stale, key)
			}
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	if len(missing) > 0 {
		t.Errorf("the AI assistant cannot fill these request fields; add the Go type to nestedRequestTypes (catalog_nested.go) or give the contract a schema:\n  %s", strings.Join(missing, "\n  "))
	}
	if len(stale) > 0 {
		t.Errorf("unknown or duplicate map field:\n  %s", strings.Join(stale, "\n  "))
	}
}
