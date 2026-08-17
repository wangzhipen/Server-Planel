package transfer

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type failingSessionOpener struct{}

func (failingSessionOpener) Open(context.Context, hosts.User, string, agentsession.Purpose) (agentsession.Session, error) {
	return agentsession.Session{}, errors.New("agent session unavailable")
}

func (failingSessionOpener) Close(string) {}

func TestCoordinatorReportsPersistedInterruptedOutcome(t *testing.T) {
	service := New(nil)
	task, err := service.Create(context.Background(), Task{UserID: "operator", SourceHostID: "source", DestinationHostID: "destination"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	var reported Task
	coordinator := NewCoordinator(service, failingSessionOpener{}, nil)
	coordinator.OnComplete = func(_ context.Context, user hosts.User, completed Task) {
		if user.ID != "operator" {
			t.Fatalf("completion user = %q", user.ID)
		}
		reported = completed
	}
	if err = coordinator.Run(context.Background(), hosts.User{ID: "operator", Role: "member"}, task.ID); err == nil {
		t.Fatal("expected relay startup failure")
	}
	if reported.Status != Interrupted || reported.ID != task.ID {
		t.Fatalf("completion=%#v", reported)
	}
	persisted, err := service.Get(context.Background(), task.ID)
	if err != nil || persisted.Status != Interrupted {
		t.Fatalf("persisted=%#v err=%v", persisted, err)
	}
}
