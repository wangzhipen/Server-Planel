package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/relay"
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

func (f *fakeRun) steps() []string      { return []string{"a", "b", "c", "d"} }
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
	deadline := time.Now().Add(30 * time.Second)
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
	early, err := service.startTask(ctx, admin, cluster, "fake", "early", 1, false)
	if err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, early.ID, "rolledBack")
	if !lastFake.rolledBack || done.Error != "boom" {
		t.Fatalf("a failure before the point of no return rolls back: %+v", done)
	}
	late, _ := service.startTask(ctx, admin, cluster, "fake", "late", 3, false)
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

// blockingRun waits in its second step until its context ends, logging on
// the way (the runner saves the task while the cancel arrives).
type blockingRun struct {
	started    chan struct{}
	rolledBack bool
}

func (b *blockingRun) steps() []string      { return []string{"a", "copy", "c"} }
func (b *blockingRun) pointOfNoReturn() int { return 2 }
func (b *blockingRun) run(ctx context.Context, t *taskContext, step int) error {
	if step != 1 {
		return nil
	}
	close(b.started)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
			t.logf("copying")
		}
	}
}
func (b *blockingRun) rollback(context.Context, *taskContext) error { b.rolledBack = true; return nil }

func TestTaskCancelInterruptsAStep(t *testing.T) {
	service, _, cluster := newTestService(t)
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	run := &blockingRun{started: make(chan struct{})}
	runners["blocking"] = func(json.RawMessage) (taskRunner, error) { return run, nil }
	ctx := context.Background()
	task, err := service.startTask(ctx, admin, cluster, "blocking", "blocking", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	<-run.started
	if _, err := service.TaskAction(ctx, admin, cluster.ID, task.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, task.ID, "cancelled")
	if !run.rolledBack || done.Step != 1 {
		t.Fatalf("a cancel during a long step stops it and rolls back: %+v", done)
	}
}

func TestTaskActsWithTheOwnersCurrentRole(t *testing.T) {
	service, _, cluster := newTestService(t)
	roles := map[string]string{"u-admin": RoleAdmin}
	service.UserRole = func(_ context.Context, id string) string { return roles[id] }
	var seen []string
	runners["role"] = func(json.RawMessage) (taskRunner, error) { return &roleRun{seen: &seen}, nil }
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}

	roles["u-admin"] = RoleMember // demoted before the task (re)starts
	task, _ := service.startTask(ctx, admin, cluster, "role", "demoted", nil, false)
	done := waitState(t, service, task.ID, "succeeded")
	if done.Role != RoleMember || len(seen) == 0 || seen[0] != GroupOperator {
		t.Fatalf("a demoted owner's task acts as a member: %+v %v", done, seen)
	}

	delete(roles, "u-admin") // the owner is gone
	task, _ = service.startTask(ctx, admin, cluster, "role", "gone", nil, false)
	if failed := waitState(t, service, task.ID, "failed"); failed.Step != 0 {
		t.Fatalf("a deleted owner's task stops before any step: %+v", failed)
	}
	other := hosts.User{ID: "u-other", Role: RoleAdmin}
	roles["u-other"] = RoleAdmin
	if _, err := service.TaskAction(ctx, other, cluster.ID, task.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	if resumed := waitState(t, service, task.ID, "succeeded"); resumed.UserID != "u-other" {
		t.Fatalf("an administrator takes the task over: %+v", resumed)
	}
}

type roleRun struct{ seen *[]string }

func (r *roleRun) steps() []string      { return []string{"a"} }
func (r *roleRun) pointOfNoReturn() int { return 0 }
func (r *roleRun) run(_ context.Context, t *taskContext, _ int) error {
	*r.seen = append(*r.seen, t.as.Groups[0])
	return nil
}
func (r *roleRun) rollback(context.Context, *taskContext) error { return nil }

// Tasks on the same objects do not run together, and while a task freezes
// a workload the panel's changes to it are blocked.
func TestTaskLocks(t *testing.T) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.objects["/apis/apps/v1/namespaces/shop/deployments/api"] = map[string]any{"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "api", "namespace": "shop", "uid": "d1"}, "spec": map[string]any{"replicas": 1}}
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	run := &blockingRun{started: make(chan struct{})}
	runners["blocking"] = func(json.RawMessage) (taskRunner, error) { return run, nil }
	ctx := context.Background()
	task, err := service.startTask(ctx, admin, cluster, "blocking", "move api", nil, true, objectLock("shop", "Deployment", "api"))
	if err != nil {
		t.Fatal(err)
	}
	<-run.started
	if _, err := service.startTask(ctx, admin, cluster, "blocking", "restore shop", nil, true, namespaceLock("shop")); err == nil {
		t.Fatal("a project-wide task waits for the workload's task")
	}
	if annotation := str(api.memory.objects["/apis/apps/v1/namespaces/shop/deployments/api"], "metadata", "annotations", taskAnnotation); annotation != "blocking:"+task.ID {
		t.Fatalf("the workload is marked: %q", annotation)
	}
	scale := map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "api", "namespace": "shop"}, "spec": map[string]any{"replicas": 3}}
	plan, err := service.Plan(ctx, admin, cluster.ID, []map[string]any{scale})
	if err != nil || !plan.Blocked {
		t.Fatalf("changes wait for the task: %+v %v", plan.Checks, err)
	}
	if _, err := service.TaskAction(ctx, admin, cluster.ID, task.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	waitState(t, service, task.ID, "cancelled")
	if annotation := str(api.memory.objects["/apis/apps/v1/namespaces/shop/deployments/api"], "metadata", "annotations", taskAnnotation); annotation != "" {
		t.Fatalf("the mark is removed: %q", annotation)
	}
	if plan, _ := service.Plan(ctx, admin, cluster.ID, []map[string]any{scale}); plan.Blocked {
		t.Fatalf("free again: %+v", plan.Checks)
	}
}

type offlineRun struct {
	fakeRun
	offline int
}

func (f *offlineRun) run(_ context.Context, _ *taskContext, step int) error {
	f.ran = append(f.ran, step)
	if f.offline > 0 {
		f.offline--
		return fmt.Errorf("升级控制节点失败：%w", relay.ErrRelayUnavailable)
	}
	return nil
}

func TestTaskStepWaitsForAgent(t *testing.T) {
	service, _, _ := newTestService(t)
	defer func(wait, poll time.Duration) { agentWait, agentPoll = wait, poll }(agentWait, agentPoll)
	agentWait, agentPoll = time.Second, time.Millisecond
	task := &taskContext{service: service, task: &Task{ID: "t-agent"}}

	runner := &offlineRun{offline: 3}
	if err := task.runStep(context.Background(), runner, 2); err != nil {
		t.Fatalf("step failed although the agent came back: %v", err)
	}
	if len(runner.ran) != 4 || len(task.task.Log) != 1 {
		t.Fatalf("ran %v, log %v", runner.ran, task.task.Log)
	}

	agentWait = 20 * time.Millisecond
	gone := &offlineRun{offline: 1 << 20}
	if err := task.runStep(context.Background(), gone, 2); !errors.Is(err, relay.ErrRelayUnavailable) {
		t.Fatalf("an agent that never returns must fail the step, got %v", err)
	}

	other := &fakeRun{failAt: 1}
	fakeFailed[1] = false
	if err := task.runStep(context.Background(), other, 1); err == nil || len(other.ran) != 1 {
		t.Fatalf("other errors must not be retried: %v %v", err, other.ran)
	}
}
