package fileops

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// The recycle bin's limits (LA7): a refusal leaves the whole request
// undone; a typed name deletes the path without a recovery point.
func TestMoveToTrashRoom(t *testing.T) {
	ctx := context.Background()
	user := hosts.User{ID: "u", Role: "admin"}
	exec := &fakeExec{reply: func(command string) hostexec.Result {
		switch {
		case strings.Contains(command, "SPSIZE"):
			return hostexec.Result{Output: "SPSIZE 10 /srv/small\nSPSIZE 5000 /srv/big\n"}
		case strings.Contains(command, "SPTRASH"):
			id := command[strings.Index(command, `t="$b/`)+6:][:16]
			return hostexec.Result{Output: "SPTRASH 1 4096 /.server-panel-trash/" + id + "\n"}
		}
		return hostexec.Result{}
	}}
	service := newTestService(t, exec, "linux")
	refused := errors.New("too large")
	service.Room = func(_ context.Context, _ hosts.User, _, _, path string, size int64) (bool, error) {
		if size > 1000 {
			return false, refused
		}
		return false, nil
	}
	if _, _, err := service.MoveToTrash(ctx, user, "admin", "h1", []string{"/srv/small", "/srv/big"}); !errors.Is(err, refused) {
		t.Fatalf("err = %v, want the refusal", err)
	}
	for _, command := range exec.commands {
		if strings.Contains(command, "SPTRASH") || strings.Contains(command, "rm -rf") {
			t.Fatalf("something moved although the request was refused: %s", command)
		}
	}
	service.Room = func(_ context.Context, _ hosts.User, _, _, path string, size int64) (bool, error) {
		return size > 1000, nil // the name was typed for the big one
	}
	moved, failed, err := service.MoveToTrash(ctx, user, "admin", "h1", []string{"/srv/small", "/srv/big"})
	if err != nil || len(failed) != 0 || len(moved) != 2 {
		t.Fatalf("moved=%+v failed=%+v err=%v", moved, failed, err)
	}
	for _, item := range moved {
		switch item.Original {
		case "/srv/small":
			if item.Unprotected || item.Size != 10 || item.UserID != "u" {
				t.Fatalf("small = %+v", item)
			}
		case "/srv/big":
			if !item.Unprotected || item.TrashPath != "" {
				t.Fatalf("big = %+v", item)
			}
		}
	}
	items, _ := service.ListTrash(ctx, user, "h1")
	if len(items) != 1 || items[0].Original != "/srv/small" {
		t.Fatalf("recycle bin holds %+v, want only the protected path", items)
	}
}
