package transfer

import (
	"context"
	"errors"
	"testing"
)

func TestTransferRechecksGrantBeforeStartResumeAndRetry(t *testing.T) {
	allowed := true
	denied := errors.New("permission revoked")
	s := New(AuthorizerFunc(func(context.Context, string, string, string) error {
		if !allowed {
			return denied
		}
		return nil
	}))
	task, err := s.Create(context.Background(), Task{UserID: "u", SourceHostID: "source", DestinationHostID: "target"})
	if err != nil {
		t.Fatal(err)
	}
	allowed = false
	if _, err := s.Start(task.ID); !errors.Is(err, denied) {
		t.Fatalf("start=%v", err)
	}
	allowed = true
	if _, err := s.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pause(task.ID); err != nil {
		t.Fatal(err)
	}
	allowed = false
	if _, err := s.Resume(task.ID); !errors.Is(err, denied) {
		t.Fatalf("resume=%v", err)
	}
	task.ID = ""
	if _, err := s.Create(context.Background(), task); !errors.Is(err, denied) {
		t.Fatalf("retry=%v", err)
	}
}
