package autopilot

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
)

// Sources are where the brief looks; every one is optional.
type Sources struct {
	Hub *alerthub.Hub
	// DiskForecasts: host ID → days until its disk is full (growing ones).
	DiskForecasts func() map[string]float64
	// Certificates expiring or failed: domain, host, expiry, state.
	Certificates func(ctx context.Context) []Certificate
	// FailedTasks finished since the time given.
	FailedTasks func(ctx context.Context, since time.Time) []FailedTask
	// OutdatedAgents names the online hosts whose Agent is behind.
	OutdatedAgents func(ctx context.Context) []string
	// Inspection is the newest AI inspection since the time given (its
	// one-line verdict), if any.
	Inspection func(ctx context.Context, since time.Time) string
	// PendingKnowledge counts what the AI learned that nobody checked yet.
	PendingKnowledge func() int
	// Budgets are the probes with an SLO whose error budget is mostly gone.
	Budgets func(ctx context.Context) []Budget
	// Capacity names the hosts that need more room and the ones with much
	// more than they use, over the last 30 days.
	Capacity func(ctx context.Context) (grow, spare []string)
	// AIUsage is this month's tokens and the monthly budget (0: none).
	AIUsage  func(ctx context.Context) (used, budget int64)
	HostName func(hostID string) string
	// Security and Backups feed the weekly report; ok is false when the
	// state could not be read.
	Security func(ctx context.Context) (SecuritySummary, bool)
	Backups  func(ctx context.Context) (BackupSummary, bool)
	// Availability averages the enabled probe checks (overview metrics).
	Availability func(ctx context.Context) (Availability, bool)
}

// Budget is a probe's SLO error budget: Remaining is the percent left.
type Budget struct {
	Name      string
	Target    float64
	Remaining float64
}

// Usage is this month's AI tokens against the budget.
type Usage struct {
	Used   int64 `json:"used"`
	Budget int64 `json:"budget"`
}

type Certificate struct {
	Domain   string
	HostID   string
	NotAfter time.Time
	Failed   bool
}

type FailedTask struct {
	ID, Name, Error string
	At              time.Time
}

// Item is one thing worth a look. Kind tells the page where it leads
// (alert, disk, cert, task, agent).
type Item struct {
	Kind    string `json:"kind"`
	Level   string `json:"level"` // critical | warning | info
	Title   string `json:"title"`
	Detail  string `json:"detail,omitempty"`
	HostID  string `json:"hostId,omitempty"`
	EventID string `json:"eventId,omitempty"`
}

// Brief is the panel's state in a few lines.
type Brief struct {
	// Score is 0-100; State is calm, attention or trouble (something
	// critical is firing).
	Score int    `json:"score"`
	State string `json:"state"`
	// Items, most pressing first.
	Items []Item `json:"items"`
	// Overnight is what happened without the user in the last day: alerts
	// held for quiet hours, fixes the panel ran, the AI inspection.
	Overnight   []string  `json:"overnight"`
	Firing      int       `json:"firing"`
	GeneratedAt time.Time `json:"generatedAt"`
	// AI is this month's AI use, when it is known.
	AI *Usage `json:"ai,omitempty"`
}

func (s *Service) hostName(id string) string {
	if s.Sources.HostName != nil {
		if name := s.Sources.HostName(id); name != "" {
			return name
		}
		// The source knows every current host, so an unknown ID is one since removed.
		if rest, ok := strings.CutPrefix(id, "host-"); ok && len(rest) >= 8 {
			return "已删除的主机 " + rest[:8]
		}
	}
	return id
}

// shortName keeps a name to limit runes, marking a cut with an ellipsis:
// a command run as a task can be a whole script.
func shortName(name string, limit int) string {
	name = strings.Join(strings.Fields(name), " ")
	runes := []rune(name)
	if len(runes) <= limit {
		return name
	}
	return strings.TrimSpace(string(runes[:limit])) + "…"
}

func rank(level string) int {
	switch level {
	case "critical":
		return 3
	case "warning":
		return 2
	}
	return 1
}

// Brief works the brief out now.
func (s *Service) Brief(ctx context.Context) Brief {
	now := s.now()
	day := now.Add(-24 * time.Hour)
	out := Brief{Score: 100, State: "calm", Items: []Item{}, Overnight: []string{}, GeneratedAt: now.UTC()}
	penalty := func(points, limit int, used *int) {
		take := min(points, limit-*used)
		if take > 0 {
			out.Score -= take
			*used += take
		}
	}
	var alertPoints, warnPoints, diskPoints, certPoints, taskPoints, agentPoints int

	if hub := s.Sources.Hub; hub != nil {
		firing, _, _ := hub.List(ctx, alerthub.Filter{State: alerthub.Firing, TopLevel: true, Limit: 200})
		for _, event := range firing {
			if event.Silenced != "" {
				continue
			}
			out.Firing++
			detail := ""
			// Some alerts (a Kubernetes cluster's) carry an ID that is not a
			// host's; an unresolved ID means nothing to a reader, so leave it out.
			if name := s.hostName(event.HostID); event.HostID != "" && name != event.HostID {
				detail = name
			}
			if event.Remediation != nil && (event.Remediation.Status == "running" || event.Remediation.Status == "verifying") {
				detail = strings.TrimPrefix(detail+" · 正在处置", " · ")
			}
			out.Items = append(out.Items, Item{Kind: "alert", Level: event.Level, Title: event.Title, Detail: detail, HostID: event.HostID, EventID: event.ID})
			if event.Level == alerthub.Critical {
				out.State = "trouble"
				penalty(15, 45, &alertPoints)
			} else {
				penalty(5, 20, &warnPoints)
			}
		}
		recent, _, _ := hub.List(ctx, alerthub.Filter{Limit: 500})
		quiet, fixes := 0, []string{}
		for _, event := range recent {
			if event.FirstAt.Before(day) {
				continue
			}
			if event.Suppressed == "quiet" {
				quiet++
			}
			if fix := event.Remediation; fix != nil && fix.StartedAt.After(day) {
				outcome := map[string]string{"verified": "告警已恢复", "unresolved": "告警未恢复", "failed": "执行失败已回滚", "running": "执行中", "verifying": "确认中", "cancelled": "已取消"}[fix.Status]
				who := "手动处置"
				if fix.Auto {
					who = "自动处置"
				}
				fixes = append(fixes, fmt.Sprintf("%s「%s」（%s）：%s", who, fix.RunbookName, s.hostName(fix.HostID), outcome))
			}
		}
		if quiet > 0 {
			out.Overnight = append(out.Overnight, fmt.Sprintf("免打扰时段有 %d 条非严重告警没有打扰你，仍未恢复的已列在上面", quiet))
		}
		out.Overnight = append(out.Overnight, fixes...)
	}
	if s.Sources.DiskForecasts != nil {
		for hostID, days := range s.Sources.DiskForecasts() {
			if days <= 0 || days > 14 {
				continue
			}
			level := "warning"
			if days <= 3 {
				level = "critical"
			}
			out.Items = append(out.Items, Item{Kind: "disk", Level: level, Title: fmt.Sprintf("%s 磁盘约 %.0f 天后写满", s.hostName(hostID), days), Detail: "可以用内置预案「磁盘空间清理」释放空间", HostID: hostID})
			if days <= 7 {
				penalty(10, 20, &diskPoints)
			} else {
				penalty(5, 20, &diskPoints)
			}
		}
	}
	if s.Sources.Certificates != nil {
		for _, cert := range s.Sources.Certificates(ctx) {
			days := cert.NotAfter.Sub(now).Hours() / 24
			switch {
			case cert.Failed:
				out.Items = append(out.Items, Item{Kind: "cert", Level: "warning", Title: cert.Domain + " 证书签发失败", HostID: cert.HostID})
				penalty(10, 20, &certPoints)
			case !cert.NotAfter.IsZero() && days < 14:
				level := "warning"
				if days < 3 {
					level = "critical"
				}
				title := fmt.Sprintf("%s 证书 %.0f 天后到期", cert.Domain, days)
				if days < 0 {
					title, level = cert.Domain+" 证书已过期", "critical"
				}
				out.Items = append(out.Items, Item{Kind: "cert", Level: level, Title: title, HostID: cert.HostID})
				if days < 7 {
					penalty(10, 20, &certPoints)
				} else {
					penalty(5, 20, &certPoints)
				}
			}
		}
	}
	if s.Sources.FailedTasks != nil {
		for _, task := range s.Sources.FailedTasks(ctx, day) {
			out.Items = append(out.Items, Item{Kind: "task", Level: "warning", Title: "任务失败：" + task.Name, Detail: task.Error})
			penalty(3, 15, &taskPoints)
		}
	}
	if s.Sources.OutdatedAgents != nil {
		if names := s.Sources.OutdatedAgents(ctx); len(names) > 0 {
			out.Items = append(out.Items, Item{Kind: "agent", Level: "info", Title: fmt.Sprintf("%d 台主机的 Agent 可以升级", len(names)), Detail: strings.Join(names, "、")})
			penalty(2*len(names), 6, &agentPoints)
		}
	}
	if s.Sources.Inspection != nil {
		if verdict := s.Sources.Inspection(ctx, day); verdict != "" {
			out.Overnight = append(out.Overnight, "AI 巡检："+verdict)
		}
	}
	if s.Sources.Budgets != nil {
		for _, budget := range s.Sources.Budgets(ctx) {
			switch {
			case budget.Remaining <= 0:
				out.Items = append(out.Items, Item{Kind: "slo", Level: "warning", Title: fmt.Sprintf("%s 未达成 %.2f%% 的可用率目标", budget.Name, budget.Target), Detail: "30 天内可故障时间已用完，变更前先想想"})
			case budget.Remaining < 25:
				out.Items = append(out.Items, Item{Kind: "slo", Level: "info", Title: fmt.Sprintf("%s 可故障时间只剩 %.0f%%", budget.Name, budget.Remaining), Detail: fmt.Sprintf("目标 %.2f%%", budget.Target)})
			}
		}
	}
	if s.Sources.Capacity != nil {
		grow, spare := s.Sources.Capacity(ctx)
		if len(grow) > 0 {
			out.Items = append(out.Items, Item{Kind: "capacity", Level: "info", Title: fmt.Sprintf("%d 台主机资源吃紧，建议扩容", len(grow)), Detail: strings.Join(grow, "、")})
		}
		// The first brief of the month carries the monthly capacity review.
		if now.In(s.location()).Day() == 1 && len(grow)+len(spare) > 0 {
			line := "容量月报："
			if len(grow) > 0 {
				line += "建议扩容 " + strings.Join(grow, "、")
			}
			if len(spare) > 0 {
				if len(grow) > 0 {
					line += "；"
				}
				line += "资源富余可缩容 " + strings.Join(spare, "、")
			}
			out.Overnight = append(out.Overnight, line)
		}
	}
	if s.Sources.PendingKnowledge != nil {
		if count := s.Sources.PendingKnowledge(); count > 0 {
			out.Items = append(out.Items, Item{Kind: "knowledge", Level: "info", Title: fmt.Sprintf("%d 条 AI 总结的经验等你确认", count), Detail: "确认后，相似告警会优先采用这些经验"})
		}
	}
	if s.Sources.AIUsage != nil {
		used, budget := s.Sources.AIUsage(ctx)
		out.AI = &Usage{Used: used, Budget: budget}
		if budget > 0 && used*100 >= budget*80 {
			level := "warning"
			if used >= budget {
				level = "critical"
			}
			out.Items = append(out.Items, Item{Kind: "ai", Level: level, Title: fmt.Sprintf("AI 本月用量已到预算的 %d%%", used*100/budget), Detail: "用完后 AI 分析会暂停，直到下个月或调高预算"})
		}
	}
	sort.SliceStable(out.Items, func(i, j int) bool { return rank(out.Items[i].Level) > rank(out.Items[j].Level) })
	out.Score = max(out.Score, 0)
	if out.State != "trouble" && len(out.Items) > 0 && (out.Score < 90 || rank(out.Items[0].Level) >= 2) {
		out.State = "attention"
	}
	return out
}

// Text is the brief as a message.
func (b Brief) Text() (title, text string) {
	state := map[string]string{"calm": "一切正常", "attention": "需要关注", "trouble": "有严重问题"}[b.State]
	title = fmt.Sprintf("每日简报 · 健康分 %d（%s）/ Daily brief · %d", b.Score, state, b.Score)
	lines := []string{}
	if len(b.Items) == 0 {
		lines = append(lines, "今天没有需要处理的事。")
	} else {
		lines = append(lines, "今天要注意：")
		for index, item := range b.Items {
			if index == 5 {
				lines = append(lines, fmt.Sprintf("… 另有 %d 项，详见面板首页", len(b.Items)-5))
				break
			}
			line := fmt.Sprintf("%d. %s", index+1, item.Title)
			if item.Detail != "" && item.Kind != "task" {
				line += "（" + item.Detail + "）"
			}
			lines = append(lines, line)
		}
	}
	if len(b.Overnight) > 0 {
		lines = append(lines, "", "过去 24 小时：")
		for _, line := range b.Overnight {
			lines = append(lines, "• "+line)
		}
	}
	return title, strings.Join(lines, "\n")
}

// SendBrief pushes the brief now and returns how many deliveries started.
func (s *Service) SendBrief(ctx context.Context) (Brief, int) {
	brief := s.Brief(ctx)
	if s.Notify == nil {
		return brief, 0
	}
	title, text := brief.Text()
	if base := s.Settings(ctx).PanelURL; base != "" {
		text += "\n\n打开面板 / Open: " + base + "/"
	}
	level := "info"
	if brief.State == "trouble" {
		level = "warning"
	}
	return brief, s.Notify(level, title, text, s.Settings(ctx).Brief.Channels)
}

// Start pushes the brief once a day at the configured hour.
func (s *Service) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			s.tick(ctx)
		}
	}()
}

func (s *Service) tick(ctx context.Context) {
	s.tickScore(ctx)
	s.tickWeekly(ctx)
	settings := s.Settings(ctx)
	now := s.now().In(s.location())
	if !settings.Brief.Enabled || now.Hour() != settings.Brief.Hour {
		return
	}
	if last := settings.LastBriefAt; last != nil && last.In(s.location()).Format("2006-01-02") == now.Format("2006-01-02") {
		return
	}
	stamp := now.UTC()
	settings.LastBriefAt = &stamp
	if s.Store != nil {
		if err := s.Store.SetJSON(ctx, settingsKey, settings); err != nil {
			log.Printf("autopilot: save brief time: %v", err)
			return
		}
		s.mu.Lock()
		s.cached = nil
		s.mu.Unlock()
	}
	s.SendBrief(ctx)
}
