package contract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegistryHasUniqueNamesAndPaths(t *testing.T) {
	seen := map[string]bool{}
	for _, route := range Routes() {
		if route.Name == "" || route.Path == "" || route.Method == "" {
			t.Fatalf("incomplete route: %#v", route)
		}
		key := route.Method + " " + route.Path
		if seen[key] {
			t.Fatalf("duplicate route %s", key)
		}
		seen[key] = true
	}
	if len(seen) < 15 || len(Hash()) != 64 {
		t.Fatalf("registry/hash too small: routes=%d hash=%q", len(seen), Hash())
	}
}

func TestGeneratedFrontendContractMatchesGoRegistry(t *testing.T) {
	path := filepath.Join("..", "..", "web", "static", "generated", "api-contract.js")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := JavaScript()
	if string(raw) != want {
		t.Fatalf("generated contract is stale; run go run ./cmd/contractgen (want hash %s)", Hash())
	}
	if !strings.Contains(string(raw), Hash()) || !strings.Contains(string(raw), "globalThis.API") || !strings.Contains(string(raw), "hosts") {
		t.Fatalf("generated contract does not contain registry hash")
	}
}
