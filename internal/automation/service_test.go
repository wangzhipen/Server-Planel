package automation

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAutomationWorkflowRunsTypedActions(t *testing.T) {
	service := NewService(NewMemoryStore())
	workflow, err := service.Create(context.Background(), Workflow{Name: "nightly health", Trigger: "manual", Enabled: true, Actions: []Action{{Type: "health_check", HostID: "host-1"}, {Type: "backup", Target: "database"}}})
	if err != nil {
		t.Fatal(err)
	}
	seen := []string{}
	run, err := service.Start(context.Background(), "admin", workflow.ID, func(_ context.Context, action Action) error {
		seen = append(seen, action.Type)
		return nil
	})
	if err != nil || run.Status != Success || len(seen) != 2 {
		t.Fatalf("run=%#v seen=%#v err=%v", run, seen, err)
	}
}

func TestAutomationRunDueIsIdempotentForTheSameDay(t *testing.T) {
	service := NewService(NewMemoryStore())
	_, err := service.Create(context.Background(), Workflow{Name: "daily", Trigger: "schedule", Schedule: "daily", Enabled: true, Actions: []Action{{Type: "health_check", HostID: "host-1"}}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 24, 0, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	called := 0
	if runs, runErr := service.RunDue(context.Background(), "scheduler", now, func(context.Context, Action) error { called++; return nil }); runErr != nil || len(runs) != 1 {
		t.Fatalf("first due run=%#v err=%v", runs, runErr)
	}
	if runs, runErr := service.RunDue(context.Background(), "scheduler", now.Add(time.Minute), func(context.Context, Action) error { called++; return nil }); runErr != nil || len(runs) != 0 {
		t.Fatalf("duplicate due run=%#v err=%v", runs, runErr)
	}
	if called != 1 {
		t.Fatalf("expected one action, got %d", called)
	}
}

func TestAutomationRejectsShellLikeSchedulesAndActions(t *testing.T) {
	service := NewService(NewMemoryStore())
	if _, err := service.Create(context.Background(), Workflow{Name: "unsafe", Trigger: "schedule", Schedule: "* * * * *; rm -rf /", Enabled: true, Actions: []Action{{Type: "health_check", HostID: "host-1"}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unsafe schedule=%v", err)
	}
	if _, err := service.Create(context.Background(), Workflow{Name: "unsafe", Trigger: "manual", Enabled: true, Actions: []Action{{Type: "shell", HostID: "host-1"}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unsafe action=%v", err)
	}
}

func TestAutomationFailedActionPersistsFailure(t *testing.T) {
	service := NewService(NewMemoryStore())
	workflow, err := service.Create(context.Background(), Workflow{Name: "fail", Trigger: "manual", Enabled: true, Actions: []Action{{Type: "health_check", HostID: "host-1"}}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := service.Start(context.Background(), "admin", workflow.ID, func(context.Context, Action) error { return errors.New("check failed") })
	if err == nil || run.Status != Failed || run.Message != "check failed" {
		t.Fatalf("run=%#v err=%v", run, err)
	}
}
