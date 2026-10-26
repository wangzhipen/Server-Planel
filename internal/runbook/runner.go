// Package runbook executes a runbook's structured steps on one host as a
// Task Center task: each step's command, then its check; when a step fails
// (or the task is cancelled) the steps already run are undone with their
// rollback commands, newest first.
package runbook

import (
	"context"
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

var ErrInvalid = errors.New("invalid runbook run")

// Step is one structured action. Check verifies the command worked (a
// non-zero exit fails the step); Rollback undoes it.
type Step struct {
	Title    string `json:"title"`
	Command  string `json:"command"`
	Check    string `json:"check,omitempty"`
	Rollback string `json:"rollback,omitempty"`
	// TimeoutSeconds bounds the command and the check each (default 120).
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
}

const (
	MaxSteps       = 30
	maxCommand     = 4000
	defaultTimeout = 120 * time.Second
	maxTimeout     = 30 * time.Minute
)

// Normalize trims the steps and drops empty ones; it fails on too many
// steps or an oversized command.
func Normalize(steps []Step) ([]Step, error) {
	out := []Step{}
	for _, step := range steps {
		step.Title = clip(strings.TrimSpace(step.Title), 120)
		step.Command = strings.TrimSpace(step.Command)
		step.Check = strings.TrimSpace(step.Check)
		step.Rollback = strings.TrimSpace(step.Rollback)
		if step.Command == "" {
			continue
		}
		if len(step.Command) > maxCommand || len(step.Check) > maxCommand || len(step.Rollback) > maxCommand {
			return nil, fmt.Errorf("%w: a command is longer than %d characters", ErrInvalid, maxCommand)
		}
		if step.TimeoutSeconds < 0 || time.Duration(step.TimeoutSeconds)*time.Second > maxTimeout {
			step.TimeoutSeconds = 0
		}
		if step.Title == "" {
			step.Title = clip(step.Command, 60)
		}
		out = append(out, step)
	}
	if len(out) > MaxSteps {
		return nil, fmt.Errorf("%w: at most %d steps", ErrInvalid, MaxSteps)
	}
	return out, nil
}

// Runner starts runs. Exec runs one command on a host (hostexec.Executor.Run).
type Runner struct {
	Tasks *taskcenter.Service
	Exec  func(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error)
	Hosts interface {
		AccessibleHosts(hosts.User) ([]hosts.Host, error)
	}
	// Record audits each command the run executes.
	Record func(ctx context.Context, user hosts.User, hostID, command string, result hostexec.Result, err error)

	mu      sync.Mutex
	running map[string]context.CancelFunc
}

// Register lets the Task Center cancel runs and mark the ones a restart
// interrupted.
func (r *Runner) Register() {
	if r.Tasks != nil {
		r.Tasks.RegisterSourceAdapter(taskcenter.SourceRunbook, adapter{r})
	}
}

// Start runs the steps of runbook name on hostID in the background.
func (r *Runner) Start(ctx context.Context, user hosts.User, name, hostID string, steps []Step) (taskcenter.Task, error) {
	if r == nil || r.Tasks == nil || r.Exec == nil {
		return taskcenter.Task{}, errors.New("runbook execution is unavailable")
	}
	steps, err := Normalize(steps)
	if err != nil {
		return taskcenter.Task{}, err
	}
	if len(steps) == 0 || strings.TrimSpace(hostID) == "" {
		return taskcenter.Task{}, fmt.Errorf("%w: the runbook has no executable steps", ErrInvalid)
	}
	hostName := ""
	if r.Hosts != nil {
		items, err := r.Hosts.AccessibleHosts(user)
		if err != nil {
			return taskcenter.Task{}, err
		}
		for _, host := range items {
			if host.ID == hostID {
				hostName = host.Name
				if hostName == "" {
					hostName = host.Address
				}
			}
		}
		if hostName == "" {
			return taskcenter.Task{}, fmt.Errorf("%w: unknown host", ErrInvalid)
		}
	}
	if hostName == "" {
		hostName = hostID
	}
	task, err := r.Tasks.Create(ctx, taskcenter.Task{UserID: user.ID, Source: taskcenter.SourceRunbook, HostID: hostID, Name: clip("预案 · "+name+" · "+hostName, 200)})
	if err != nil {
		return taskcenter.Task{}, err
	}
	for index, step := range steps {
		_, _ = r.Tasks.SetStage(ctx, user.ID, "admin", taskcenter.Stage{TaskID: task.ID, Sequence: index, Name: step.Title, Status: "queued"})
	}
	runCtx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	if r.running == nil {
		r.running = map[string]context.CancelFunc{}
	}
	r.running[task.ID] = cancel
	r.mu.Unlock()
	go r.run(runCtx, user, task, hostID, steps)
	return task, nil
}

func (r *Runner) run(ctx context.Context, user hosts.User, task taskcenter.Task, hostID string, steps []Step) {
	defer func() {
		r.mu.Lock()
		if cancel := r.running[task.ID]; cancel != nil {
			cancel()
		}
		delete(r.running, task.ID)
		r.mu.Unlock()
	}()
	background := context.Background()
	logf := func(stream, format string, args ...any) {
		_ = r.Tasks.AddLog(background, user.ID, "admin", task.ID, stream, fmt.Sprintf(format, args...))
	}
	stage := func(index int, status, message string, done bool) {
		value := taskcenter.Stage{TaskID: task.ID, Sequence: index, Name: steps[index].Title, Status: status, Message: clip(message, 2000)}
		if done {
			value.Progress, value.FinishedAt = 100, time.Now()
		} else {
			value.StartedAt = time.Now()
		}
		_, _ = r.Tasks.SetStage(background, user.ID, "admin", value)
	}
	_, _ = r.Tasks.Transition(background, user.ID, "admin", task.ID, taskcenter.Running, "开始执行")
	completed := -1
	failure := ""
	for index, step := range steps {
		if ctx.Err() != nil {
			break
		}
		stage(index, "running", "", false)
		_, _ = r.Tasks.UpdateFields(background, user.ID, "admin", task.ID, taskcenter.Running, index*100/len(steps), fmt.Sprintf("第 %d/%d 步：%s", index+1, len(steps), step.Title), "")
		logf("stdout", "▶ 第 %d 步 %s\n$ %s", index+1, step.Title, step.Command)
		output, err := r.command(ctx, user, hostID, step.Command, step.TimeoutSeconds)
		if output != "" {
			logf("stdout", "%s", output)
		}
		if err == nil && step.Check != "" {
			logf("stdout", "检查 check: $ %s", step.Check)
			var checkOutput string
			checkOutput, err = r.command(ctx, user, hostID, step.Check, step.TimeoutSeconds)
			if checkOutput != "" {
				logf("stdout", "%s", checkOutput)
			}
			if err != nil {
				err = fmt.Errorf("检查未通过 check failed: %w", err)
			}
		}
		// The step ran (even partly): its rollback applies from here on.
		completed = index
		if err != nil {
			if ctx.Err() != nil {
				stage(index, "cancelled", "已取消", true)
				break
			}
			failure = fmt.Sprintf("第 %d 步「%s」失败：%v", index+1, step.Title, err)
			stage(index, "failed", err.Error(), true)
			logf("stderr", "%s", failure)
			break
		}
		stage(index, "success", "", true)
	}
	cancelled := ctx.Err() != nil && failure == ""
	for index := completed + 1; index < len(steps); index++ {
		if failure != "" || cancelled {
			stage(index, "cancelled", "未执行", true)
		}
	}
	final, summary := taskcenter.Success, fmt.Sprintf("%d 个步骤全部完成", len(steps))
	if failure != "" || cancelled {
		rolled, rollbackErr := r.rollback(user, hostID, steps, completed, logf)
		if cancelled {
			final, summary = taskcenter.Cancelled, "已取消"
		} else {
			final, summary = taskcenter.Failed, failure
		}
		switch {
		case rollbackErr != "":
			summary += "；回滚未完成：" + rollbackErr
		case rolled > 0:
			summary += fmt.Sprintf("；已回滚 %d 个步骤", rolled)
		}
	}
	errorMessage := ""
	if final == taskcenter.Failed {
		errorMessage = summary
	}
	_, _ = r.Tasks.UpdateFields(background, user.ID, "admin", task.ID, taskcenter.Running, 100, summary, errorMessage)
	if final == taskcenter.Cancelled {
		// Running → Cancelled goes through Cancelling (the adapter usually
		// set it already).
		_, _ = r.Tasks.Transition(background, user.ID, "admin", task.ID, taskcenter.Cancelling, "正在取消")
	}
	_, _ = r.Tasks.Transition(background, user.ID, "admin", task.ID, final, summary)
}

// rollback undoes steps 0..last that have a rollback command, newest first,
// and keeps going past a failed one so as much as possible is undone.
func (r *Runner) rollback(user hosts.User, hostID string, steps []Step, last int, logf func(string, string, ...any)) (int, string) {
	rolled, failures := 0, []string{}
	for index := last; index >= 0; index-- {
		step := steps[index]
		if step.Rollback == "" {
			continue
		}
		logf("stdout", "↩ 回滚第 %d 步 %s\n$ %s", index+1, step.Title, step.Rollback)
		output, err := r.command(context.Background(), user, hostID, step.Rollback, step.TimeoutSeconds)
		if output != "" {
			logf("stdout", "%s", output)
		}
		if err != nil {
			failures = append(failures, fmt.Sprintf("第 %d 步：%v", index+1, err))
			logf("stderr", "回滚第 %d 步失败：%v", index+1, err)
			continue
		}
		rolled++
	}
	return rolled, strings.Join(failures, "；")
}

// command runs one command and turns a non-zero exit into an error.
func (r *Runner) command(ctx context.Context, user hosts.User, hostID, command string, seconds int) (string, error) {
	timeout := defaultTimeout
	if seconds > 0 {
		timeout = time.Duration(seconds) * time.Second
	}
	result, err := r.Exec(ctx, user, hostID, command, timeout)
	if r.Record != nil {
		r.Record(context.Background(), user, hostID, command, result, err)
	}
	output := clip(strings.TrimSpace(result.Output), 8000)
	switch {
	case err != nil:
		return output, err
	case result.TimedOut:
		return output, fmt.Errorf("超时 timed out after %s", timeout)
	case result.ExitCode != 0:
		return output, fmt.Errorf("退出码 exit code %d", result.ExitCode)
	}
	return output, nil
}

func (r *Runner) cancel(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	cancel := r.running[id]
	if cancel != nil {
		cancel()
	}
	return cancel != nil
}

type adapter struct{ runner *Runner }

func (a adapter) Cancel(ctx context.Context, task taskcenter.Task) (taskcenter.Task, error) {
	if !a.runner.cancel(task.ID) {
		if task.Terminal() {
			return taskcenter.Task{}, taskcenter.ErrInvalidTransition
		}
		return a.runner.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Interrupted, "任务已不在运行")
	}
	if task.Status == taskcenter.Running {
		return a.runner.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelling, "正在取消，已执行的步骤会回滚")
	}
	return task, nil
}

// Retry is not offered: run the runbook again from the AI center, after
// checking what the failed run left.
func (a adapter) Retry(context.Context, hosts.User, taskcenter.Task, taskcenter.Task) (taskcenter.Task, error) {
	return taskcenter.Task{}, taskcenter.ErrInvalidTransition
}

func (a adapter) RecoverInterrupted(ctx context.Context, _ hosts.User, task taskcenter.Task) (taskcenter.Task, error) {
	return a.runner.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Interrupted, "面板重启时预案正在执行，请检查主机状态后重新执行")
}

// clip cuts value to at most limit bytes on a character boundary: the Task
// Center limits stage names and messages in bytes, and Chinese characters
// take three each.
func clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit - len("…")
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut] + "…"
}
