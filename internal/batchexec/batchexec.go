// Package batchexec runs one command on several hosts at once (eight at a
// time), for the terminal page's "run on several hosts". Each run is a Task
// Center task with one stage per host, so it can be cancelled, survives a
// panel restart as a record, and sits with the other long operations; the
// full output of each host stays in memory for an hour.
//
// A run can go in waves: hosts are taken WaveSize at a time, and between
// waves the run pauses after the first wave (Canary) or once the failure
// rate so far reaches FailurePercent, until it is resumed or cancelled.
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
	// Script names the library script the command came from.
	Script         string `json:"script,omitempty"`
	WaveSize       int    `json:"waveSize,omitempty"`
	FailurePercent int    `json:"failurePercent,omitempty"`
	Canary         bool   `json:"canary,omitempty"`
	// Wave is the wave running or about to run (1-based) of Waves.
	Wave  int `json:"wave,omitempty"`
	Waves int `json:"waves,omitempty"`
	// Paused is set between waves until Resume; PauseReason is "canary" or
	// "failures".
	Paused      bool   `json:"paused,omitempty"`
	PauseReason string `json:"pauseReason,omitempty"`
}

// Job is everything a run can be started with.
type Job struct {
	HostIDs        []string
	Command        string
	TimeoutSeconds int
	Root           bool
	// Params fill the command's {{name}} placeholders.
	Params         map[string]string
	Script         string
	WaveSize       int
	FailurePercent int
	Canary         bool
}

// waves splits count hosts into consecutive groups of size (all at once
// when size is 0 or covers them all).
func waves(count, size int) [][]int {
	if size <= 0 || size >= count {
		size = count
	}
	groups := [][]int{}
	for start := 0; start < count; start += size {
		group := []int{}
		for index := start; index < start+size && index < count; index++ {
			group = append(group, index)
		}
		groups = append(groups, group)
	}
	return groups
}

// pauseReason says whether a run should stop before its next wave: after
// the first wave of a canary run, or once failed/finished reaches percent.
func pauseReason(wave int, canary bool, failed, finished, percent int) string {
	if wave == 0 && canary {
		return "canary"
	}
	if percent > 0 && finished > 0 && failed*100 >= percent*finished {
		return "failures"
	}
	return ""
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
	resumes map[string]chan struct{}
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
	return s.StartJob(user, Job{HostIDs: hostIDs, Command: command, TimeoutSeconds: timeoutSeconds, Root: root})
}

// StartJob runs a job in the background.
func (s *Service) StartJob(user hosts.User, job Job) (Batch, error) {
	hostIDs, timeoutSeconds, root := job.HostIDs, job.TimeoutSeconds, job.Root
	command := strings.TrimSpace(job.Command)
	if s == nil || s.Exec == nil || s.Hosts == nil {
		return Batch{}, errors.New("batch commands are unavailable")
	}
	if root && s.ExecRoot == nil {
		return Batch{}, errors.New("running as root is unavailable")
	}
	if command == "" {
		return Batch{}, fmt.Errorf("%w: command", ErrInvalid)
	}
	if len(command) > MaxCommand {
		return Batch{}, invalidText(fmt.Sprintf("命令最长 %d 字节（当前 %d）；更长的脚本请先用文件管理上传到主机，再运行 sh 文件路径 / A command is at most %d bytes (this one has %d); upload a longer script with Files and run it by path", MaxCommand, len(command), MaxCommand, len(command)))
	}
	if len(Placeholders(command)) > 0 {
		rendered, err := Render(command, job.Params)
		if err != nil {
			return Batch{}, err
		}
		command = strings.TrimSpace(rendered)
		if command == "" || len(command) > 16000 {
			return Batch{}, fmt.Errorf("%w: command", ErrInvalid)
		}
	}
	if job.WaveSize < 0 || job.WaveSize > maxHosts || job.FailurePercent < 0 || job.FailurePercent > 100 {
		return Batch{}, fmt.Errorf("%w: wave size or failure threshold", ErrInvalid)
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
	batch := &Batch{UserID: user.ID, Command: command, CreatedAt: time.Now().UTC(), Root: root, Results: results, Script: clipBytes(strings.TrimSpace(job.Script), 120), WaveSize: job.WaveSize, FailurePercent: job.FailurePercent}
	batch.Waves = len(waves(len(results), job.WaveSize))
	batch.Canary = job.Canary && batch.Waves > 1
	if batch.Waves > 1 {
		batch.Wave = 1
	}
	if s.Tasks != nil {
		label := "多主机命令"
		if root {
			label = "多主机命令（root）"
		}
		subject := firstLine(command)
		if batch.Script != "" {
			subject = "脚本 " + batch.Script
		}
		task, err := s.Tasks.Create(context.Background(), taskcenter.Task{UserID: user.ID, Source: taskcenter.SourceBatch, Name: clipBytes(fmt.Sprintf("%s · %d 台 · %s", label, len(results), subject), 200)})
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
	if s.resumes == nil {
		s.resumes = map[string]chan struct{}{}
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
	var finished, failedSoFar int
	slots := make(chan struct{}, concurrency)
	for waveIndex, group := range waves(len(batch.Results), batch.WaveSize) {
		if ctx.Err() != nil {
			break
		}
		if waveIndex > 0 {
			s.mu.Lock()
			reason := pauseReason(waveIndex-1, batch.Canary, failedSoFar, finished, batch.FailurePercent)
			failedNow, finishedNow := failedSoFar, finished
			s.mu.Unlock()
			if reason != "" && !s.pause(ctx, user, batch, reason, failedNow, finishedNow) {
				break
			}
			s.mu.Lock()
			batch.Wave = waveIndex + 1
			s.mu.Unlock()
		}
		var wait sync.WaitGroup
		for _, index := range group {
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
					result.Output = outputOf(outcome, 64*1024)
					switch {
					case err != nil && ctx.Err() != nil:
						result.State, result.Error = "cancelled", "cancelled"
					case err != nil:
						result.State, result.Error = "failed", err.Error()
					case outcome.TimedOut:
						result.State, result.Error = "failed", fmt.Sprintf("超时（%d 秒），面板已尝试结束主机上的进程 / Timed out after %d s; the panel tried to stop it on the host", int(timeout/time.Second), int(timeout/time.Second))
					case outcome.ExitCode != 0:
						result.State = "failed"
					default:
						result.State = "success"
					}
					done = *result
				})
				s.mu.Lock()
				finished++
				finishedSnap := finished
				if done.State == "failed" {
					failedSoFar++
				}
				progress := finishedSnap * 100 / len(batch.Results)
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
					header := clipBytes(fmt.Sprintf("▶ %s：%s\n", done.HostName, summary), 1024)
					_ = s.Tasks.AddLog(background, user.ID, "admin", batch.ID, stream, header+headTail(done.Output, 16*1024-len(header)))
					_, _ = s.Tasks.UpdateFields(background, user.ID, "admin", batch.ID, taskcenter.Running, progress, fmt.Sprintf("已完成 %d/%d 台", finishedSnap, len(batch.Results)), "")
				}
			}(index)
		}
		wait.Wait()
	}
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
		stage(index, func(value *taskcenter.Stage) {
			value.Status, value.Progress, value.FinishedAt, value.Message = "cancelled", 100, time.Now(), "未执行"
		})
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

// pause holds a run between waves until Resume (true) or cancellation
// (false).
func (s *Service) pause(ctx context.Context, user hosts.User, batch *Batch, reason string, failed, finished int) bool {
	resume := make(chan struct{})
	s.mu.Lock()
	batch.Paused, batch.PauseReason = true, reason
	s.resumes[batch.ID] = resume
	s.mu.Unlock()
	background := context.Background()
	if s.Tasks != nil {
		message := fmt.Sprintf("首批 %d 台已完成（失败 %d），确认后继续", finished, failed)
		if reason == "failures" {
			message = fmt.Sprintf("失败率 %d%% 达到阈值 %d%%（失败 %d/%d），已暂停", failed*100/finished, batch.FailurePercent, failed, finished)
		}
		_, _ = s.Tasks.UpdateFields(background, user.ID, "admin", batch.ID, taskcenter.Running, -1, message, "")
		_, _ = s.Tasks.Transition(background, user.ID, "admin", batch.ID, taskcenter.Paused, message)
	}
	resumed := false
	select {
	case <-resume:
		resumed = true
	case <-ctx.Done():
	}
	s.mu.Lock()
	batch.Paused, batch.PauseReason = false, ""
	delete(s.resumes, batch.ID)
	s.mu.Unlock()
	if resumed && s.Tasks != nil {
		_, _ = s.Tasks.Transition(background, user.ID, "admin", batch.ID, taskcenter.Running, "继续执行")
	}
	return resumed
}

// ErrNotPaused is returned when resuming a run that is not waiting.
var ErrNotPaused = errors.New("batch is not paused")

// Resume lets a paused run go on with its next wave.
func (s *Service) Resume(user hosts.User, id string) (Batch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	batch, ok := s.batches[id]
	if !ok || (batch.UserID != user.ID && user.Role != "admin") {
		return Batch{}, ErrNotFound
	}
	resume := s.resumes[id]
	if resume == nil {
		return Batch{}, ErrNotPaused
	}
	close(resume)
	delete(s.resumes, id)
	batch.Paused, batch.PauseReason = false, ""
	return copyBatch(batch), nil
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
	if task.Status == taskcenter.Running || task.Status == taskcenter.Paused {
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

// headTail keeps the start and the end of value within limit bytes and says
// in between how much was left out, so the result (usually at the end) is
// never the part that disappears (B3-01).
func headTail(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	marker := func(lines, bytes int) string {
		return fmt.Sprintf("\n… 已省略 %d 行（%s）/ %d lines (%s) omitted …\n", lines, sizeText(bytes), lines, sizeText(bytes))
	}
	room := limit - len(marker(len(value), len(value)))
	if room < 64 {
		return clipBytes(value, limit)
	}
	headEnd := room / 2
	for headEnd > 0 && !utf8.RuneStart(value[headEnd]) {
		headEnd--
	}
	tailStart := len(value) - (room - headEnd)
	for tailStart < len(value) && !utf8.RuneStart(value[tailStart]) {
		tailStart++
	}
	left := value[headEnd:tailStart]
	return value[:headEnd] + marker(strings.Count(left, "\n"), len(left)) + value[tailStart:]
}

func sizeText(bytes int) string {
	if bytes >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20))
	}
	return fmt.Sprintf("%.1f KB", float64(bytes)/1024)
}

// outputOf is what a host's result keeps: the head and the end, and a note
// when the host already cut the output before it reached the panel.
func outputOf(outcome hostexec.Result, limit int) string {
	output := headTail(outcome.Output, limit)
	if outcome.Truncated {
		output += "\n… 输出超过 256 KB，主机只送回了前 256 KB / Output over 256 KB; the host sent only the first 256 KB\n"
	}
	return output
}

// MaxCommand is the longest command a batch accepts as typed.
const MaxCommand = 8000

// invalidText is an ErrInvalid whose message is shown to the user as it is.
type invalidText string

func (e invalidText) Error() string { return string(e) }
func (e invalidText) Unwrap() error { return ErrInvalid }
