package vmlab

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDataLayoutKeepsMutableVMDataOutsideReleaseAndPrivate(t *testing.T) {
	root := t.TempDir()
	release := filepath.Join(root, "releases", "rc1")
	data := filepath.Join(root, "var", "lib", "server-panel", "vm-data")
	if err := os.MkdirAll(release, 0700); err != nil {
		t.Fatal(err)
	}
	prepareVMLabDataLayoutForTest(t, data)
	layout, err := NewDataLayout(data, release)
	if err != nil {
		t.Fatal(err)
	}
	if err := layout.Ensure(release); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"images", "downloads", "instances", "backups", "tmp"} {
		info, err := os.Stat(filepath.Join(data, name))
		if err != nil || !info.IsDir() {
			t.Fatalf("missing persistent VM area %s: %v", name, err)
		}
	}
	rootInfo, err := os.Stat(data)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && rootInfo.Mode().Perm()&0026 != 0 {
		// The libvirt QEMU account must be able to traverse the root to access
		// explicitly managed images; it must never be able to write there or
		// read/list it through world permissions.
		t.Fatalf("VM data root grants unsafe group/other permissions: mode=%o", rootInfo.Mode().Perm())
	}
}

func TestDataLayoutRejectsReleaseAndInstancePathTraversal(t *testing.T) {
	root := t.TempDir()
	release := filepath.Join(root, "releases", "rc1")
	if _, err := NewDataLayout(filepath.Join(release, "vm-data"), release); !errors.Is(err, ErrDataDirInRelease) {
		t.Fatalf("data under release error=%v", err)
	}
	layout, err := NewDataLayout(filepath.Join(root, "vm-data"), release)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := layout.InstanceDirs("../../etc"); err == nil {
		t.Fatal("unsafe instance path was accepted")
	}
	if _, _, err := layout.InstanceDirs("d7f0de5b-b9b1-41cd-b6c7-d8920a270920"); err != nil {
		t.Fatalf("valid instance id rejected: %v", err)
	}
}

func TestResolveDataRootUsesPersistentDefaultAndRequiresAbsoluteOverride(t *testing.T) {
	if root, err := ResolveDataRoot("relative/path", t.TempDir()); err == nil || root != "" {
		t.Fatal("relative VM_DATA_DIR was accepted")
	}
	root, err := ResolveDataRoot(filepath.Join(t.TempDir(), "vm-data"), t.TempDir())
	if err != nil || !filepath.IsAbs(root) {
		t.Fatalf("absolute VM_DATA_DIR result=%q err=%v", root, err)
	}
}
