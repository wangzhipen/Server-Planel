package fileaccess

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestProtected(t *testing.T) {
	for _, path := range []string{"/", "/etc", "/etc/", "/usr/bin", "/proc/1", "/boot/vmlinuz", "/opt/server-panel", "/usr/local/libexec/server-panel-v8/server-panel-agent", "/etc/systemd/system/server-panel-agent.service", `C:\`, `C:\Windows\System32`, `c:\Program Files`} {
		if !Protected(path) {
			t.Errorf("%s must be protected", path)
		}
	}
	for _, path := range []string{"/etc/nginx", "/var/www/site", "/opt/server-panel/apps/demo", "/root/data", "/tmp/x", `D:\data`, `C:\Users\me\file.txt`} {
		if Protected(path) {
			t.Errorf("%s must not be protected", path)
		}
	}
}

func TestResolveEntryDoesNotFollowTheLastLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	policy := Policy{AllowedRoots: []string{root}}
	if got, err := policy.ResolveEntry(link); err != nil || got != link {
		t.Fatalf("got %q err=%v, want the link itself", got, err)
	}
	if got, err := policy.Resolve(link); err != nil || got != target {
		t.Fatalf("Resolve got %q err=%v", got, err)
	}
	// A link in the parent is still followed and checked.
	if got, err := policy.ResolveEntry(filepath.Join(link, "new")); err != nil || got != filepath.Join(target, "new") {
		t.Fatalf("got %q err=%v", got, err)
	}
	outside := t.TempDir()
	escape := filepath.Join(root, "escape")
	if err := os.Symlink(outside, escape); err != nil {
		t.Fatal(err)
	}
	if _, err := policy.ResolveEntry(filepath.Join(escape, "x")); err == nil {
		t.Fatal("a parent link leaving the root must be denied")
	}
}

func TestResolveEntryRefusesParentEscape(t *testing.T) {
	policy := Policy{AllowedRoots: []string{t.TempDir()}}
	if _, err := policy.ResolveEntry(".."); err == nil {
		t.Fatal("expected denial")
	}
}
