//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileRootMigrationPinsOwnedInodesAndRejectsSymlinks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "data"), []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	dir, err := openRootWithoutSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	files := []*os.File{dir}
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	if err := collectOwnedRootFiles(dir, uint32(os.Getuid()), &files); err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatal("owned data inode was not pinned")
	}
	link := filepath.Join(t.TempDir(), "root-link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if f, err := openRootWithoutSymlinks(link); err == nil {
		f.Close()
		t.Fatal("symlink root was followed")
	}
}

func TestFileRootMigrationRejectsOtherOwnersAndSpecialEntries(t *testing.T) {
	root := t.TempDir()
	dir, err := openRootWithoutSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	files := []*os.File{dir}
	if err := collectOwnedRootFiles(dir, uint32(os.Getuid())+1, &files); err == nil {
		t.Fatal("foreign-owned root accepted")
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	dir.Close()
	dir, err = openRootWithoutSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	files = []*os.File{dir}
	if err := collectOwnedRootFiles(dir, uint32(os.Getuid()), &files); err == nil {
		t.Fatal("symlink entry was accepted")
	}
}
