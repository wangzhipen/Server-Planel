package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/relay"
	"github.com/google/uuid"
)

// Task is a long operation (storage migration, later backup and restore)
// made of idempotent steps. Its progress is saved after every step, so a
// panel restart continues it — or rolls it back while that is still safe.
type Task struct {
	ID        string          `json:"id"`
	ClusterID string          `json:"clusterId"`
	Kind      string          `json:"kind"` // migrate
	Title     string          `json:"title"`
	UserID    string          `json:"userId"`
	Role      string          `json:"role"`
	State     string          `json:"state"` // running | succeeded | failed | rolledBack | cancelled
	Step      int             `json:"step"`  // index of the next step to run
	Steps     []string        `json:"steps"`
	Log       []string        `json:"log"`
	Error     string          `json:"error,omitempty"`
	Params    json.RawMessage `json:"params"`
	// Data is what earlier steps learned (original replicas, claim names).
	Data   map[string]string `json:"data"`
	Cancel bool              `json:"cancel,omitempty"`
	// Locks and Freeze: see tasklocks.go.
	Locks  []string `json:"locks,omitempty"`
	Freeze bool     `json:"freeze,omitempty"`
	// StartAt: the task waits until then (objects are not frozen yet).
	StartAt time.Time `json:"startAt,omitempty"`
	// Mirror is the panel task center entry of the current run: the task ID
	// at first, a new entry after each resume.
	Mirror    string    `json:"mirror,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func init() {
	schema = append(schema, `CREATE TABLE IF NOT EXISTS k8s_tasks (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, state TEXT NOT NULL, data TEXT NOT NULL, updated_at TEXT NOT NULL)`)
}

// MirrorID is the task center entry the task's current run is shown as.
func (t Task) MirrorID() string {
	if t.Mirror != "" {
		return t.Mirror
	}
	return t.ID
}

func (s *Service) taskSaved(task Task) {
	if task.Kind == "build" {
		s.buildTaskSaved(task)
	}
	if s.OnTask != nil {
		s.OnTask(task)
	}
}

func (s Store) saveTask(ctx context.Context, task Task) error {
	if len(task.Log) > 200 {
		task.Log = task.Log[len(task.Log)-200:]
	}
	data, _ := json.Marshal(task)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO k8s_tasks (id,cluster_id,state,data,updated_at) VALUES (?,?,?,?,?) ON CONFLICT (id) DO UPDATE SET state=excluded.state, data=excluded.data, updated_at=excluded.updated_at`,
		task.ID, task.ClusterID, task.State, string(data), task.UpdatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s Store) tasks(ctx context.Context, clusterID, state string) ([]Task, error) {
	query, args := `SELECT data FROM k8s_tasks WHERE 1=1`, []any{}
	if clusterID != "" {
		query, args = query+` AND cluster_id=?`, append(args, clusterID)
	}
	if state != "" {
		query, args = query+` AND state=?`, append(args, state)
	}
	rows, err := s.DB.QueryContext(ctx, query+` ORDER BY updated_at DESC LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		var data string
		if rows.Scan(&data) != nil {
			continue
		}
		var task Task
		if json.Unmarshal([]byte(data), &task) == nil {
			out = append(out, task)
		}
	}
	return out, rows.Err()
}

func (s Store) task(ctx context.Context, id string) (Task, error) {
	var data string
	if err := s.DB.QueryRowContext(ctx, `SELECT data FROM k8s_tasks WHERE id=?`, id).Scan(&data); err != nil {
		return Task{}, ErrNotFound
	}
	var task Task
	return task, json.Unmarshal([]byte(data), &task)
}

// step is one idempotent unit of a task: running it again after an
// interruption must be harmless. rollback undoes everything up to (and not
// including) a point of no return.
type taskRunner interface {
	steps() []string
	run(ctx context.Context, t *taskContext, step int) error
	// pointOfNoReturn is the first step after which the task can only go
	// forward.
	pointOfNoReturn() int
	rollback(ctx context.Context, t *taskContext) error
}

type taskContext struct {
	service *Service
	task    *Task
	user    hosts.User
	cluster Cluster
	client  *Client
	as      *Identity
}

func (t *taskContext) logf(format string, args ...any) {
	t.task.Log = append(t.task.Log, time.Now().Format("15:04:05")+" "+fmt.Sprintf(format, args...))
	t.task.UpdatedAt = time.Now()
	t.save()
}

// save stores the running task. The runner owns the stored copy while it
// runs, so a cancel request is kept in memory (cancelRequests) and folded
// in here instead of being overwritten by the runner's next save.
func (t *taskContext) save() {
	if _, cancelled := cancelRequests.Load(t.task.ID); cancelled {
		t.task.Cancel = true
	}
	if t.service.Store.saveTask(context.Background(), *t.task) == nil {
		t.service.taskSaved(*t.task)
	}
}

func (t *taskContext) cancelled() bool {
	_, requested := cancelRequests.Load(t.task.ID)
	return requested || t.task.Cancel
}

var (
	taskMu         sync.Mutex // serializes starting tasks (lock checks)
	runningTasks   sync.Map   // task ID -> context.CancelFunc
	cancelRequests sync.Map   // task ID -> struct{}: cancel asked while running
	stepCancels    sync.Map   // task ID -> context.CancelFunc of the running step
	runners        = map[string]func(json.RawMessage) (taskRunner, error){}
)

// startTask stores a new task and runs it in the background.
func (s *Service) startTask(ctx context.Context, user hosts.User, cluster Cluster, kind, title string, params any, freeze bool, locks ...string) (Task, error) {
	data, _ := json.Marshal(params)
	factory, ok := runners[kind]
	if !ok {
		return Task{}, ErrInvalid
	}
	runner, err := factory(data)
	if err != nil {
		return Task{}, err
	}
	taskMu.Lock()
	defer taskMu.Unlock()
	running := mustTasks(s.Store.tasks(ctx, cluster.ID, "running"))
	for _, task := range running {
		if task.Title == title {
			return Task{}, fmt.Errorf("%w: the same task is already running", ErrInvalid)
		}
	}
	if busy := lockedBy(running, locks, false); busy != nil {
		return Task{}, fmt.Errorf("%w: the task %q is working on the same objects; start this one after it finishes", ErrConflict, busy.Title)
	}
	now := s.now()
	task := Task{ID: uuid.NewString(), ClusterID: cluster.ID, Kind: kind, Title: title, UserID: user.ID, Role: user.Role, State: "running", Steps: runner.steps(), Params: data, Data: map[string]string{}, Locks: locks, Freeze: freeze, CreatedAt: now, UpdatedAt: now}
	if scheduled, ok := params.(interface{ startAt() time.Time }); ok {
		task.StartAt = scheduled.startAt()
	}
	if err := s.Store.saveTask(ctx, task); err != nil {
		return Task{}, err
	}
	s.taskSaved(task)
	s.audit(ctx, user, "k8s.task."+kind, cluster, "success", title)
	go s.runTask(task)
	return task, nil
}

func mustTasks(tasks []Task, _ error) []Task { return tasks }

// runTask executes the remaining steps; a failure before the point of no
// return rolls back, after it the task stops and waits to be resumed.
func (s *Service) runTask(task Task) {
	if _, running := runningTasks.Load(task.ID); running {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	runningTasks.Store(task.ID, cancel)
	defer func() { cancel(); runningTasks.Delete(task.ID); cancelRequests.Delete(task.ID) }()
	user := hosts.User{ID: task.UserID, Role: task.Role}
	t := &taskContext{service: s, task: &task, user: user}
	// The task acts with its owner's current role, not the role it had when
	// it started: a demoted or deleted owner's task must not keep acting as
	// an administrator (after a restart or a resume).
	if s.UserRole != nil {
		switch role := s.UserRole(ctx, task.UserID); role {
		case "":
			task.State, task.Error = "failed", "创建任务的用户已不存在；管理员可以接手继续执行"
			t.logf("失败：%s", task.Error)
			return
		case RoleReadOnly:
			task.State, task.Error = "failed", "创建任务的用户已改为只读；管理员可以接手继续执行"
			t.logf("失败：%s", task.Error)
			return
		default:
			if role != task.Role {
				t.logf("任务所有者的角色已从 %s 改为 %s，按新角色继续", task.Role, role)
				task.Role, user.Role, t.user.Role = role, role, role
			}
		}
	}
	fail := func(err error) {
		task.State, task.Error = "failed", err.Error()
		t.logf("失败：%v", err)
	}
	factory := runners[task.Kind]
	runner, err := factory(task.Params)
	if err != nil {
		fail(err)
		return
	}
	cluster, err := s.Cluster(ctx, user, task.ClusterID)
	if err == nil {
		t.cluster = s.liveFirst(ctx, user, cluster)
		t.client, err = s.client(ctx, cluster)
	}
	if err != nil {
		fail(err)
		return
	}
	t.as = s.Identity(ctx, user)
	if wait := time.Until(task.StartAt); wait > 0 && task.Step == 0 {
		t.logf("计划于 %s 开始", task.StartAt.Local().Format("2006-01-02 15:04"))
		for time.Now().Before(task.StartAt) {
			if t.cancelled() {
				task.State = "cancelled"
				t.logf("已取消（尚未开始）")
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(min(time.Until(task.StartAt), time.Second)):
			}
		}
		t.logf("到达计划时间，开始执行")
	}
	t.markTask(ctx, task.ID)
	defer func() {
		if task.State != "running" {
			t.markTask(context.Background(), "")
		}
	}()
	steps := runner.steps()
	rollBackCancelled := func() {
		t.logf("已取消，正在回退")
		if err := runner.rollback(ctx, t); err != nil {
			fail(fmt.Errorf("回退失败：%w", err))
			return
		}
		task.State = "cancelled"
		t.logf("已回退到开始前的状态")
	}
	ignoredCancel := false
	for task.Step < len(steps) {
		if t.cancelled() {
			if task.Step < runner.pointOfNoReturn() {
				rollBackCancelled()
				return
			}
			if !ignoredCancel {
				ignoredCancel = true
				t.logf("已过不可回退的步骤，取消无效，继续完成剩余步骤")
			}
		}
		t.logf("▶ %s", steps[task.Step])
		// A cancel interrupts a step before the point of no return (a long
		// copy, a wait) instead of waiting for it to finish.
		stepCtx, stopStep := context.WithCancel(ctx)
		if task.Step < runner.pointOfNoReturn() {
			stepCancels.Store(task.ID, stopStep)
		}
		err := t.runStep(stepCtx, runner, task.Step)
		stepCancels.Delete(task.ID)
		stopStep()
		if err != nil && t.cancelled() && task.Step < runner.pointOfNoReturn() {
			rollBackCancelled()
			return
		}
		if err != nil {
			if task.Step < runner.pointOfNoReturn() {
				t.logf("步骤失败：%v；正在回退", err)
				if rollbackErr := runner.rollback(ctx, t); rollbackErr != nil {
					fail(fmt.Errorf("%v；回退也失败：%w", err, rollbackErr))
					return
				}
				task.State, task.Error = "rolledBack", err.Error()
				t.logf("已回退到操作前的状态")
				return
			}
			fail(fmt.Errorf("%v（已过不可回退的步骤，修复问题后可以继续）", err))
			return
		}
		task.Step++
		task.UpdatedAt = s.now()
		t.save()
	}
	task.State = "succeeded"
	t.logf("完成")
}

// ResumeTasks continues tasks that were running when the panel stopped.
func (s *Service) ResumeTasks(ctx context.Context) {
	tasks, err := s.Store.tasks(ctx, "", "running")
	if err != nil {
		return
	}
	for _, task := range tasks {
		task.Log = append(task.Log, time.Now().Format("15:04:05")+" 面板重启后继续执行")
		go s.runTask(task)
	}
}

// Tasks lists a cluster's tasks.
func (s *Service) Tasks(ctx context.Context, user hosts.User, clusterID string) ([]Task, error) {
	if _, err := s.Cluster(ctx, user, clusterID); err != nil {
		return nil, err
	}
	return s.Store.tasks(ctx, clusterID, "")
}

// TaskAction cancels a running task (rolled back while still safe) or
// resumes a failed one.
func (s *Service) TaskAction(ctx context.Context, user hosts.User, clusterID, id, action string) (Task, error) {
	task, err := s.Store.task(ctx, id)
	if err != nil || task.ClusterID != clusterID {
		return Task{}, ErrNotFound
	}
	return s.taskAction(ctx, user, task, action, "")
}

// MirroredTask reads a task for the panel task center, which has already
// checked that the caller owns the entry (or is an administrator).
func (s *Service) MirroredTask(ctx context.Context, id string) (Task, error) {
	return s.Store.task(ctx, id)
}

// MirroredAction cancels or resumes a task from the panel task center; a
// resumed run is shown as the entry mirror.
func (s *Service) MirroredAction(ctx context.Context, user hosts.User, id, action, mirror string) (Task, error) {
	task, err := s.Store.task(ctx, id)
	if err != nil {
		return Task{}, ErrNotFound
	}
	return s.taskAction(ctx, user, task, action, mirror)
}

func (s *Service) taskAction(ctx context.Context, user hosts.User, task Task, action, mirror string) (Task, error) {
	if user.Role == RoleReadOnly {
		return Task{}, ErrDenied
	}
	if user.Role != RoleAdmin && task.UserID != user.ID {
		return Task{}, ErrDenied
	}
	switch action {
	case "cancel":
		if task.State != "running" {
			return task, fmt.Errorf("%w: the task is not running", ErrInvalid)
		}
		task.Cancel = true
		if _, running := runningTasks.Load(task.ID); running {
			// The runner owns the stored task: tell it in memory, and stop
			// the step it is in (only before the point of no return).
			cancelRequests.Store(task.ID, struct{}{})
			if stop, ok := stepCancels.Load(task.ID); ok {
				stop.(context.CancelFunc)()
			}
			return task, nil
		}
	case "resume":
		if task.State != "failed" {
			return task, fmt.Errorf("%w: only failed tasks can be resumed", ErrInvalid)
		}
		task.State, task.Error = "running", ""
		task.Log = append(task.Log, time.Now().Format("15:04:05")+" 继续执行")
		if task.UserID != user.ID {
			// An administrator takes over: the rest runs as them.
			task.Log = append(task.Log, time.Now().Format("15:04:05")+" 由管理员接手")
			task.UserID = user.ID
		}
		task.Role = user.Role
		// The earlier run's task center entry stays failed; this run is a
		// new one.
		if mirror == "" {
			mirror = uuid.NewString()
		}
		task.Mirror = mirror
		defer func() { go s.runTask(task) }()
	default:
		return task, ErrInvalid
	}
	task.UpdatedAt = s.now()
	if err := s.Store.saveTask(ctx, task); err != nil {
		return task, err
	}
	s.taskSaved(task)
	return task, nil
}

// agentWait is how long a step waits for a host's Agent to come back: after
// a panel restart the Agents reconnect within a minute or so, and a task that
// resumes first must not fail past its point of no return for that.
var agentWait, agentPoll = 5 * time.Minute, 5 * time.Second

// runStep runs a step, running it again while the Agent it needs is offline.
// The relay refuses before anything runs on the host, so the retry is safe.
func (t *taskContext) runStep(ctx context.Context, runner taskRunner, step int) error {
	deadline := time.Now().Add(agentWait)
	logged := false
	for {
		err := runner.run(ctx, t, step)
		if !agentOffline(err) || time.Now().After(deadline) {
			return err
		}
		if !logged {
			logged = true
			t.logf("主机 Agent 暂时不在线，等待重连后重试（最多 %d 分钟）", int(agentWait.Minutes()))
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(agentPoll):
		}
	}
}

func agentOffline(err error) bool {
	return err != nil && (errors.Is(err, relay.ErrRelayUnavailable) || strings.Contains(err.Error(), relay.ErrRelayUnavailable.Error()))
}
