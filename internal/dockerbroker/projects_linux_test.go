//go:build linux

package dockerbroker

import (
	"context"
	"errors"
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

func TestProtectedProjectDataDirectoryAllowsOnlyRootOwnedStickyData(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires isolated root-owned filesystem fixture")
	}
	root, err := os.MkdirTemp("/root", "server-panel-project-data-check-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	project := filepath.Join(root, "sp-test-project")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(project, "data")
	if err := os.Mkdir(data, 01777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(data, os.ModeSticky|0777); err != nil {
		t.Fatal(err)
	}
	if err := protectedProjectDataDirectory(data); err != nil {
		t.Fatalf("root-owned sticky project data should be readable: %v", err)
	}
	if err := os.Chmod(data, 0777); err != nil {
		t.Fatal(err)
	}
	if err := protectedProjectDataDirectory(data); err == nil {
		t.Fatal("world-writable data without the sticky bit was accepted")
	}
	if err := os.Chmod(data, 01777); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(project, "linked-data")
	if err := os.Symlink(data, link); err != nil {
		t.Fatal(err)
	}
	if err := protectedProjectDataDirectory(link); err == nil {
		t.Fatal("symlinked data directory was accepted")
	}
	unsafeParent := filepath.Join(root, "unsafe-parent")
	if err := os.Mkdir(unsafeParent, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafeParent, 0777); err != nil {
		t.Fatal(err)
	}
	unsafeData := filepath.Join(unsafeParent, "data")
	if err := os.Mkdir(unsafeData, 01777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafeData, os.ModeSticky|0777); err != nil {
		t.Fatal(err)
	}
	if err := protectedProjectDataDirectory(unsafeData); err == nil {
		t.Fatal("data beneath a writable ancestor was accepted")
	}
}

func TestDeleteManagedProjectIsScopedAndRequiresNoContainers(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires isolated root-owned filesystem fixture")
	}
	root, err := os.MkdirTemp("/root", "server-panel-project-delete-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	name, err := ProjectRuntimeName("user-1", "my-site")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, name)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "data"), 01777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project.json"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	busy := &fakeRunner{output: map[string]string{"ps -aq --filter label=com.docker.compose.project=" + name: "container-id"}}
	if err := deleteManagedProject(context.Background(), root, name, busy); err == nil {
		t.Fatal("project with containers was deleted")
	}
	if _, err := os.Stat(filepath.Join(dir, "project.json")); err != nil {
		t.Fatal("refused deletion changed project data", err)
	}

	failedProbe := &fakeRunner{err: map[string]error{"ps -aq --filter label=com.docker.compose.project=" + name: errors.New("docker unavailable")}}
	if err := deleteManagedProject(context.Background(), root, name, failedProbe); err == nil {
		t.Fatal("project deleted when container state could not be verified")
	}

	empty := &fakeRunner{output: map[string]string{"ps -aq --filter label=com.docker.compose.project=" + name: ""}}
	if err := deleteManagedProject(context.Background(), root, name, empty); err != nil {
		t.Fatalf("safe project deletion failed: %v", err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("managed project still exists after deletion: %v", err)
	}
	if err := deleteManagedProject(context.Background(), root, name, empty); err != nil {
		t.Fatalf("idempotent retry failed: %v", err)
	}
}

func TestDeleteManagedProjectRejectsSymlinkedProjectRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires isolated root-owned filesystem fixture")
	}
	root, err := os.MkdirTemp("/root", "server-panel-project-delete-link-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	name, _ := ProjectRuntimeName("user-1", "my-site")
	target := filepath.Join(root, "outside")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	if err := deleteManagedProject(context.Background(), root, name, runner); err == nil {
		t.Fatal("symlinked project directory was accepted")
	}
	if len(runner.calls) != 0 {
		t.Fatal("docker was queried before storage identity was proven")
	}
	if _, err := os.Stat(filepath.Join(target, "keep.txt")); err != nil {
		t.Fatal("symlink target was modified", err)
	}
}
