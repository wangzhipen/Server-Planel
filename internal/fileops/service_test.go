package fileops

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

type fakeHosts struct{ os string }

func (f fakeHosts) AuthorizeLevel(_ hosts.User, hostID string, need hosts.Level) (hosts.Host, error) {
	if hostID == "denied" {
		return hosts.Host{}, hosts.ErrDenied
	}
	return hosts.Host{ID: hostID, Name: hostID, OS: f.os}, nil
}

type fakeExec struct {
	mu       sync.Mutex
	commands []string
	reply    func(command string) hostexec.Result
}

func (f *fakeExec) run(_ context.Context, _ hosts.User, _ string, command string, _ time.Duration) (hostexec.Result, error) {
	f.mu.Lock()
	f.commands = append(f.commands, command)
	f.mu.Unlock()
	return f.reply(command), nil
}

func newTestService(t *testing.T, exec *fakeExec, os string) *Service {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return &Service{Exec: exec.run, Hosts: fakeHosts{os: os}, Versions: NewVersionStore(db), Trash: NewTrashStore(db)}
}

func TestTrashRoundTrip(t *testing.T) {
	ctx := context.Background()
	user := hosts.User{ID: "u", Role: "admin"}
	exec := &fakeExec{reply: func(command string) hostexec.Result {
		if strings.Contains(command, "SPTRASH") {
			id := command[strings.Index(command, `t="$b/`)+6:]
			id = id[:16]
			return hostexec.Result{Output: "SPTRASH 0 12 /.server-panel-trash/" + id + "\n"}
		}
		return hostexec.Result{}
	}}
	service := newTestService(t, exec, "linux")
	moved, failed, err := service.MoveToTrash(ctx, user, "admin", "h1", []string{"/srv/a.txt", "/", "/etc/passwd"})
	if err != nil || len(moved) != 1 || len(failed) != 2 {
		t.Fatalf("moved=%+v failed=%+v err=%v", moved, failed, err)
	}
	items, _ := service.ListTrash(ctx, user, "h1")
	if len(items) != 1 || items[0].Original != "/srv/a.txt" || items[0].Size != 12 {
		t.Fatalf("items=%+v", items)
	}
	if _, err := service.Restore(ctx, user, "h1", items[0].ID); err != nil {
		t.Fatal(err)
	}
	if items, _ = service.ListTrash(ctx, user, "h1"); len(items) != 0 {
		t.Fatalf("restored item still listed: %+v", items)
	}

	moved, _, _ = service.MoveToTrash(ctx, user, "admin", "h1", []string{"/srv/b"})
	if n := service.PurgeExpired(ctx, user, time.Now()); n != 0 {
		t.Fatalf("purged %d fresh items", n)
	}
	if n := service.PurgeExpired(ctx, user, time.Now().Add(TrashRetention+time.Hour)); n != 1 {
		t.Fatalf("purged %d expired items", n)
	}
	last := exec.commands[len(exec.commands)-1]
	if last != "rm -rf -- '"+moved[0].TrashPath+"'" {
		t.Fatalf("purge command %q", last)
	}
	if _, _, err := service.MoveToTrash(ctx, user, "admin", "denied", []string{"/x"}); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("denied host: %v", err)
	}
}

func TestTrashNeedsLinux(t *testing.T) {
	service := newTestService(t, &fakeExec{reply: func(string) hostexec.Result { return hostexec.Result{} }}, "windows")
	if _, _, err := service.MoveToTrash(context.Background(), hosts.User{ID: "u"}, "u", "h1", []string{"/x"}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err=%v", err)
	}
}

func TestFailedCommandReportsLastLine(t *testing.T) {
	exec := &fakeExec{reply: func(string) hostexec.Result {
		return hostexec.Result{Output: "noise\nchmod: cannot access '/x': No such file\n", ExitCode: 1}
	}}
	service := newTestService(t, exec, "linux")
	err := service.Permissions(context.Background(), hosts.User{ID: "u"}, "h1", []string{"/x"}, "644", "", "", false)
	if err == nil || !strings.Contains(err.Error(), "No such file") {
		t.Fatalf("err=%v", err)
	}
}

func TestVersions(t *testing.T) {
	ctx := context.Background()
	user := hosts.User{ID: "u"}
	service := newTestService(t, &fakeExec{}, "linux")
	first, created, err := service.SaveVersion(ctx, user, "admin", "h1", "/etc/nginx/nginx.conf", "a")
	if err != nil || !created {
		t.Fatalf("%v %v", created, err)
	}
	if _, created, _ = service.SaveVersion(ctx, user, "admin", "h1", "/etc/nginx/nginx.conf", "a"); created {
		t.Fatal("identical content kept twice")
	}
	for i := 0; i < versionsPerFile+3; i++ {
		_, _, _ = service.SaveVersion(ctx, user, "admin", "h1", "/etc/nginx/nginx.conf", strings.Repeat("x", i+2))
	}
	list, _ := service.ListVersions(ctx, user, "h1", "/etc/nginx/nginx.conf")
	if len(list) != versionsPerFile || list[0].Size != versionsPerFile+4 {
		t.Fatalf("len=%d first=%+v", len(list), list[0])
	}
	if _, err = service.GetVersion(ctx, user, "h1", first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("oldest version kept: %v", err)
	}
	got, err := service.GetVersion(ctx, user, "h1", list[0].ID)
	if err != nil || got.Content != strings.Repeat("x", versionsPerFile+4) {
		t.Fatalf("%v", err)
	}
	if _, err = service.GetVersion(ctx, user, "h2", list[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("version visible on another host")
	}
	if _, _, err = service.SaveVersion(ctx, user, "admin", "h1", `C:\inetpub\web.config`, "w"); err != nil {
		t.Fatalf("windows path: %v", err)
	}
	if _, _, err = service.SaveVersion(ctx, user, "admin", "h1", "rel", "w"); !errors.Is(err, ErrInvalid) {
		t.Fatal("relative path accepted")
	}
}
