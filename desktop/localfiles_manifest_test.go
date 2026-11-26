//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManifestLocalSkipsNoisyDirsAndComputesRel(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, body string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("app/index.html", "<h1>hi</h1>")
	mustWrite("app/assets/app.js", "console.log(1)")
	mustWrite("app/.git/config", "ignored")
	mustWrite("app/node_modules/pkg/index.js", "ignored")
	mustWrite("app/.DS_Store", "ignored")

	prev := listGrantedRoots()
	setGrantedRoots([]LocalRoot{{ID: "r1", Path: root}})
	defer setGrantedRoots(prev)

	entries, truncated, err := manifestLocal("r1", "app")
	if err != nil {
		t.Fatalf("manifestLocal failed: %v", err)
	}
	if truncated {
		t.Fatalf("expected truncated=false")
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].Rel != "assets/app.js" || entries[0].Path != "app/assets/app.js" {
		t.Fatalf("unexpected first entry: %+v", entries[0])
	}
	if entries[1].Rel != "index.html" || entries[1].Path != "app/index.html" {
		t.Fatalf("unexpected second entry: %+v", entries[1])
	}

	if _, _, err := manifestLocal("r1", "../outside"); err == nil {
		t.Fatalf("expected traversal path to be rejected")
	}
}
