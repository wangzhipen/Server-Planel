//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAcceptToFilter(t *testing.T) {
	if got := acceptToFilter(".png,.jpg,image/*"); !strings.Contains(got, "*.png") || !strings.Contains(got, "*.webp") {
		t.Fatalf("unexpected image filter: %q", got)
	}
	if got := acceptToFilter(".json,application/json,.yaml"); got != "*.json;*.yaml" {
		t.Fatalf("unexpected json/yaml filter: %q", got)
	}
	if got := acceptToFilter(""); got != "" {
		t.Fatalf("expected empty filter, got %q", got)
	}
}

func TestPickedFileStoreIsolationAndOneTime(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "sample.png")
	if err := os.WriteFile(tmp, []byte("pngdata"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &pickedFileStore{items: map[string]pickedFileEntry{}}
	tok, meta, ok := store.register("panel-a", tmp)
	if !ok || tok == "" || meta["name"] != "sample.png" {
		t.Fatalf("register failed: ok=%v tok=%q meta=%+v", ok, tok, meta)
	}
	// Wrong panel must be refused without consuming the token.
	if _, ok := store.take("panel-b", tok); ok {
		t.Fatal("other panel must not read picked file")
	}
	// Correct panel succeeds once.
	entry, ok := store.take("panel-a", tok)
	if !ok || entry.path != tmp {
		t.Fatalf("take failed: ok=%v entry=%+v", ok, entry)
	}
	// Second read must fail (one-time token).
	if _, ok := store.take("panel-a", tok); ok {
		t.Fatal("token must be one-time use")
	}
	// Expired token must be refused.
	tok2, _, _ := store.register("panel-a", tmp)
	store.mu.Lock()
	e := store.items[tok2]
	e.expires = time.Now().Add(-time.Second)
	store.items[tok2] = e
	store.mu.Unlock()
	if _, ok := store.take("panel-a", tok2); ok {
		t.Fatal("expired token must be refused")
	}
}
