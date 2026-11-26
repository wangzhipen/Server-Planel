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

func TestNormalizeInstallDirAppendsAppNameForNonEmptyFolder(t *testing.T) {
	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "existing.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := normalizeInstallDir(nonEmpty); got != filepath.Join(nonEmpty, "ServerPanel") {
		t.Fatalf("non-empty dir = %q, want %q", got, filepath.Join(nonEmpty, "ServerPanel"))
	}
	named := filepath.Join(nonEmpty, "ServerPanel")
	if got := normalizeInstallDir(named); got != named {
		t.Fatalf("already named dir = %q, want %q", got, named)
	}
	empty := t.TempDir()
	if got := normalizeInstallDir(empty); got != empty {
		t.Fatalf("empty dir = %q, want %q", got, empty)
	}
}

func TestFindBundledWebView2Installer(t *testing.T) {
	dir := t.TempDir()
	if got := findBundledWebView2Installer(dir); got != "" {
		t.Fatalf("empty dir = %q, want empty", got)
	}
	installer := filepath.Join(dir, "MicrosoftEdgeWebView2RuntimeInstallerX64.exe")
	if err := os.WriteFile(installer, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findBundledWebView2Installer(dir); got != installer {
		t.Fatalf("got = %q, want %q", got, installer)
	}
}
