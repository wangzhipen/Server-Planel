//go:build windows

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestUninstallKeepsTheLabUnlessAsked(t *testing.T) {
	root := t.TempDir()
	install, data := filepath.Join(root, "Programs", "ServerPanel"), filepath.Join(root, "ServerPanel")
	for _, name := range []string{"vmlab", "qemu", "webview", "config.json"} {
		path := filepath.Join(data, name)
		if filepath.Ext(name) != "" {
			_ = os.MkdirAll(data, 0o755)
			_ = os.WriteFile(path, []byte("{}"), 0o600)
		} else {
			_ = os.MkdirAll(path, 0o755)
		}
	}
	moved := filepath.Join(root, "D", "Lab")
	labPaths := []string{filepath.Join(moved, "vms"), filepath.Join(moved, "images"), filepath.Join(data, "vmlab"), filepath.Join(data, "qemu")}

	if got := uninstallPaths(install, data, false, false, moved, labPaths); !slices.Equal(got, []string{install}) {
		t.Fatalf("program only: %v", got)
	}
	got := uninstallPaths(install, data, true, false, filepath.Join(data, "vmlab"), labPaths)
	if !slices.Contains(got, filepath.Join(data, "webview")) || !slices.Contains(got, filepath.Join(data, "config.json")) {
		t.Fatalf("settings not removed: %v", got)
	}
	for _, kept := range []string{data, filepath.Join(data, "vmlab"), filepath.Join(data, "qemu"), filepath.Join(moved, "vms")} {
		if slices.Contains(got, kept) {
			t.Fatalf("settings-only uninstall removes %s: %v", kept, got)
		}
	}
	got = uninstallPaths(install, data, false, true, moved, labPaths)
	if !slices.Contains(got, filepath.Join(moved, "vms")) || !slices.Contains(got, filepath.Join(data, "vmlab")) || slices.Contains(got, data) || slices.Contains(got, moved) {
		t.Fatalf("lab only: %v", got)
	}
	got = uninstallPaths(install, data, true, true, moved, labPaths)
	if !slices.Contains(got, data) || !slices.Contains(got, filepath.Join(moved, "images")) || slices.Contains(got, moved) {
		t.Fatalf("everything: %v", got)
	}
}
