package transfer

import (
	"context"
	"errors"
	"testing"
)

type testAuth struct{ err error }

func (a testAuth) AuthorizeTransfer(context.Context, string, string, string) error { return a.err }
func TestServiceAuthorizesBothHostsAndProtectsTerminalState(t *testing.T) {
	s := New(testAuth{})
	task, err := s.Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b", SourcePath: "/a", DestinationPath: "/b"})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != Queued || task.ID == "" {
		t.Fatalf("task=%#v", task)
	}
	updated, err := s.Update(task.ID, Success, 10, "sum")
	if err != nil || updated.Status != Success {
		t.Fatalf("updated=%#v err=%v", updated, err)
	}
	unchanged, err := s.Update(task.ID, Running, 0, "")
	if err != nil || unchanged.Status != Success {
		t.Fatalf("terminal changed: %#v", unchanged)
	}
	if _, err := New(testAuth{err: errors.New("denied")}).Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b"}); err == nil {
		t.Fatal("unauthorized transfer accepted")
	}
}
