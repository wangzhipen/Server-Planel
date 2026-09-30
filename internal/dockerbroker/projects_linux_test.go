//go:build linux

package dockerbroker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectProtectedFilesAndAtomicPromotion(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires isolated root filesystem fixture")
	}
	dir, err := os.MkdirTemp("/root", "server-panel-project-storage-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	old := []byte(`{"source":"old","canonical":"old"}`)
	if err = writeProjectFile(filepath.Join(dir, "project.json"), old); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(dir, "files-new")
	if err = os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if err = writeProjectFile(filepath.Join(stage, "index.html"), []byte("new")); err != nil {
		t.Fatal(err)
	}
	before, err := readProjectFile(filepath.Join(dir, "project.json"))
	if err != nil || string(before) != string(old) {
		t.Fatal("staging changed existing manifest")
	}
	target := filepath.Join(dir, "target")
	if err = os.WriteFile(target, []byte("protected"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(target, filepath.Join(stage, "linked")); err != nil {
		t.Fatal(err)
	}
	if err = writeProjectFile(filepath.Join(stage, "linked"), []byte("override")); err == nil {
		t.Fatal("symlink write accepted")
	}
	if _, err = readProjectFile(filepath.Join(stage, "linked")); err == nil {
		t.Fatal("symlink read accepted")
	}
	out, _ := os.ReadFile(target)
	if string(out) != "protected" {
		t.Fatal("symlink target changed")
	}
	if err = writeProjectFile(filepath.Join(dir, "project.json"), []byte(strings.Repeat("x", 90000))); err != nil {
		t.Fatal(err)
	}
	actual, err := readProjectFile(filepath.Join(dir, "project.json"))
	if err != nil || len(actual) != 90000 {
		t.Fatal("bounded large manifest cannot be read")
	}
}

func TestProjectRuntimePermissionsDoNotExposeMetadata(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires isolated root filesystem fixture")
	}
	dir, err := os.MkdirTemp("/root", "server-panel-project-permission-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	files := filepath.Join(dir, "files")
	if err := os.Mkdir(files, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(files, "index.html")
	if err := writeProjectFileMode(file, []byte("uploaded"), 0644); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(file)
	if info.Mode().Perm() != 0644 {
		t.Fatal("non-root runtime cannot read immutable content")
	}
	data := filepath.Join(dir, "data")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := prepareProjectData(data); err != nil {
		t.Fatal(err)
	}
	info, _ = os.Stat(data)
	if info.Mode().Perm() != 0777 || info.Mode()&os.ModeSticky == 0 {
		t.Fatal("non-root data writes are unavailable or not sticky")
	}
	info, _ = os.Stat(dir)
	if info.Mode().Perm() != 0700 {
		t.Fatal("project ancestor exposes other owners data")
	}
	link := filepath.Join(dir, "linked-data")
	if err := os.Symlink(data, link); err != nil {
		t.Fatal(err)
	}
	if err := prepareProjectData(link); err == nil {
		t.Fatal("symlink data accepted")
	}
}
