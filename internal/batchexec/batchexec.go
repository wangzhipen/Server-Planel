// Package batchexec runs one command on several hosts at once (eight at a
// time), for the terminal page's "run on several hosts". Each run is a Task
// Center task with one stage per host, so it can be cancelled, survives a
// panel restart as a record, and sits with the other long operations; the
// full output of each host stays in memory for an hour.
package batchexec

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

var (
	ErrInvalid  = errors.New("invalid batch command")
	ErrNotFound = errors.New("batch not found")
)

const (
	maxHosts    = 100
	concurrency = 8
	keepFor     = time.Hour
)

// Result is one host's run.
type Result struct {
	HostID     string `json:"hostId"`
	HostName   string `json:"hostName"`
	State      string `json:"state"` // queued | running | success | failed | cancelled
	ExitCode   int    `json:"exitCode"`
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"durationMs"`
}

// Batch is one command over several hosts. ID is the Task Center task's ID
// when the task center is wired.
type Batch struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Command   string    `json:"command"`
	CreatedAt time.Time `json:"createdAt"`
	Root      bool      `json:"root,omitempty"`
	Done      bool      `json:"done"`
	Cancelled bool      `json:"cancelled,omitempty"`
	Results   []Result  `json:"results"`
}

type Service struct {
	Exec func(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error)
	// ExecRoot runs the command as root; on a host whose Agent runs as its
	// own unprivileged user, Exec does not.
	ExecRoot func(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error)
	Hosts    interface {
		AccessibleHosts(hosts.User) ([]hosts.Host, error)
	}
	// Record audits each host's run.
	Record func(user hosts.User, hostID, command string, root bool, result hostexec.Result, err error)
	// Tasks, when set, keeps every run as a task (source "batch").
	Tasks *taskcenter.Service

	mu      sync.Mutex
	batches map[string]*Batch
	cancels map[string]context.CancelFunc
}

// Register lets the Task Center cancel runs and mark the ones a restart
// interrupted.
func (s *Service) Register() {
	if s != nil && s.Tasks != nil {
		s.Tasks.RegisterSourceAdapter(taskcenter.SourceBatch, adapter{s})
	}
}

// Start runs command on hostIDs in the background, as root when root is set.
func (s *Service) Start(user hosts.User, hostIDs []string, command string, timeoutSeconds int, root bool) (Batch, error) {
	command = strings.TrimSpace(command)
	if s == nil || s.Exec == nil || s.Hosts == nil {
		return Batch{}, errors.New("batch commands are unavailable")
	}
	if root && s.ExecRoot == nil {
		return Batch{}, errors.New("running as root is unavailable")
	}
	if command == "" || len(command) > 8000 {
		return Batch{}, fmt.Errorf("%w: command", ErrInvalid)
	}
	if timeoutSeconds <= 0 || timeoutSeconds > 1800 {
		timeoutSeconds = 120
	}
	accessible, err := s.Hosts.AccessibleHosts(user)
	if err != nil {
		return Batch{}, err
	}
	names := map[string]string{}
	for _, host := range accessible {
		if host.Enabled {
			names[host.ID] = host.Name
			if names[host.ID] == "" {
				names[host.ID] = host.Address
			}
		}
	}
	seen := map[string]bool{}
	results := []Result{}
	for _, id := range hostIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		name, ok := names[id]
		if !ok {
			return Batch{}, fmt.Errorf("%w: unknown or disabled host %s", ErrInvalid, id)
		}
		seen[id] = true
		results = append(results, Result{HostID: id, HostName: name, State: "queued", ExitCode: -1})
	}
	if len(results) == 0 || len(results) > maxHosts {
		return Batch{}, fmt.Errorf("%w: pick 1 to %d hosts", ErrInvalid, maxHosts)
	}
	batch := &Batch{UserID: user.ID, Command: command, CreatedAt: time.Now().UTC(), Root: root, Results: results}
	if s.Tasks != nil {
		label := "多主机命令"
		if root {
			label = "多主机命令（root）"
		}
		task, err := s.Tasks.Create(context.Background(), taskcenter.Task{UserID: user.ID, Source: taskcenter.SourceBatch, Name: clipBytes(fmt.Sprintf("%s · %d 台 · %s", label, len(results), firstLine(command)), 200)})
		if err != nil {
			return Batch{}, err
		}
		batch.ID = task.ID
		for index, result := range results {
			_, _ = s.Tasks.SetStage(context.Background(), user.ID, "admin", taskcenter.Stage{TaskID: task.ID, Sequence: index, Name: clipBytes(result.HostName, 120), Status: "queued"})
		}
	} else {
		raw := make([]byte, 8)
		_, _ = rand.Read(raw)
		batch.ID = hex.EncodeToString(raw)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	if s.batches == nil {
		s.batches, s.cancels = map[string]*Batch{}, map[string]context.CancelFunc{}
	}
	for id, old := range s.batches {
		if old.Done && time.Since(old.CreatedAt) > keepFor {
			delete(s.batches, id)
		}
	}
	s.batches[batch.ID] = batch
	s.cancels[batch.ID] = cancel
	snapshot := copyBatch(batch)
	s.mu.Unlock()
	go s.run(ctx, user, batch, time.Duration(timeoutSeconds)*time.Second)
	return snapshot, nil
}

func (s *Service) run(ctx context.Context, user hosts.User, batch *Batch, timeout time.Duration) {
	background := context.Background()
	if s.Tasks != nil {
		_, _ = s.Tasks.Transition(background, user.ID, "admin", batch.ID, taskcenter.Running, "开始执行")
	}
	stage := func(index int, change func(*taskcenter.Stage)) {
		if s.Tasks == nil {
			return
		}
		value := taskcenter.Stage{TaskID: batch.ID, Sequence: index, Name: clipBytes(batch.Results[index].HostName, 120)}
		change(&value)
		_, _ = s.Tasks.SetStage(background, user.ID, "admin", value)
	}
	exec := s.Exec
	if batch.Root {
		exec = s.ExecRoot
	}
	var finished int
	slots := make(chan struct{}, concurrency)
	var wait sync.WaitGroup
	for index := range batch.Results {
		wait.Add(1)
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			wait.Done()
			continue
		}
		go func(index int) {
			defer wait.Done()
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			s.update(batch, index, func(result *Result) { result.State = "running" })
			stage(index, func(value *taskcenter.Stage) { value.Status, value.StartedAt = "running", time.Now() })
			hostID := batch.Results[index].HostID
			runCtx, cancel := context.WithTimeout(ctx, timeout+30*time.Second)
			outcome, err := exec(runCtx, user, hostID, batch.Command, timeout)
			cancel()
			if s.Record != nil {
				s.Record(user, hostID, batch.Command, batch.Root, outcome, err)
			}
			var done Result
			s.update(batch, index, func(result *Result) {
				result.ExitCode, result.DurationMS = outcome.ExitCode, outcome.DurationMS
				result.Output = clipBytes(outcome.Output, 64*1024)
				switch {
				case err != nil && ctx.Err() != nil:
					result.State, result.Error = "cancelled", "cancelled"
				case err != nil:
					result.State, result.Error = "failed", err.Error()
				case outcome.TimedOut:
					result.State, result.Error = "failed", "timed out"
				case outcome.ExitCode != 0:
					result.State = "failed"
				default:
					result.State = "success"
				}
				done = *result
			})
			s.mu.Lock()
			finished++
			progress := finished * 100 / len(batch.Results)
			s.mu.Unlock()
			if s.Tasks != nil {
				summary := fmt.Sprintf("退出码 %d · %.1fs", done.ExitCode, float64(done.DurationMS)/1000)
				if done.Error != "" {
					summary = done.Error
				}
				stage(index, func(value *taskcenter.Stage) {
					value.Status, value.Progress, value.FinishedAt = done.State, 100, time.Now()
					value.Message = clipBytes(summary+"\n"+tail(done.Output, 1600), 2000)
				})
				stream := "stdout"
				if done.State != "success" {
					stream = "stderr"
				}
				_ = s.Tasks.AddLog(background, user.ID, "admin", batch.ID, stream, clipBytes(fmt.Sprintf("▶ %s：%s\n%s", done.HostName, summary, done.Output), 16*1024))
				_, _ = s.Tasks.UpdateFields(background, user.ID, "admin", batch.ID, taskcenter.Running, progress, fmt.Sprintf("已完成 %d/%d 台", finished, len(batch.Results)), "")
			}
		}(index)
	}
	wait.Wait()
	cancelled := ctx.Err() != nil
	s.mu.Lock()
	ok, failed, skipped := 0, 0, []int{}
	for index := range batch.Results {
		switch batch.Results[index].State {
		case "success":
			ok++
		case "queued", "running":
			batch.Results[index].State = "cancelled"
			skipped = append(skipped, index)
		case "cancelled":
		default:
			failed++
		}
	}
	batch.Done, batch.Cancelled = true, cancelled
	if cancel := s.cancels[batch.ID]; cancel != nil {
		cancel()
	}
	delete(s.cancels, batch.ID)
	s.mu.Unlock()
	if s.Tasks == nil {
		return
	}
	for _, index := range skipped {
		stage(index, func(value *taskcenter.Stage) { value.Status, value.Progress, value.FinishedAt, value.Message = "cancelled", 100, time.Now(), "未执行" })
	}
	summary := fmt.Sprintf("成功 %d 台，失败 %d 台", ok, failed)
	final, errorMessage := taskcenter.Success, ""
	switch {
	case cancelled:
		final, summary = taskcenter.Cancelled, "已取消；"+summary
	case failed > 0:
		final, errorMessage = taskcenter.Failed, summary
	}
	_, _ = s.Tasks.UpdateFields(background, user.ID, "admin", batch.ID, taskcenter.Running, 100, summary, errorMessage)
	if final == taskcenter.Cancelled {
		_, _ = s.Tasks.Transition(background, user.ID, "admin", batch.ID, taskcenter.Cancelling, "正在取消")
	}
	_, _ = s.Tasks.Transition(background, user.ID, "admin", batch.ID, final, summary)
}

func (s *Service) update(batch *Batch, index int, change func(*Result)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&batch.Results[index])
}

// Get returns a batch to the user who started it (or an administrator).
// After a panel restart only the task's per-host summaries remain.
func (s *Service) Get(user hosts.User, id string) (Batch, error) {
	s.mu.Lock()
	batch, ok := s.batches[id]
	if ok {
		defer s.mu.Unlock()
		if batch.UserID != user.ID && user.Role != "admin" {
			return Batch{}, ErrNotFound
		}
		return copyBatch(batch), nil
	}
	s.mu.Unlock()
	if s.Tasks == nil {
		return Batch{}, ErrNotFound
	}
	ctx := context.Background()
	task, err := s.Tasks.Get(ctx, user.ID, user.Role, id)
	if err != nil || task.Source != taskcenter.SourceBatch {
		return Batch{}, ErrNotFound
	}
	stages, _ := s.Tasks.Stages(ctx, user.ID, user.Role, id)
	out := Batch{ID: task.ID, UserID: task.UserID, Command: task.Name, CreatedAt: task.CreatedAt, Done: task.Terminal(), Cancelled: task.Status == taskcenter.Cancelled, Results: []Result{}}
	for _, value := range stages {
		state := value.Status
		if state == "" || state == "queued" || state == "running" {
			if out.Done {
				state = "cancelled"
			}
		}
		out.Results = append(out.Results, Result{HostName: value.Name, State: state, ExitCode: -1, Output: value.Message})
	}
	return out, nil
}

// cancel stops a running batch; hosts not started yet are skipped and the
// commands already running are ended.
func (s *Service) cancel(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cancel := s.cancels[id]
	if cancel != nil {
		cancel()
	}
	return cancel != nil
}

type adapter struct{ service *Service }

func (a adapter) Cancel(ctx context.Context, task taskcenter.Task) (taskcenter.Task, error) {
	if !a.service.cancel(task.ID) {
		if task.Terminal() {
			return taskcenter.Task{}, taskcenter.ErrInvalidTransition
		}
		return a.service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Interrupted, "任务已不在运行")
	}
	if task.Status == taskcenter.Running {
		return a.service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelling, "正在取消")
	}
	return task, nil
}

// Retry is not offered: run the command again from the terminal page.
func (a adapter) Retry(context.Context, hosts.User, taskcenter.Task, taskcenter.Task) (taskcenter.Task, error) {
	return taskcenter.Task{}, taskcenter.ErrInvalidTransition
}

func (a adapter) RecoverInterrupted(ctx context.Context, _ hosts.User, task taskcenter.Task) (taskcenter.Task, error) {
	return a.service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Interrupted, "面板重启时命令正在执行，请检查各主机的状态")
}

func copyBatch(batch *Batch) Batch {
	out := *batch
	out.Results = append([]Result(nil), batch.Results...)
	return out
}

func firstLine(value string) string {
	if index := strings.IndexByte(value, '\n'); index >= 0 {
		return value[:index] + " …"
	}
	return value
}

// clipBytes cuts value to at most limit bytes on a rune boundary.
func clipBytes(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit - len("…")
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut] + "…"
}

// tail keeps the last limit bytes of value, on a rune boundary.
func tail(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	start := len(value) - limit
	for start < len(value) && !utf8.RuneStart(value[start]) {
		start++
	}
	return "…" + value[start:]
}
