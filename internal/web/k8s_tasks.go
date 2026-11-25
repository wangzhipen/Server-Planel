package web

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

// MirrorK8sTasks shows K8s long tasks (migrations, backups, upgrades, node
// joins) in the panel task center, with their progress and log, and lets the
// task center cancel or retry them. K8s keeps running its tasks; the task
// center entry is a projection. Call it before the K8s service resumes tasks.
func MirrorK8sTasks(service *k8s.Service, tasks *taskcenter.Service) {
	if service == nil || tasks == nil {
		return
	}
	mirror := &k8sTaskMirror{k8s: service, tasks: tasks, pending: map[string]k8s.Task{}, logged: map[string]int{}, wake: make(chan struct{}, 1)}
	service.OnTask = mirror.queue
	tasks.RegisterSourceAdapter(taskcenter.SourceK8s, k8sTaskAdapter{mirror})
	go mirror.run()
}

type k8sTaskMirror struct {
	k8s     *k8s.Service
	tasks   *taskcenter.Service
	mu      sync.Mutex
	pending map[string]k8s.Task // latest state per task, written in order
	logged  map[string]int      // log lines already copied, per entry
	wake    chan struct{}
}

// queue keeps only the latest state of each task: a running task saves on
// every log line, and the task center needs the last one.
func (m *k8sTaskMirror) queue(task k8s.Task) {
	m.mu.Lock()
	m.pending[task.ID] = task
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *k8sTaskMirror) run() {
	for range m.wake {
		m.mu.Lock()
		batch := m.pending
		m.pending = map[string]k8s.Task{}
		m.mu.Unlock()
		for _, task := range batch {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, _ = m.sync(ctx, task)
			cancel()
		}
	}
}

func k8sTaskStatus(task k8s.Task) (taskcenter.Status, string) {
	switch task.State {
	case "succeeded":
		return taskcenter.Success, ""
	case "failed":
		return taskcenter.Failed, task.Error
	case "rolledBack":
		return taskcenter.Failed, firstNonEmpty(task.Error, "已回滚 Rolled back")
	case "cancelled":
		return taskcenter.Cancelled, ""
	}
	if task.Cancel {
		return taskcenter.Cancelling, ""
	}
	if !task.StartAt.IsZero() && time.Now().Before(task.StartAt) {
		return taskcenter.Queued, ""
	}
	return taskcenter.Running, ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// logText drops the clock the K8s log puts in front of each line; the task
// center stamps its own.
func logText(line string) string {
	if len(line) > 9 && line[2] == ':' && line[5] == ':' && line[8] == ' ' {
		return line[9:]
	}
	return line
}

func (m *k8sTaskMirror) project(task k8s.Task) taskcenter.Task {
	status, failure := k8sTaskStatus(task)
	progress := 0
	if len(task.Steps) > 0 {
		progress = min(100, task.Step*100/len(task.Steps))
	}
	if status == taskcenter.Success {
		progress = 100
	}
	message := ""
	if len(task.Log) > 0 {
		message = logText(task.Log[len(task.Log)-1])
	}
	return taskcenter.Task{ID: task.MirrorID(), UserID: task.UserID, Source: taskcenter.SourceK8s, SourceID: task.ID, Name: task.Title, Status: status, Progress: progress, Message: message, ErrorMessage: failure}
}

func (m *k8sTaskMirror) sync(ctx context.Context, task k8s.Task) (taskcenter.Task, error) {
	item := m.project(task)
	updated, err := m.tasks.SyncMirror(ctx, item)
	if err == nil && item.Status == taskcenter.Cancelled && updated.Status == taskcenter.Running {
		// A running entry is cancelled through "cancelling".
		stopping := item
		stopping.Status = taskcenter.Cancelling
		if _, err = m.tasks.SyncMirror(ctx, stopping); err == nil {
			updated, err = m.tasks.SyncMirror(ctx, item)
		}
	}
	if err != nil {
		return updated, err
	}
	m.copyLog(ctx, item.ID, task, updated.Terminal())
	return updated, nil
}

// copyLog appends the log lines the entry does not have yet. The K8s log
// keeps its last 200 lines; after a panel restart the count is read back.
func (m *k8sTaskMirror) copyLog(ctx context.Context, entry string, task k8s.Task, terminal bool) {
	m.mu.Lock()
	done, known := m.logged[entry]
	m.mu.Unlock()
	if !known {
		existing, err := m.tasks.Logs(ctx, task.UserID, "admin", entry, 0, 1000)
		if err != nil {
			return
		}
		done = len(existing)
	}
	start := done
	if start > len(task.Log) {
		start = len(task.Log)
	}
	for _, line := range task.Log[start:] {
		stream := "stdout"
		if strings.Contains(line, "失败") || strings.Contains(strings.ToLower(line), "error") {
			stream = "stderr"
		}
		if m.tasks.AddLog(ctx, task.UserID, "admin", entry, stream, logText(line)) != nil {
			break
		}
		done++
	}
	m.mu.Lock()
	if terminal {
		delete(m.logged, entry)
	} else {
		if len(m.logged) >= 2000 {
			removed := 0
			for k := range m.logged {
				delete(m.logged, k)
				removed++
				if removed >= 500 {
					break
				}
			}
		}
		m.logged[entry] = max(done, len(task.Log))
	}
	m.mu.Unlock()
}

type k8sTaskAdapter struct{ mirror *k8sTaskMirror }

// Cancel asks K8s to stop the task; it rolls back while that is still safe
// and the entry follows.
func (a k8sTaskAdapter) Cancel(ctx context.Context, item taskcenter.Task) (taskcenter.Task, error) {
	task, err := a.mirror.k8s.MirroredAction(ctx, hosts.User{ID: item.UserID, Role: k8s.RoleAdmin}, item.SourceID, "cancel", "")
	if err != nil {
		return taskcenter.Task{}, taskcenter.ErrNotCancellable
	}
	task.Cancel = true
	return a.mirror.sync(ctx, task)
}

// Retry resumes the K8s task from the step it stopped at; the reserved entry
// shows the new run.
func (a k8sTaskAdapter) Retry(ctx context.Context, actor hosts.User, previous, reserved taskcenter.Task) (taskcenter.Task, error) {
	// K8s uses the panel roles; a member resumes only their own task.
	task, err := a.mirror.k8s.MirroredAction(ctx, actor, previous.SourceID, "resume", reserved.ID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	return a.mirror.sync(ctx, task)
}

// RecoverInterrupted: K8s resumes its own tasks after a restart, so the
// entry only takes the task's current state.
func (a k8sTaskAdapter) RecoverInterrupted(ctx context.Context, _ hosts.User, item taskcenter.Task) (taskcenter.Task, error) {
	task, err := a.mirror.k8s.MirroredTask(ctx, item.SourceID)
	if err != nil || task.MirrorID() != item.ID {
		return taskcenter.Task{ID: item.ID, UserID: item.UserID, Source: item.Source, SourceID: item.SourceID, Name: item.Name, Status: taskcenter.Interrupted, Progress: -1, Message: "任务在系统重启期间中断"}, nil
	}
	return a.mirror.project(task), nil
}
