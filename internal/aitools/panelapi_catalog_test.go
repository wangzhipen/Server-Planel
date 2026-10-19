package aitools

import (
	"context"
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
