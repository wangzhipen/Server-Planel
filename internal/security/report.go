package security

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// SecurityReport summarises a period: what was found, what was handled and
// what is still open. The report page and the weekly notification use it.
type SecurityReport struct {
	From          string         `json:"from"`
	To            string         `json:"to"`
	Days          int            `json:"days"`
	Score         int            `json:"score"`
	Open          int            `json:"open"`
	OpenSeverity  map[string]int `json:"openSeverity"`
	New           int            `json:"new"`
	NewSeverity   map[string]int `json:"newSeverity"`
	NewCategories map[string]int `json:"newCategories"`
	Resolved      int            `json:"resolved"`
	Ignored       int            `json:"ignored"`
	Hosts         []ReportHost   `json:"hosts"`
	TopRules      []ReportRule   `json:"topRules"`
	TopOpen       []Event        `json:"topOpen"` // critical and high events still open
	TopSources    []SourceCount  `json:"topSources"`
	Scans         int            `json:"scans"`
	ScansFailed   int            `json:"scansFailed"`
}

type ReportHost struct {
	HostID string `json:"hostId"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Score  *int   `json:"score"`
	Open   int    `json:"open"`
	New    int    `json:"new"`
}

type ReportRule struct {
	Rule     string `json:"rule"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
	Count    int    `json:"count"`
}

// BuildReport covers the last days (1–90).
func (s *Service) BuildReport(ctx context.Context, days int) (SecurityReport, error) {
	if days < 1 || days > 90 {
		return SecurityReport{}, ErrInvalid
	}
	now := s.now()
	since := now.Add(-time.Duration(days) * 24 * time.Hour)
	report := SecurityReport{From: since.Format(time.RFC3339), To: now.Format(time.RFC3339), Days: days,
		OpenSeverity: map[string]int{}, NewSeverity: map[string]int{}, NewCategories: map[string]int{},
		Hosts: []ReportHost{}, TopRules: []ReportRule{}, TopOpen: []Event{}, TopSources: []SourceCount{}}
	overview, err := s.Overview(ctx)
	if err != nil {
		return SecurityReport{}, err
	}
	report.Score, report.Open, report.OpenSeverity = overview.Score, overview.Open, overview.Severity
	hosts := map[string]*ReportHost{}
	for _, posture := range overview.Postures {
		hosts[posture.HostID] = &ReportHost{HostID: posture.HostID, Name: posture.Name, State: posture.State, Score: posture.Score, Open: posture.Open}
	}
	events, err := s.Store.Since(ctx, since)
	if err != nil {
		return SecurityReport{}, err
	}
	rules := map[string]*ReportRule{}
	sources := map[string]int{}
	for _, event := range events {
		if event.Status == Resolved && event.ResolvedAt != nil && event.ResolvedAt.After(since) {
			report.Resolved++
		}
		if event.Status == Ignored && event.ResolvedAt != nil && event.ResolvedAt.After(since) {
			report.Ignored++
		}
		if event.FirstSeen.Before(since) {
			continue
		}
		report.New++
		report.NewSeverity[string(event.Severity)]++
		report.NewCategories[event.Category]++
		if host := hosts[event.HostID]; host != nil {
			host.New++
		}
		// Grouped by what the problem is called: one rule per hardening item
		// or advisory would list the same problem many times.
		title := reportRuleTitle(event)
		rule := rules[title]
		if rule == nil {
			rule = &ReportRule{Rule: event.Rule, Title: title, Severity: string(event.Severity)}
			rules[title] = rule
		}
		rule.Count++
		if event.Severity.rank() > Severity(rule.Severity).rank() {
			rule.Severity = string(event.Severity)
		}
		if event.SourceIP != "" {
			sources[event.SourceIP] += event.Count
		}
	}
	for _, posture := range overview.Postures {
		report.Hosts = append(report.Hosts, *hosts[posture.HostID])
	}
	for _, rule := range rules {
		report.TopRules = append(report.TopRules, *rule)
	}
	sort.Slice(report.TopRules, func(i, j int) bool {
		if report.TopRules[i].Count != report.TopRules[j].Count {
			return report.TopRules[i].Count > report.TopRules[j].Count
		}
		return report.TopRules[i].Rule < report.TopRules[j].Rule
	})
	if len(report.TopRules) > 10 {
		report.TopRules = report.TopRules[:10]
	}
	for ip, count := range sources {
		report.TopSources = append(report.TopSources, SourceCount{IP: ip, Count: count})
	}
	sort.Slice(report.TopSources, func(i, j int) bool {
		if report.TopSources[i].Count != report.TopSources[j].Count {
			return report.TopSources[i].Count > report.TopSources[j].Count
		}
		return report.TopSources[i].IP < report.TopSources[j].IP
	})
	if len(report.TopSources) > 10 {
		report.TopSources = report.TopSources[:10]
	}
	open, err := s.Store.OpenEvents(ctx)
	if err != nil {
		return SecurityReport{}, err
	}
	for _, event := range open {
		if event.Severity.rank() >= High.rank() {
			report.TopOpen = append(report.TopOpen, event)
		}
	}
	sort.SliceStable(report.TopOpen, func(i, j int) bool { return report.TopOpen[i].Severity.rank() > report.TopOpen[j].Severity.rank() })
	if len(report.TopOpen) > 20 {
		report.TopOpen = report.TopOpen[:20]
	}
	jobs, err := s.Store.Jobs(ctx, "", false, 100)
	if err == nil {
		for _, job := range jobs {
			if job.StartedAt.Before(since) || strings.HasPrefix(job.Tool, "install-") || job.Tool == agentUpgradeTool {
				continue
			}
			report.Scans++
			if job.Status == "failed" {
				report.ScansFailed++
			}
		}
	}
	return report, nil
}

// reportRuleTitle names a rule by one of its events, without the varying
// part after the colon (file path, address, package list).
func reportRuleTitle(event Event) string {
	if event.Rule == "vuln.advisory" {
		return "安全公告待修复"
	}
	title := event.Title
	// "SSH：允许密码登录" keeps its detail; a short prefix names nothing.
	if index := strings.Index(title, "："); index > 0 && len([]rune(title[:index])) >= 5 {
		title = title[:index]
	}
	return clip(title, 60)
}

// reportText is the weekly notification.
func reportText(report SecurityReport, hostName func(string) string) string {
	label := map[string]string{"critical": "严重", "high": "高危", "medium": "中危", "low": "低危", "info": "提示"}
	counts := func(values map[string]int) string {
		parts := []string{}
		for _, key := range []string{"critical", "high", "medium", "low", "info"} {
			if values[key] > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", label[key], values[key]))
			}
		}
		if len(parts) == 0 {
			return "无"
		}
		return strings.Join(parts, "、")
	}
	lines := []string{
		fmt.Sprintf("安全评分 %d / 100（以最弱的主机为主）", report.Score),
		fmt.Sprintf("近 %d 天新发现 %d 个事件（%s），处理 %d 个，忽略 %d 个", report.Days, report.New, counts(report.NewSeverity), report.Resolved, report.Ignored),
		fmt.Sprintf("当前待处理 %d 个（%s）", report.Open, counts(report.OpenSeverity)),
		fmt.Sprintf("检查任务 %d 次，失败 %d 次", report.Scans, report.ScansFailed),
	}
	for _, host := range report.Hosts {
		score := "未检测"
		if host.Score != nil {
			score = fmt.Sprintf("%d 分", *host.Score)
		}
		lines = append(lines, fmt.Sprintf("· %s：%s，待处理 %d，本期新增 %d", firstNonEmpty(host.Name, hostName(host.HostID)), score, host.Open, host.New))
	}
	if len(report.TopOpen) > 0 {
		lines = append(lines, "需要优先处理：")
		for index, event := range report.TopOpen {
			if index >= 5 {
				lines = append(lines, fmt.Sprintf("……另有 %d 个，请到安全中心查看", len(report.TopOpen)-5))
				break
			}
			where := "面板"
			if event.HostID != "" {
				where = hostName(event.HostID)
			}
			lines = append(lines, fmt.Sprintf("· [%s] %s（%s）", label[string(event.Severity)], clip(event.Title, 80), where))
		}
	}
	return strings.Join(lines, "\n")
}

const reportWeekKey = "report.lastWeek"

// sendWeeklyReport pushes last week's report on Monday morning, once a week.
func (s *Service) sendWeeklyReport(ctx context.Context, settings Settings, local time.Time) {
	if !settings.WeeklyReport || s.Notify == nil || local.Weekday() != time.Monday || local.Hour() != 9 {
		return
	}
	year, week := local.ISOWeek()
	current := fmt.Sprintf("%d-W%02d", year, week)
	var last string
	_ = s.Store.Setting(ctx, reportWeekKey, &last)
	if last == current {
		return
	}
	if err := s.Store.SaveSetting(ctx, reportWeekKey, current); err != nil {
		return
	}
	report, err := s.BuildReport(ctx, 7)
	if err != nil {
		return
	}
	s.Notify("info", "weekly-report", "", "安全中心周报 / Weekly security report", reportText(report, func(id string) string { return s.hostName(ctx, id) }))
}
