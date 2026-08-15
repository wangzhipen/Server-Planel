package fileaccess

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPolicySeparatesHostRootsAndRejectsTraversal(t *testing.T) {
	windows := Policy{AllowedRoots: []string{`C:\ServerPanel-V4-Test`}}
	linux := Policy{AllowedRoots: []string{`/srv/panel`}}
	if _, err := windows.Resolve(`D:\data\x`); err == nil {
		t.Fatal("Windows policy accepted another volume")
	}
	if _, err := windows.Resolve(`..\Windows\win.ini`); err == nil {
		t.Fatal("Windows policy accepted traversal")
	}
	if _, err := linux.Resolve(`/etc/passwd`); err == nil {
		t.Fatal("Linux policy accepted another root")
	}
}

func TestPolicyRejectsSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink privileges vary on Windows")
	}
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	if _, err := (Policy{AllowedRoots: []string{root}}).Resolve(filepath.Join(root, "link", "secret.txt")); err == nil {
		t.Fatal("symlink escape accepted")
	}
}
