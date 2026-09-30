package vmlab

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDeleteShutdownObservesLateStopWithoutRepeatingMutation(t *testing.T) {
	calls := 0
	s := &Service{Executor: deleteReconcileExecutor(func(ctx context.Context, request ExecutorRequest) (ExecutorResponse, error) {
		if request.Operation != ExecutorInspect || request.InstanceID != "vm-id" {
			t.Fatalf("unexpected mutation or target: %+v", request)
		}
		calls++
		if calls == 1 {
			return ExecutorResponse{}, ErrExecutorUnavailable
		}
		if calls == 2 {
			return ExecutorResponse{Success: true, State: "in shutdown"}, nil
		}
		return ExecutorResponse{Success: true, State: "shut off"}, nil
	})}
	result, err := s.waitForDeleteShutdown(context.Background(), "vm-id", time.Second, time.Millisecond)
	if err != nil || result.State != "stopped" || calls != 3 {
		t.Fatalf("result=%+v calls=%d err=%v", result, calls, err)
	}
}

func TestDeleteShutdownBoundedAndCancelled(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		if cancelled {
			cancel()
		}
		s := &Service{Executor: deleteReconcileExecutor(func(ctx context.Context, request ExecutorRequest) (ExecutorResponse, error) {
			if request.Operation != ExecutorInspect {
				t.Fatal("must never force shutdown")
			}
			return ExecutorResponse{Success: true, State: "running"}, nil
		})}
		_, err := s.waitForDeleteShutdown(ctx, "vm-id", 5*time.Millisecond, time.Millisecond)
		cancel()
		want := context.DeadlineExceeded
		if cancelled {
			want = context.Canceled
		}
		if !errors.Is(err, want) {
			t.Fatalf("cancelled=%v error=%v", cancelled, err)
		}
	}
}

func TestDeleteShutdownRejectsUnknownState(t *testing.T) {
	s := &Service{Executor: deleteReconcileExecutor(func(context.Context, ExecutorRequest) (ExecutorResponse, error) {
		return ExecutorResponse{Success: true, State: "paused"}, nil
	})}
	if _, err := s.waitForDeleteShutdown(context.Background(), "vm-id", time.Second, time.Millisecond); !errors.Is(err, ErrConflict) {
		t.Fatalf("unknown state should protect resources: %v", err)
	}
}
