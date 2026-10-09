//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManagedExecutableRejectsWritableOrLinkedPaths(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "compose")
	if err := os.WriteFile(file, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	// Even a protected file must not be executed from a writable ancestor.
	if _, err := validateManagedExecutable(file); err == nil {
		t.Fatal("writable temporary ancestor accepted")
	}
	if err := os.Chmod(file, 0777); err != nil {
		t.Fatal(err)
	}
	if _, err := validateManagedExecutable(file); err == nil {
		t.Fatal("writable executable accepted")
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, err := validateManagedExecutable(link); err == nil {
		t.Fatal("linked executable accepted")
	}
}
