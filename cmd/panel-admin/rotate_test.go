package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStageEnvFileReplacesOnlyTheKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server-panel.env")
	original := "PANEL_DATABASE_URL=postgres://x\nPANEL_CREDENTIAL_ENCRYPTION_KEY=old\nPANEL_V4_BIND=127.0.0.1:3000\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	staged, kept, err := stageEnvFile(path, "new")
	if err != nil {
		t.Fatal(err)
	}
	next, _ := os.ReadFile(staged)
	if string(next) != strings.Replace(original, "=old", "=new", 1) {
		t.Fatalf("staged %q", next)
	}
	previous, _ := os.ReadFile(kept)
	if string(previous) != original {
		t.Fatal("the previous file must be kept as it was")
	}
	current, _ := os.ReadFile(path)
	if string(current) != original {
		t.Fatal("the live file changes only after the database commits")
	}
	if _, _, err := stageEnvFile(filepath.Join(dir, "missing.env"), "new"); err == nil {
		t.Fatal("a missing file must fail")
	}
	empty := filepath.Join(dir, "nokey.env")
	_ = os.WriteFile(empty, []byte("A=1\n"), 0o600)
	if _, _, err := stageEnvFile(empty, "new"); err == nil {
		t.Fatal("a file without the key line must fail")
	}
}

func TestRotateKeyArguments(t *testing.T) {
	if err := rotateKey([]string{"--force"}); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("unknown flag: %v", err)
	}
	t.Setenv("PANEL_DATABASE_URL", "")
	t.Setenv("PANEL_CREDENTIAL_ENCRYPTION_KEY", "")
	if err := rotateKey(nil); err == nil || !strings.Contains(err.Error(), "needed") {
		t.Fatalf("missing settings: %v", err)
	}
}
