package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type fakeRun struct {
	failAt     int
	ran        []int
	rolledBack bool
}

var (
	lastFake   *fakeRun
	fakeFailed = map[int]bool{}
)

func (f *fakeRun) steps() []string     { return []string{"a", "b", "c", "d"} }
func (f *fakeRun) pointOfNoReturn() int { return 2 }
func (f *fakeRun) run(_ context.Context, _ *taskContext, step int) error {
	f.ran = append(f.ran, step)
	if step == f.failAt && !fakeFailed[step] {
		fakeFailed[step] = true
		return errors.New("boom")
	}
	return nil
}
func (f *fakeRun) rollback(context.Context, *taskContext) error { f.rolledBack = true; return nil }

func waitState(t *testing.T, service *Service, id string, states ...string) Task {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task, _ := service.Store.task(context.Background(), id)
		for _, state := range states {
			if task.State == state {
				if _, running := runningTasks.Load(id); !running {
					return task
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	task, _ := service.Store.task(context.Background(), id)
	t.Fatalf("task state %q, want %v", task.State, states)
	return task
}

func TestTaskRollbackAndResume(t *testing.T) {
	service, _, cluster := newTestService(t)
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	runners["fake"] = func(raw json.RawMessage) (taskRunner, error) {
		var failAt int
		_ = json.Unmarshal(raw, &failAt)
		previous := lastFake
		lastFake = &fakeRun{failAt: failAt}
		if previous != nil && previous.failAt == failAt {
			lastFake.rolledBack = previous.rolledBack && failAt == 1
		}
		return lastFake, nil
	}
	ctx := context.Background()
	early, err := service.startTask(ctx, admin, cluster, "fake", "early", 1)
	if err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, early.ID, "rolledBack")
	if !lastFake.rolledBack || done.Error != "boom" {
		t.Fatalf("a failure before the point of no return rolls back: %+v", done)
	}
	late, _ := service.startTask(ctx, admin, cluster, "fake", "late", 3)
	failed := waitState(t, service, late.ID, "failed")
	if failed.Step != 3 {
		t.Fatalf("stopped at step %d", failed.Step)
	}
	if _, err := service.TaskAction(ctx, admin, cluster.ID, late.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	finished := waitState(t, service, late.ID, "succeeded")
	if finished.Step != 4 || lastFake.rolledBack {
		t.Fatalf("resume continues from the failed step: %+v ran=%v", finished, lastFake.ran)
	}
}
