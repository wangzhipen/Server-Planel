package recovery

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestGuardSnapshotMeta(t *testing.T) {
	good := Point{Meta: map[string]string{"dir": "/srv/site", "store": GuardStoreRoot + "abc", "stamp": "20261119T1200Z"}}
	if _, snapshot, err := guardSnapshot(good); err != nil || snapshot != GuardStoreRoot+"abc/20261119T1200Z" {
		t.Fatalf("good meta: %s %v", snapshot, err)
	}
	for _, meta := range []map[string]string{
		{"dir": "/srv/site", "store": "/tmp/abc", "stamp": "20261119T1200Z"},
		{"dir": "/srv/site", "store": GuardStoreRoot + "../x", "stamp": "20261119T1200Z"},
		{"dir": "/srv/site", "store": GuardStoreRoot + "abc", "stamp": "x;rm"},
		{"dir": "", "store": GuardStoreRoot + "abc", "stamp": "20261119T1200Z"},
	} {
		if _, _, err := guardSnapshot(Point{Meta: meta}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("meta %v accepted", meta)
		}
	}
}

// TestGuardRestoreOnShell restores a snapshot in each mode and reverts it,
// with a POSIX shell (GUARD_SHELL_TEST=1).
func TestGuardRestoreOnShell(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil || os.Getenv("GUARD_SHELL_TEST") == "" {
		t.Skip("set GUARD_SHELL_TEST=1 with a POSIX shell to run")
	}
	root := filepath.ToSlash(t.TempDir())
	write := func(name, text string) {
		if err := os.MkdirAll(filepath.Dir(root+"/"+name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+"/"+name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("lib/guard/abc/20261119T1200Z/a.txt", "a")
	write("lib/guard/abc/20261119T1200Z/sub/b.txt", "b")
	write("site/sub/b.txt", "changed")
	service := &Service{Now: func() time.Time { return time.Date(2026, 11, 19, 13, 0, 0, 0, time.UTC) }}
	service.Exec = func(_ context.Context, _ hosts.User, _ string, command string, _ time.Duration) (hostexec.Result, error) {
		command = strings.ReplaceAll(command, "/var/lib/server-panel", root+"/lib")
		command = strings.ReplaceAll(command, "'/srv/site", "'"+root+"/site")
		out, err := exec.Command(shell, "-c", command).CombinedOutput()
		code := 0
		if err != nil {
			code = 1
		}
		return hostexec.Result{Output: string(out), ExitCode: code}, nil
	}
	point := &Point{HostID: "h1", Kind: KindGuard, Meta: map[string]string{"dir": "/srv/site", "store": GuardStoreRoot + "abc", "stamp": "20261119T1200Z"}, Manifest: Manifest{Files: 2, Bytes: 2}}
	handler := GuardHandler{Service: service}
	preview, err := handler.Preview(context.Background(), hosts.User{}, *point, nil)
	if err != nil || preview.DefaultMode != ModeSide || len(preview.Items) != 2 || !strings.HasSuffix(preview.Items[1].Name, "/a.txt") {
		t.Fatalf("preview %+v %v", preview, err)
	}
	restored, err := handler.Restore(context.Background(), hosts.User{}, point, nil, Options{Mode: ModeMissing})
	if err != nil || !strings.HasPrefix(restored.Detail, "1 ") {
		t.Fatalf("missing restore %+v %v", restored, err)
	}
	if data, _ := os.ReadFile(root + "/site/sub/b.txt"); string(data) != "changed" {
		t.Fatal("missing mode overwrote a file")
	}
	if _, err := os.Stat(root + "/site/a.txt"); err != nil {
		t.Fatal("missing file not put back")
	}
	if err := handler.Revert(context.Background(), hosts.User{}, point, restored); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root + "/site/a.txt"); !os.IsNotExist(err) {
		t.Fatal("revert left the put-back file")
	}
	side, err := handler.Restore(context.Background(), hosts.User{}, point, nil, Options{Mode: ModeSide})
	if err != nil || !strings.Contains(side.Target, ".restored-") || !side.Verified {
		t.Fatalf("side restore %+v %v", side, err)
	}
}
