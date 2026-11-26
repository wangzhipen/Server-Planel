// Package aiauto runs the AI without a person in the loop: it analyses an
// alert as soon as it fires and inspects the fleet on a schedule. Every run
// is read-only (the AI engine offers no mutating tool to a headless run),
// costs tokens against the same monthly budget as chat, and is stored as a
// report that can also be sent to notification channels.
package aiauto

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
)

// Settings is stored as the "automation" AI setting.
type Settings struct {
	// Alert analysis.
	AlertAnalysis bool     `json:"alertAnalysis"`
	AlertMinLevel string   `json:"alertMinLevel"` // warning | critical
	AlertSources  []string `json:"alertSources"`  // monitor | probe | security | k8s | cron
	CooldownMin   int      `json:"cooldownMinutes"`
	// Scheduled inspection.
	Inspection bool   `json:"inspection"`
	Schedule   string `json:"schedule"` // daily | weekly
	Hour       int    `json:"hour"`     // local hour, 0-23
	Weekday    int    `json:"weekday"`  // 0 = Sunday, for weekly
	// Shared.
	ProviderID     string   `json:"providerId"`
	Model          string   `json:"model"`
	Channels       []string `json:"channels"`
	NotifyAnalysis bool     `json:"notifyAnalysis"`
	NotifyReport   bool     `json:"notifyInspection"`
	LearnKnowledge bool     `json:"learnKnowledge"`
	// Language is the language of whoever saved these settings: nobody is
	// there to ask when a report is written.
	Language string `json:"language,omitempty"`
	// RunAs is the administrator whose host access the runs use; it is the
	// administrator who last saved these settings.
	RunAs     string     `json:"runAs"`
	RunAsName string     `json:"runAsName,omitempty"`
	LastRunAt *time.Time `json:"lastInspectionAt,omitempty"`
}

func (s Settings) normalized() Settings {
	if s.AlertMinLevel != "critical" {
		s.AlertMinLevel = "warning"
	}
	// The list before K8s and cron alerts existed gains them too; a list
	// the user narrowed stays as it is.
	if len(s.AlertSources) == 0 || strings.Join(s.AlertSources, ",") == "monitor,probe,security" {
		s.AlertSources = []string{"monitor", "probe", "security", "k8s", "cron", "insight"}
	}
	if s.CooldownMin <= 0 {
		s.CooldownMin = 30
	}
	if s.CooldownMin > 24*60 {
		s.CooldownMin = 24 * 60
	}
	if s.Channels == nil {
		s.Channels = []string{}
	}
	if s.RunAs == "" && s.Hour == 0 && !s.Inspection {
		// Never saved yet: suggest a morning slot.
		s.Hour = 8
	}
	if s.Schedule != "weekly" {
		s.Schedule = "daily"
	}
	if s.Hour < 0 || s.Hour > 23 {
		s.Hour = 8
	}
	if s.Weekday < 0 || s.Weekday > 6 {
		s.Weekday = 1
	}
	return s
}

// Alert is one alert as the automation sees it.
type Alert struct {
	Source string // monitor | probe | security
	Key    string // de-duplicates repeats of the same alert
	Level  string // warning | critical | ...
	Title  string
	Text   string
	HostID string
}

type Service struct {
	AI        *ai.Service
	Knowledge *aiops.KnowledgeStore
	// Notify sends a message to the given channels (all subscribed to the
	// AI event when empty) and returns how many deliveries started.
	Notify func(level, title, text string, channels []string) int
	// HostName turns a host ID into a display name for report titles.
	HostName func(string) string
	// Location is the time zone schedules are read in.
	Location *time.Location
	// Seal and Open protect webhook secrets at rest (plain when unset).
	Seal func(string) (string, error)
	Open func(string) (string, error)

	mu      sync.Mutex
	recent  map[string]time.Time
	running int
	busy    bool
}

const settingsKey = "automation"

var (
	ErrUnavailable = errors.New("AI automation is unavailable")
	ErrNoRunAs     = errors.New("请先由管理员保存一次自动化设置")
	ErrBusy        = errors.New("已有一次巡检正在进行")
)

func (s *Service) Settings(ctx context.Context) Settings {
	var settings Settings
	if s != nil && s.AI != nil {
		_ = s.AI.Setting(ctx, settingsKey, &settings)
	}
	return settings.normalized()
}

func (s *Service) SaveSettings(ctx context.Context, settings Settings, actorID, actorName string) (Settings, error) {
	if s == nil || s.AI == nil {
		return Settings{}, ErrUnavailable
	}
	previous := s.Settings(ctx)
	settings = settings.normalized()
	settings.RunAs, settings.RunAsName = actorID, actorName
	settings.LastRunAt = previous.LastRunAt
	return settings, s.AI.SetSetting(ctx, settingsKey, settings)
}

func levelRank(level string) int {
	switch strings.ToLower(level) {
	case "critical", "danger", "high", "down":
		return 2
	case "warning", "medium", "slow":
		return 1
	}
	return 0
}

// OnAlert starts an analysis in the background when the settings ask for
// one. It never blocks or delays the alert itself.
func (s *Service) OnAlert(alert Alert) {
	if s == nil || s.AI == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		settings := s.Settings(ctx)
		if !settings.AlertAnalysis || settings.RunAs == "" || !contains(settings.AlertSources, alert.Source) {
			return
		}
		if levelRank(alert.Level) < levelRank(settings.AlertMinLevel) {
			return
		}
		// A host the AI may not access is not analysed either.
		if alert.HostID != "" && s.AI.HostAIAccess(ctx, alert.HostID) == ai.HostAIOff {
			return
		}
		key := alert.Source + ":" + firstNonEmpty(alert.Key, alert.Title)
		if !s.claim(key, time.Duration(settings.CooldownMin)*time.Minute) {
			return
		}
		if _, err := s.Analyze(ctx, settings, alert); err != nil {
			log.Printf("AI alert analysis failed: %v", err)
		}
	}()
}

// claim allows one analysis per alert key per cooldown and at most two at
// a time, so an alert storm cannot spend the token budget in minutes.
func (s *Service) claim(key string, cooldown time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recent == nil {
		s.recent = map[string]time.Time{}
	}
	now := time.Now()
	for k, at := range s.recent {
		if now.Sub(at) > 24*time.Hour {
			delete(s.recent, k)
		}
	}
	if at, ok := s.recent[key]; ok && now.Sub(at) < cooldown {
		return false
	}
	if s.running >= 2 {
		return false
	}
	s.recent[key] = now
	s.running++
	return true
}

func (s *Service) release() {
	s.mu.Lock()
	if s.running > 0 {
		s.running--
	}
	s.mu.Unlock()
}

const analysisPrompt = `以下告警刚刚触发，请立即做一次只读的故障分析。

告警来源：%s
告警标题：%s
告警内容：
%s

要求：
1. 先用 knowledge_search 查有没有相似的历史案例，再用只读工具（指标、体检、日志、拨测等）收集证据；不要执行任何修改操作。
2. 输出 Markdown，包含：**结论**（一句话，能确定是误报或已恢复就直接说）、**证据**、**原因**、**处理办法**（具体命令或配置项，最多 3 条，需要人工确认的变更要标明）、**是否需要立即人工介入**。只写证据支持的内容，不写泛泛的优化或监控建议。
3. 最后单独输出一个 json 代码块，格式：{"summary":"一句话结论","cause":"最可能的原因","solution":"建议的处理办法"}。` + reportTail

// reportTail keeps a stored report readable: in Chinese, starting with the
// conclusion, and ending on the json block (a model once opened in English
// with its working notes and asked a question after the block).
const reportTail = "\n全文用中文，直接从结论写起，不写「我已经拿到所需信息」这类过程说明；json 代码块是回答的最后一部分，之后不要再写任何内容。"

const inspectionPrompt = `请对面板管理的全部主机做一次例行巡检（只读，不做任何修改）。

按顺序进行：
1. panel_overview 了解全局；对资源异常、告警中或离线的主机用 host_metrics / host_diagnose 深入查看。
2. 如果可用：security_overview 看安全状态，probe_checks 看拨测可用率，backup_status 看备份与恢复演练是否按时成功，agent_versions 看是否有需要升级的 Agent，list_tasks 看最近失败的任务与定时作业；同时检查 30 天内即将到期的主机与 14 天内即将过期的 SSL 证书。
3. 输出 Markdown 巡检报告：**总体结论**（一句话 + 健康评分 0-100）；有问题时再加**需要处理的问题**（表格：主机/问题/证据/怎么处理）。只写工具结果能证明的问题，处理办法要具体；不写"建议定期检查""建议优化"这类没有证据的内容，不列正常的模块，使用率没到告警线、已经结束的历史失败不算问题。全部正常就写"一切正常"并结束。
4. 最后单独输出一个 json 代码块：{"summary":"一句话总体结论","score":0-100,"findings":[]}。` + findingsRule + reportTail

// lastInspectionHint keeps a known problem from being reported as new every
// time.
func (s *Service) lastInspectionHint(ctx context.Context) string {
	reports, err := s.AI.Reports(ctx, "inspection", 1)
	if err != nil || len(reports) == 0 || reports[0].Summary == "" {
		return ""
	}
	return "\n\n上次巡检（" + reports[0].CreatedAt.In(s.location()).Format("01-02 15:04") + "）的结论：" + reports[0].Summary + "\n本次只报告新出现或变严重的问题；上次已有且没有变化的问题合并成一行\"仍未处理：…\"。"
}

// feedbackHint tells the model how the administrator judged earlier
// analyses of the same alert.
func feedbackHint(reports []ai.Report) string {
	if len(reports) == 0 {
		return ""
	}
	lines := []string{"\n\n管理员对同一告警以前的分析的评价（请参考，避免重复错误的结论）："}
	for _, report := range reports {
		verdict := "有用"
		if report.Feedback == "wrong" {
			verdict = "不准确"
		}
		line := fmt.Sprintf("- %s 的分析（结论：%s）被标记为%s", report.CreatedAt.Format("01-02 15:04"), firstNonEmpty(report.Summary, "无"), verdict)
		if report.FeedbackNote != "" {
			line += "，说明：" + report.FeedbackNote
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// Analyze runs one alert analysis and stores its report.
func (s *Service) Analyze(ctx context.Context, settings Settings, alert Alert) (ai.Report, error) {
	defer s.release()
	source := map[string]string{"monitor": "监控告警", "probe": "拨测", "security": "安全中心"}[alert.Source]
	prompt := fmt.Sprintf(analysisPrompt, firstNonEmpty(source, alert.Source), alert.Title, alert.Text) + feedbackHint(s.AI.FeedbackFor(ctx, alert.Title)) + ai.ReportLanguageRule(settings.Language)
	result, err := s.AI.RunTask(ctx, ai.TaskRequest{UserID: settings.RunAs, Role: "admin", HostID: alert.HostID, ProviderID: settings.ProviderID, Model: settings.Model, ContextType: "ai-automation.incident", Prompt: prompt})
	report := ai.Report{Kind: "incident", Title: alert.Title, HostID: alert.HostID, Source: alert.Source, Tools: result.Tools, Tokens: result.Tokens, ElapsedMS: result.ElapsedMS}
	content, facts := splitFacts(result.Content)
	report.Content = content
	report.Summary = facts["summary"]
	if err != nil {
		report.Status, report.Error = "failed", err.Error()
	} else {
		report.Status = "success"
	}
	saved, saveErr := s.AI.SaveReport(ctx, report)
	if saveErr != nil {
		return report, saveErr
	}
	if err != nil {
		return saved, err
	}
	if settings.LearnKnowledge && s.Knowledge != nil && facts["cause"] != "" && facts["solution"] != "" {
		problem := alert.Title
		if facts["summary"] != "" {
			problem += "：" + facts["summary"]
		}
		_, _ = s.Knowledge.Add(problem, "（AI 告警分析，待验证）"+facts["solution"], facts["cause"])
	}
	if settings.NotifyAnalysis && s.Notify != nil {
		s.Notify("info", "AI 故障分析 · "+alert.Title, briefText(saved), settings.Channels)
	}
	return saved, nil
}

// RunInspection runs one fleet inspection now.
func (s *Service) RunInspection(ctx context.Context, manual bool) (ai.Report, error) {
	if s == nil || s.AI == nil {
		return ai.Report{}, ErrUnavailable
	}
	settings := s.Settings(ctx)
	if settings.RunAs == "" {
		return ai.Report{}, ErrNoRunAs
	}
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return ai.Report{}, ErrBusy
	}
	s.busy = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()
	now := time.Now()
	settings.LastRunAt = &now
	_ = s.AI.SetSetting(ctx, settingsKey, settings)
	result, err := s.AI.RunTask(ctx, ai.TaskRequest{UserID: settings.RunAs, Role: "admin", ProviderID: settings.ProviderID, Model: settings.Model, Mode: ai.ModeStandard, ContextType: "ai-automation.inspection", Prompt: inspectionPrompt + s.lastInspectionHint(ctx) + ai.ReportLanguageRule(settings.Language)})
	title := "AI 例行巡检"
	if manual {
		title = "AI 巡检（手动）"
	}
	report := ai.Report{Kind: "inspection", Title: title + " · " + now.In(s.location()).Format("2006-01-02 15:04"), Tools: result.Tools, Tokens: result.Tokens, ElapsedMS: result.ElapsedMS}
	content, facts := splitFacts(result.Content)
	report.Content, report.Summary = content, facts["summary"]
	report.Findings = findingsFrom(result.Content)
	if score := facts["score"]; score != "" && !strings.Contains(report.Summary, score) {
		if ai.ReportLanguageRule(settings.Language) != "" {
			report.Summary = strings.TrimSpace(report.Summary + " (health score " + score + ")")
		} else {
			report.Summary = strings.TrimSpace(report.Summary + "（健康评分 " + score + "）")
		}
	}
	if err != nil {
		report.Status, report.Error = "failed", err.Error()
	} else {
		report.Status = "success"
	}
	saved, saveErr := s.AI.SaveReport(ctx, report)
	if saveErr != nil {
		return report, saveErr
	}
	if err == nil && settings.NotifyReport && s.Notify != nil {
		s.Notify("info", saved.Title, briefText(saved), settings.Channels)
	}
	return saved, err
}

func (s *Service) location() *time.Location {
	if s.Location != nil {
		return s.Location
	}
	return time.Local
}

// Start checks the inspection schedule and the scheduled tasks every minute.
func (s *Service) Start(ctx context.Context) {
	if s == nil || s.AI == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.runDueTasks(ctx, now)
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				settings := s.Settings(ctx)
				if !settings.Inspection || settings.RunAs == "" || !due(settings, now.In(s.location())) {
					continue
				}
				runCtx, cancel := context.WithTimeout(ctx, 20*time.Minute)
				if _, err := s.RunInspection(runCtx, false); err != nil && !errors.Is(err, ErrBusy) {
					log.Printf("AI scheduled inspection failed: %v", err)
				}
				cancel()
			}
		}
	}()
}

// due reports whether the scheduled slot is now and has not run yet.
func due(settings Settings, now time.Time) bool {
	if now.Hour() != settings.Hour || settings.Schedule == "weekly" && int(now.Weekday()) != settings.Weekday {
		return false
	}
	if settings.LastRunAt == nil {
		return true
	}
	last := settings.LastRunAt.In(now.Location())
	slot := time.Date(now.Year(), now.Month(), now.Day(), settings.Hour, 0, 0, 0, now.Location())
	return last.Before(slot)
}

// factsBlock is the json block the prompts ask for at the end. Models
// sometimes add a sentence after it, so the last block counts wherever it is.
var factsBlock = regexp.MustCompile("(?s)```json\\s*(\\{.*?\\})\\s*```")

// lastFacts is the submatch index of the last json block in content, or nil.
func lastFacts(content string) []int {
	all := factsBlock.FindAllStringSubmatchIndex(content, -1)
	if len(all) == 0 {
		return nil
	}
	return all[len(all)-1]
}

// splitFacts removes the json block the prompts ask for and returns its
// fields as text. A line the model wrote after the block is dropped: it is
// usually an offer to help, which a stored report cannot take up.
func splitFacts(content string) (string, map[string]string) {
	facts := map[string]string{}
	content = strings.TrimSpace(content)
	match := lastFacts(content)
	if match == nil {
		return content, facts
	}
	var raw map[string]any
	if json.Unmarshal([]byte(content[match[2]:match[3]]), &raw) == nil {
		for key, value := range raw {
			switch typed := value.(type) {
			case string:
				facts[key] = strings.TrimSpace(typed)
			case float64:
				facts[key] = fmt.Sprintf("%.0f", typed)
			case bool:
				facts[key] = fmt.Sprintf("%t", typed)
			}
		}
	}
	return strings.TrimSpace(content[:match[0]]), facts
}

func briefText(report ai.Report) string {
	text := report.Summary
	if text == "" {
		text = report.Content
	}
	runes := []rune(text)
	if len(runes) > 1500 {
		text = string(runes[:1500]) + "…"
	}
	return text + "\n\n完整报告：面板 → AI 助手 → 自动化"
}

func contains(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
