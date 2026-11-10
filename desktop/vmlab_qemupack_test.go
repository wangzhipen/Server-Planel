//go:build windows

package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func writeTestZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(out)
	for name, body := range files {
		writer, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = writer.Write([]byte(body))
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	out.Close()
}

func TestUnpackQEMU(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "qemu")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(target, "stale.dll"), []byte("old"), 0o644)
	pack := filepath.Join(dir, "pack.zip")
	writeTestZip(t, pack, map[string]string{"qemu-system-x86_64.exe": "x", "qemu-img.exe": "i", "share/bios-256k.bin": "b"})
	if err := unpackQEMU(pack, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "share", "bios-256k.bin")); err != nil {
		t.Fatal("firmware missing")
	}
	if _, err := os.Stat(filepath.Join(target, "stale.dll")); err == nil {
		t.Fatal("the old folder should be replaced")
	}
	for _, leftover := range []string{target + ".new", target + ".old"} {
		if _, err := os.Stat(leftover); err == nil {
			t.Fatalf("%s left behind", leftover)
		}
	}

	evil := filepath.Join(dir, "evil.zip")
	writeTestZip(t, evil, map[string]string{"qemu-system-x86_64.exe": "x", "../escape.txt": "no"})
	if err := unpackQEMU(evil, target); err == nil {
		t.Fatal("a path outside the folder must be refused")
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.txt")); err == nil {
		t.Fatal("wrote outside the folder")
	}
	if _, err := os.Stat(filepath.Join(target, "qemu-img.exe")); err != nil {
		t.Fatal("a refused pack must leave the installed QEMU alone")
	}

	empty := filepath.Join(dir, "empty.zip")
	writeTestZip(t, empty, map[string]string{"readme.txt": "?"})
	if err := unpackQEMU(empty, target); err == nil {
		t.Fatal("a pack without QEMU must be refused")
	}
}
