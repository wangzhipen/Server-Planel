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

// The weekly report: the last seven days in one message, pushed on a chosen
// weekday — alerts, security, backups, certificates, capacity and failed
// tasks — so the state of the servers is known without opening the panel.

// WeeklySettings: pushed on Weekday (0 Sunday … 6 Saturday) at Hour.
type WeeklySettings struct {
	Enabled  bool     `json:"enabled"`
	Weekday  int      `json:"weekday"`
	Hour     int      `json:"hour"`
	Channels []string `json:"channels"`
}

// SecuritySummary is the security center's state.
type SecuritySummary struct {
	Score   int `json:"score"`
	Open    int `json:"open"`
	Serious int `json:"serious"` // critical and high
}

// BackupSummary counts backup policies and the ones behind schedule.
type BackupSummary struct {
	Policies int      `json:"policies"`
	Behind   []string `json:"behind"` // overdue or never succeeded
	// Unverified names the policies whose newest archive is not verified
	// (BK-02): "on schedule" said nothing about whether it can be restored.
	Unverified []string `json:"unverified"`
}

// WeeklyAlerts counts the alerts first seen in the week.
type WeeklyAlerts struct {
	Total    int      `json:"total"`
	Critical int      `json:"critical"`
	Resolved int      `json:"resolved"`
	TopHosts []string `json:"topHosts"` // "name ×n", the noisiest first
}

// Weekly is the report.
type Weekly struct {
	From         time.Time        `json:"from"`
	To           time.Time        `json:"to"`
	Alerts       *WeeklyAlerts    `json:"alerts,omitempty"`
	Security     *SecuritySummary `json:"security,omitempty"`
	Backups      *BackupSummary   `json:"backups,omitempty"`
	Certificates []string         `json:"certificates"` // expiring within 30 days or failed
	Disks        []string         `json:"disks"`        // full within 30 days
	Grow         []string         `json:"grow"`
	Spare        []string         `json:"spare"`
	FailedTasks  int              `json:"failedTasks"`
	TaskNames    []string         `json:"taskNames"`
	Budgets      []string         `json:"budgets"` // SLOs with under a quarter of the budget left
	Agents       []string         `json:"agents"`
	AI           *Usage           `json:"ai,omitempty"`
	GeneratedAt  time.Time        `json:"generatedAt"`
}

func uniqueLimited(values []string, limit int) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
		if len(out) == limit {
			break
		}
	}
	return out
}

// Weekly builds the report for the seven days up to now.
func (s *Service) Weekly(ctx context.Context) Weekly {
	now := s.now()
	since := now.Add(-7 * 24 * time.Hour)
	out := Weekly{From: since.UTC(), To: now.UTC(), Certificates: []string{}, Disks: []string{}, Grow: []string{}, Spare: []string{}, TaskNames: []string{}, Budgets: []string{}, Agents: []string{}, GeneratedAt: now.UTC()}
	if hub := s.Sources.Hub; hub != nil {
		alerts := &WeeklyAlerts{TopHosts: []string{}}
		perHost := map[string]int{}
		for offset := 0; offset < 2000; offset += 500 {
			events, _, err := hub.List(ctx, alerthub.Filter{TopLevel: true, Limit: 500, Offset: offset})
			if err != nil {
				break
			}
			older := false
			for _, event := range events {
				if event.FirstAt.Before(since) {
					older = true
					continue
				}
				alerts.Total++
				if event.Level == alerthub.Critical {
					alerts.Critical++
				}
				if event.State != alerthub.Firing {
					alerts.Resolved++
				}
				if event.HostID != "" {
					perHost[event.HostID]++
				}
			}
			if len(events) < 500 || older {
				break
			}
		}
		hosts := make([]string, 0, len(perHost))
		for id := range perHost {
			hosts = append(hosts, id)
		}
		sort.Slice(hosts, func(i, j int) bool {
			if perHost[hosts[i]] != perHost[hosts[j]] {
				return perHost[hosts[i]] > perHost[hosts[j]]
			}
			return hosts[i] < hosts[j]
		})
		for index, id := range hosts {
			if index == 3 {
				break
			}
			alerts.TopHosts = append(alerts.TopHosts, fmt.Sprintf("%s ×%d", s.hostName(id), perHost[id]))
		}
		out.Alerts = alerts
	}
	if s.Sources.Security != nil {
		if summary, ok := s.Sources.Security(ctx); ok {
			out.Security = &summary
		}
	}
	if s.Sources.Backups != nil {
		if summary, ok := s.Sources.Backups(ctx); ok {
			summary.Behind = uniqueLimited(summary.Behind, 10)
			out.Backups = &summary
		}
	}
	if s.Sources.Certificates != nil {
		for _, cert := range s.Sources.Certificates(ctx) {
			days := cert.NotAfter.Sub(now).Hours() / 24
			switch {
			case cert.Failed:
				out.Certificates = append(out.Certificates, cert.Domain+"（签发失败）")
			case !cert.NotAfter.IsZero() && days < 0:
				out.Certificates = append(out.Certificates, cert.Domain+"（已过期）")
			case !cert.NotAfter.IsZero() && days < 30:
				out.Certificates = append(out.Certificates, fmt.Sprintf("%s（%.0f 天后到期）", cert.Domain, days))
			}
		}
		out.Certificates = uniqueLimited(out.Certificates, 10)
	}
	if s.Sources.DiskForecasts != nil {
		for hostID, days := range s.Sources.DiskForecasts() {
			if days > 0 && days <= 30 {
				out.Disks = append(out.Disks, fmt.Sprintf("%s（约 %.0f 天）", s.hostName(hostID), days))
			}
		}
		sort.Strings(out.Disks)
	}
	if s.Sources.Capacity != nil {
		grow, spare := s.Sources.Capacity(ctx)
		out.Grow, out.Spare = uniqueLimited(grow, 10), uniqueLimited(spare, 10)
	}
	if s.Sources.FailedTasks != nil {
		tasks := s.Sources.FailedTasks(ctx, since)
		out.FailedTasks = len(tasks)
		names := []string{}
		for _, task := range tasks {
			names = append(names, shortName(task.Name, 40))
		}
		out.TaskNames = uniqueLimited(names, 5)
	}
	if s.Sources.Budgets != nil {
		for _, budget := range s.Sources.Budgets(ctx) {
			if budget.Remaining < 25 {
				out.Budgets = append(out.Budgets, fmt.Sprintf("%s（剩 %.0f%%）", budget.Name, max(budget.Remaining, 0)))
			}
		}
	}
	if s.Sources.OutdatedAgents != nil {
		out.Agents = uniqueLimited(s.Sources.OutdatedAgents(ctx), 10)
	}
	if s.Sources.AIUsage != nil {
		used, budget := s.Sources.AIUsage(ctx)
		out.AI = &Usage{Used: used, Budget: budget}
	}
	return out
}

// Text is the report as a message.
func (w Weekly) Text(location *time.Location) (title, text string) {
	if location == nil {
		location = time.Local
	}
	span := w.From.In(location).Format("01-02") + " – " + w.To.In(location).Format("01-02")
	title = "每周报告 " + span + " / Weekly report"
	lines := []string{}
	section := func(name string, body ...string) {
		lines = append(lines, "", "【"+name+"】")
		lines = append(lines, body...)
	}
	if a := w.Alerts; a != nil {
		body := []string{fmt.Sprintf("新告警 %d 条（严重 %d），已恢复 %d 条", a.Total, a.Critical, a.Resolved)}
		if len(a.TopHosts) > 0 {
			body = append(body, "告警最多："+strings.Join(a.TopHosts, "、"))
		}
		section("告警", body...)
	}
	if sec := w.Security; sec != nil {
		line := fmt.Sprintf("安全评分 %d，待处理问题 %d 个", sec.Score, sec.Open)
		if sec.Serious > 0 {
			line += fmt.Sprintf("，其中高危及以上 %d 个", sec.Serious)
		}
		section("安全", line)
	}
	if b := w.Backups; b != nil {
		line := fmt.Sprintf("备份策略 %d 个，全部按计划完成", b.Policies)
		if b.Policies == 0 {
			line = "还没有备份策略"
		} else if len(b.Behind) > 0 {
			line = fmt.Sprintf("备份策略 %d 个，%d 个超期或从未成功：%s", b.Policies, len(b.Behind), strings.Join(b.Behind, "、"))
		}
		section("备份", line)
	}
	if len(w.Certificates) > 0 {
		section("证书（30 天内）", strings.Join(w.Certificates, "、"))
	}
	capacity := []string{}
	if len(w.Disks) > 0 {
		capacity = append(capacity, "磁盘 30 天内将写满："+strings.Join(w.Disks, "、"))
	}
	if len(w.Grow) > 0 {
		capacity = append(capacity, "建议扩容："+strings.Join(w.Grow, "、"))
	}
	if len(w.Spare) > 0 {
		capacity = append(capacity, "资源富余可缩容："+strings.Join(w.Spare, "、"))
	}
	if len(capacity) > 0 {
		section("容量", capacity...)
	}
	if w.FailedTasks > 0 {
		section("任务", fmt.Sprintf("失败 %d 个：%s", w.FailedTasks, strings.Join(w.TaskNames, "、")))
	}
	if len(w.Budgets) > 0 {
		section("可用率目标", "可故障时间不多："+strings.Join(w.Budgets, "、"))
	}
	if len(w.Agents) > 0 {
		section("Agent", fmt.Sprintf("%d 台主机可以升级：%s", len(w.Agents), strings.Join(w.Agents, "、")))
	}
	if w.AI != nil && w.AI.Used > 0 {
		line := fmt.Sprintf("本月已用 %d tokens", w.AI.Used)
		if w.AI.Budget > 0 {
			line += fmt.Sprintf("（预算的 %d%%）", w.AI.Used*100/w.AI.Budget)
		}
		section("AI 用量", line)
	}
	if len(lines) == 0 {
		lines = append(lines, "", "这一周没有可汇总的数据。")
	}
	return title, strings.TrimLeft(strings.Join(lines, "\n"), "\n")
}

// SendWeekly pushes the report now and returns how many deliveries started.
func (s *Service) SendWeekly(ctx context.Context) (Weekly, int) {
	report := s.Weekly(ctx)
	if s.Notify == nil {
		return report, 0
	}
	settings := s.Settings(ctx)
	title, text := report.Text(s.location())
	if settings.PanelURL != "" {
		text += "\n\n打开面板 / Open: " + settings.PanelURL + "/"
	}
	channels := settings.Weekly.Channels
	if len(channels) == 0 {
		channels = settings.Brief.Channels
	}
	return report, s.Notify("info", title, text, channels)
}

// weeklyDue reports whether the weekly report should go out now.
func weeklyDue(settings Settings, now time.Time, location *time.Location) bool {
	local := now.In(location)
	if !settings.Weekly.Enabled || int(local.Weekday()) != settings.Weekly.Weekday || local.Hour() != settings.Weekly.Hour {
		return false
	}
	last := settings.LastWeeklyAt
	return last == nil || last.In(location).Format("2006-01-02") != local.Format("2006-01-02")
}

func (s *Service) tickWeekly(ctx context.Context) {
	settings := s.Settings(ctx)
	if !weeklyDue(settings, s.now(), s.location()) {
		return
	}
	stamp := s.now().UTC()
	settings.LastWeeklyAt = &stamp
	if s.Store != nil {
		if err := s.Store.SetJSON(ctx, settingsKey, settings); err != nil {
			log.Printf("autopilot: save weekly report time: %v", err)
			return
		}
		s.mu.Lock()
		s.cached = nil
		s.mu.Unlock()
	}
	s.SendWeekly(ctx)
}
