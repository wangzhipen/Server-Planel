package aitools

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// The searches models actually made, which used to fail with "no match".
func TestCatalogSearchIsForgiving(t *testing.T) {
	deps := &Deps{}
	for _, args := range []map[string]any{
		{"module": "database"},
		{"query": "database user"},
		{"query": "数据库 备份"},
		{"module": "host"},
		{"module": "dockers", "query": "container restart"},
	} {
		result, err := deps.apiCatalog(context.Background(), ai.LocalCall{Arguments: args})
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		operations, _ := result.(map[string]any)["operations"].([]map[string]any)
		if len(operations) == 0 {
			t.Fatalf("%v: no operations in %v", args, result)
		}
	}
	result, err := deps.apiCatalog(context.Background(), ai.LocalCall{Arguments: map[string]any{"query": "zzzz-nothing"}})
	if err != nil || len(result.(map[string]any)["modules"].([]string)) == 0 {
		t.Fatalf("a miss should list the modules: %v %v", result, err)
	}
}

// Audit 2026-12-05: "terminal.snippets" returned the whole hosts module (cut
// at 50) because "terminal" is an alias of hosts.
func TestCatalogSearchStaysScoped(t *testing.T) {
	deps := &Deps{}
	names := func(args map[string]any) []string {
		result, err := deps.apiCatalog(context.Background(), ai.LocalCall{Arguments: args})
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		out := []string{}
		operations, _ := result.(map[string]any)["operations"].([]map[string]any)
		for _, operation := range operations {
			out = append(out, operation["operation"].(string))
		}
		return out
	}
	for _, args := range []map[string]any{
		{"query": "terminal.snippets"},
		{"query": "terminal snippets"},
		{"module": "terminal", "query": "snippet"},
		{"module": "hosts", "query": "terminal.snippets"},
	} {
		got := names(args)
		if len(got) == 0 || len(got) > 6 {
			t.Fatalf("%v: want only snippet operations, got %d: %v", args, len(got), got)
		}
		for _, name := range got {
			if !strings.Contains(name, "snippet") {
				t.Fatalf("%v: %s is not a snippet operation (%v)", args, name, got)
			}
		}
	}
	if got := names(map[string]any{"query": "terminal.snippets.list"}); len(got) != 1 || got[0] != "terminal.snippets.list" {
		t.Fatalf("exact name: %v", got)
	}
}

func TestCatalogPagesWholeModule(t *testing.T) {
	deps := &Deps{}
	seen := map[string]bool{}
	total := 0
	for page := 1; page < 30; page++ {
		result, err := deps.apiCatalog(context.Background(), ai.LocalCall{Arguments: map[string]any{"module": "hosts", "page": fmt.Sprint(page)}})
		if err != nil {
			t.Fatal(err)
		}
		out := result.(map[string]any)
		total = out["total"].(int)
		for _, operation := range out["operations"].([]map[string]any) {
			name := operation["operation"].(string)
			if seen[name] {
				t.Fatalf("page %d repeats %s", page, name)
			}
			seen[name] = true
		}
		if out["hasMore"] != true {
			break
		}
	}
	if len(seen) != total || total < 50 {
		t.Fatalf("paged %d of %d operations", len(seen), total)
	}
}

func TestCatalogDescribesProbeSpec(t *testing.T) {
	result, err := (&Deps{}).apiCatalog(context.Background(), ai.LocalCall{Arguments: map[string]any{"query": "probe.checkCreate"}})
	if err != nil {
		t.Fatal(err)
	}
	operations := result.(map[string]any)["operations"].([]map[string]any)
	if len(operations) != 1 {
		t.Fatalf("%v", operations)
	}
	objects, _ := operations[0]["bodyObjects"].(map[string]any)
	spec, _ := objects["spec"].(map[string]any)
	kind, _ := spec["kind"].(string)
	if !strings.Contains(kind, "http") || !strings.Contains(kind, "必填") || spec["target"] == nil {
		t.Fatalf("spec not described: %v", objects)
	}
	if rules, _ := objects["rules"].(map[string]any); !strings.Contains(rules["quorum"].(string), "majority") {
		t.Fatalf("rules: %v", rules)
	}
}
