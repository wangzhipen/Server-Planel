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

func TestServicePersistsAcknowledgedProgressBeforeFinalize(t *testing.T) {
	s := New(testAuth{})
	task, err := s.Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b", SourcePath: "/a", DestinationPath: "/b", Size: 6})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Finalize(task.ID, "sum"); err == nil {
		t.Fatal("incomplete transfer finalized")
	}
	if _, err = s.Progress(task.ID, 3); err != nil {
		t.Fatal(err)
	}
	progress, err := s.Get(context.Background(), task.ID)
	if err != nil || progress.Transferred != 3 || progress.Status != Running {
		t.Fatalf("progress=%#v err=%v", progress, err)
	}
	if _, err = s.Progress(task.ID, 6); err != nil {
		t.Fatal(err)
	}
	completed, err := s.Finalize(task.ID, "sum")
	if err != nil || completed.Status != Success || completed.Transferred != 6 {
		t.Fatalf("completed=%#v err=%v", completed, err)
	}
}

func TestServiceRecoversRunningTasksAsInterrupted(t *testing.T) {
	s := New(testAuth{})
	task, err := s.Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.RecoverInterrupted(context.Background()); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.Get(context.Background(), task.ID)
	if err != nil || recovered.Status != Interrupted {
		t.Fatalf("recovered=%#v err=%v", recovered, err)
	}
}
