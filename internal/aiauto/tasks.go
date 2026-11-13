package aiauto

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// A Task is a check the user described in plain words ("every morning at 9
// look at web01's disk and certificates and tell me if something is wrong")
// that the AI runs on a schedule. Runs are read-only, end in a stored report
// and, depending on Notify, a message to the notification channels.
type Task struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
	HostID string `json:"hostId,omitempty"`
	// Every is "hours" (every EveryHours hours), "daily" or "weekly" (at
	// Hour:Minute, on Weekday for weekly; 0 = Sunday).
	Every      string `json:"every"`
	EveryHours int    `json:"everyHours,omitempty"`
	Hour       int    `json:"hour"`
	Minute     int    `json:"minute"`
	Weekday    int    `json:"weekday"`
	// Notify is "always", "issues" (only when the run finds a problem) or
	// "never".
	Notify  string `json:"notify"`
	Enabled bool   `json:"enabled"`
	// Trigger is what starts the task: its schedule (default), a person
	// ("manual"), a panel event or a signed webhook; see triggers.go.
	Trigger string `json:"trigger,omitempty"`
	// Autonomy is what a run may do: "readonly" (default), "confirm"
	// (changes wait in the owner's "waiting for me") or "auto" (L2 changes
	// run, L3 ones wait). A webhook task is at most "confirm".
	Autonomy string `json:"autonomy,omitempty"`
	// MaxTokens stops one run after this many tokens (0: monthly budget only).
	MaxTokens int64 `json:"maxTokens,omitempty"`
	// Knowledge also stores a successful result in the knowledge base.
	Knowledge bool `json:"knowledge,omitempty"`
	// HasWebhook says a webhook secret exists (filled when listed).
	HasWebhook bool `json:"hasWebhook,omitempty"`
	// RunAs is the administrator whose host access the runs use.
	RunAs       string     `json:"runAs,omitempty"`
	LastRunAt   *time.Time `json:"lastRunAt,omitempty"`
	LastStatus  string     `json:"lastStatus,omitempty"`
	LastSummary string     `json:"lastSummary,omitempty"`
	LastReport  string     `json:"lastReportId,omitempty"`
}

const (
	tasksKey     = "tasks"
	maxTasks     = 30
	maxTaskText  = 2000
	maxTaskTitle = 80
)

var (
	ErrTaskInvalid  = errors.New("任务需要名称和要检查的内容")
	ErrTaskNotFound = errors.New("没有这个定时任务")
	ErrTaskLimit    = fmt.Errorf("最多 %d 个定时任务", maxTasks)
)

var taskMu sync.Mutex

func (s *Service) Tasks(ctx context.Context) []Task {
	items := []Task{}
	if s != nil && s.AI != nil {
		_ = s.AI.Setting(ctx, tasksKey, &items)
		secrets := s.webhookSecrets(ctx)
		for index := range items {
			if items[index].Trigger == "" {
				items[index].Trigger = TriggerSchedule
			}
			if items[index].Autonomy == "" {
				items[index].Autonomy = AutonomyReadOnly
			}
			items[index].HasWebhook = items[index].Trigger == TriggerWebhook && secrets[items[index].ID] != ""
		}
	}
	return items
}

func (t Task) normalized() (Task, error) {
	t.Name = clip(strings.TrimSpace(t.Name), maxTaskTitle)
	t.Prompt = clip(strings.TrimSpace(t.Prompt), maxTaskText)
	t.HostID = strings.TrimSpace(t.HostID)
	if t.Name == "" || t.Prompt == "" {
		return t, ErrTaskInvalid
	}
	switch t.Every {
	case "hours":
		if t.EveryHours < 1 || t.EveryHours > 168 {
			t.EveryHours = 6
		}
	case "weekly":
		if t.Weekday < 0 || t.Weekday > 6 {
			t.Weekday = 1
		}
	default:
		t.Every = "daily"
	}
	if t.Hour < 0 || t.Hour > 23 {
		t.Hour = 9
	}
	if t.Minute < 0 || t.Minute > 59 {
		t.Minute = 0
	}
	if t.Notify != "always" && t.Notify != "never" {
		t.Notify = "issues"
	}
	if !validTrigger(t.Trigger) {
		t.Trigger = TriggerSchedule
	}
	if t.Autonomy != AutonomyConfirm && t.Autonomy != AutonomyAuto {
		t.Autonomy = AutonomyReadOnly
	}
	// What a stranger sends must never run changes by itself.
	if t.Trigger == TriggerWebhook && t.Autonomy == AutonomyAuto {
		t.Autonomy = AutonomyConfirm
	}
	if t.MaxTokens < 0 {
		t.MaxTokens = 0
	}
	if t.MaxTokens > 0 && t.MaxTokens < 5000 {
		t.MaxTokens = 5000
	}
	if t.MaxTokens > 5_000_000 {
		t.MaxTokens = 5_000_000
	}
	t.HasWebhook = false
	return t, nil
}

// SaveTasks replaces the list; the run history of tasks that still exist is
// kept, and every task runs as the administrator who saved it.
func (s *Service) SaveTasks(ctx context.Context, items []Task, actorID string) ([]Task, error) {
	if s == nil || s.AI == nil {
		return nil, ErrUnavailable
	}
	if len(items) > maxTasks {
		return nil, ErrTaskLimit
	}
	taskMu.Lock()
	defer taskMu.Unlock()
	previous := map[string]Task{}
	for _, item := range s.Tasks(ctx) {
		previous[item.ID] = item
	}
	out := make([]Task, 0, len(items))
	for _, item := range items {
		item, err := item.normalized()
		if err != nil {
			return nil, err
		}
		if old, ok := previous[item.ID]; ok {
			item.LastRunAt, item.LastStatus, item.LastSummary, item.LastReport = old.LastRunAt, old.LastStatus, old.LastSummary, old.LastReport
		} else {
			item.ID = newTaskID()
		}
		item.RunAs = actorID
		out = append(out, item)
	}
	return out, s.AI.SetSetting(ctx, tasksKey, out)
}

// AddTask adds one task, as the schedule_task tool does from a chat.
func (s *Service) AddTask(ctx context.Context, item Task, actorID string) (Task, error) {
	items := s.Tasks(ctx)
	item.ID = ""
	saved, err := s.SaveTasks(ctx, append(items, item), actorID)
	if err != nil {
		return Task{}, err
	}
	return saved[len(saved)-1], nil
}

func (s *Service) updateTask(ctx context.Context, id string, change func(*Task)) {
	taskMu.Lock()
	defer taskMu.Unlock()
	items := s.Tasks(ctx)
	for index := range items {
		if items[index].ID == id {
			change(&items[index])
		}
	}
	_ = s.AI.SetSetting(ctx, tasksKey, items)
}

const taskSuffix = `

（这是一个定时任务，只能使用只读工具，不做任何修改。用 Markdown 简洁地回答：先给一句话结论，再列出有证据的问题和具体处理办法；没有问题就明确说"一切正常"并结束，不写泛泛的优化或监控建议。最后单独输出一个 json 代码块：{"summary":"一句话结论","issues":true 或 false,"findings":[]}，issues 表示是否发现需要人处理的问题。` + findingsRule + `）`

// RunTask runs one task now and stores its report.
func (s *Service) RunTask(ctx context.Context, id string) (ai.Report, error) {
	if s == nil || s.AI == nil {
		return ai.Report{}, ErrUnavailable
	}
	var task Task
	found := false
	for _, item := range s.Tasks(ctx) {
		if item.ID == id {
			task, found = item, true
		}
	}
	if !found {
		return ai.Report{}, ErrTaskNotFound
	}
	return s.runTask(ctx, task, nil)
}

// runTask runs a task, for its schedule, a person or an event.
func (s *Service) runTask(ctx context.Context, task Task, event *Event) (ai.Report, error) {
	if task.RunAs == "" {
		return ai.Report{}, ErrNoRunAs
	}
	settings := s.Settings(ctx)
	now := time.Now()
	hostID := task.HostID
	if hostID == "" && event != nil {
		hostID = event.HostID
	}
	s.updateTask(ctx, task.ID, func(item *Task) { item.LastRunAt, item.LastStatus = &now, "running" })
	result, err := s.AI.RunTask(ctx, ai.TaskRequest{UserID: task.RunAs, Role: "admin", HostID: hostID, ProviderID: settings.ProviderID, Model: settings.Model, Mode: ai.ModeStandard, ContextType: "ai-automation.task", Prompt: task.Prompt + eventBlock(event) + taskSuffixFor(task.Autonomy), Autonomy: headlessAutonomy(task.Autonomy), MaxTokens: task.MaxTokens})
	report := ai.Report{Kind: "task", Title: task.Name + " · " + now.In(s.location()).Format("2006-01-02 15:04"), HostID: hostID, Tools: result.Tools, Tokens: result.Tokens, ElapsedMS: result.ElapsedMS}
	content, facts := splitFacts(result.Content)
	report.Content, report.Summary = content, facts["summary"]
	report.Findings = findingsFrom(result.Content)
	issues := facts["issues"] == "true"
	if err != nil {
		report.Status, report.Error = "failed", err.Error()
	} else {
		report.Status = "success"
	}
	saved, saveErr := s.AI.SaveReport(ctx, report)
	status := report.Status
	if err == nil && issues {
		status = "issues"
	}
	s.updateTask(ctx, task.ID, func(item *Task) {
		item.LastStatus, item.LastSummary, item.LastReport = status, clip(firstNonEmpty(report.Summary, report.Error), 200), saved.ID
	})
	if saveErr != nil {
		return report, saveErr
	}
	if err == nil && task.Knowledge && s.Knowledge != nil && report.Content != "" {
		if _, kerr := s.Knowledge.Add(task.Name+"："+firstNonEmpty(report.Summary, report.Title), clip(report.Content, 4000), "（AI Agent 任务结果，待验证）"); kerr != nil {
			log.Printf("AI task %q: knowledge: %v", task.Name, kerr)
		}
	}
	if s.Notify != nil && (task.Notify == "always" || task.Notify == "issues" && (issues || err != nil)) {
		level := "info"
		if issues || err != nil {
			level = "warning"
		}
		s.Notify(level, "AI 定时任务 · "+task.Name, briefText(saved), settings.Channels)
	}
	return saved, err
}

// taskDue reports whether a task's slot has come and it has not run in it.
func taskDue(task Task, now time.Time) bool {
	if !task.Enabled || task.RunAs == "" || task.Trigger != "" && task.Trigger != TriggerSchedule {
		return false
	}
	var slot time.Time
	switch task.Every {
	case "hours":
		if task.LastRunAt == nil {
			return true
		}
		return now.Sub(*task.LastRunAt) >= time.Duration(task.EveryHours)*time.Hour-30*time.Second
	case "weekly":
		if int(now.Weekday()) != task.Weekday {
			return false
		}
		fallthrough
	default:
		slot = time.Date(now.Year(), now.Month(), now.Day(), task.Hour, task.Minute, 0, 0, now.Location())
	}
	if now.Before(slot) || now.Sub(slot) > 30*time.Minute {
		return false
	}
	return task.LastRunAt == nil || task.LastRunAt.Before(slot)
}

// runDueTasks runs, one after another, every task whose slot has come.
func (s *Service) runDueTasks(ctx context.Context, now time.Time) {
	for _, task := range s.Tasks(ctx) {
		if !taskDue(task, now.In(s.location())) {
			continue
		}
		runCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		if _, err := s.RunTask(runCtx, task.ID); err != nil {
			log.Printf("AI scheduled task %q failed: %v", task.Name, err)
		}
		cancel()
	}
}

func newTaskID() string {
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	return "task-" + hex.EncodeToString(raw[:])
}

func clip(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit])
}
