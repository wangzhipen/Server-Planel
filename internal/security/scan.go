package security

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Server security scan: every check in one run, with a per-step result and
// the host's open findings afterwards. Optional components run only when
// they are installed; a failed step does not stop the others.

type ScanStep struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // done | failed | skipped
	Summary string `json:"summary,omitempty"`
	Error   string `json:"error,omitempty"`
	Seconds int    `json:"seconds"`
}

type ScanReport struct {
	StartedAt  string         `json:"startedAt"`
	FinishedAt string         `json:"finishedAt"`
	Steps      []ScanStep     `json:"steps"`
	Open       int            `json:"open"`
	Severity   map[string]int `json:"severity"`
	Categories map[string]int `json:"categories"`
	Score      int            `json:"score"`
}

// FullScan runs every check on one host.
func (s *Service) FullScan(ctx context.Context, hostID, by string) (ScanReport, error) {
	report := ScanReport{StartedAt: s.now().Format(time.RFC3339), Steps: []ScanStep{}, Severity: map[string]int{}, Categories: map[string]int{}}
	step := func(name string, run func() (string, error)) {
		if ctx.Err() != nil {
			report.Steps = append(report.Steps, ScanStep{Name: name, Status: "skipped", Summary: "已取消"})
			return
		}
		started := time.Now()
		summary, err := run()
		result := ScanStep{Name: name, Status: "done", Summary: summary, Seconds: int(time.Since(started).Seconds())}
		if err != nil {
			result.Status, result.Error = "failed", clip(err.Error(), 300)
		}
		if err == nil && strings.HasPrefix(summary, "skip:") {
			result.Status, result.Summary = "skipped", strings.TrimPrefix(summary, "skip:")
		}
		report.Steps = append(report.Steps, result)
	}
	tools, toolErr := s.ToolStatus(ctx, hostID, true)
	if toolErr != nil {
		return report, toolErr
	}
	step("SSH 与登录安全", func() (string, error) {
		result, err := s.CollectSSH(ctx, hostID)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("风险配置 %d 项 · 失败登录来源 %d 个", len(result.Findings), len(result.Failures)), nil
	})
	step("防火墙与端口暴露", func() (string, error) {
		result, err := s.CollectFirewall(ctx, hostID)
		if err != nil {
			return "", err
		}
		return firewallSummary(result), nil
	})
	step("系统加固", func() (string, error) {
		result, err := s.CheckHardening(ctx, hostID)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("通过 %d 项 · 未满足 %d 项", result.Passed, result.Failed), nil
	})
	step("文件完整性与进程", func() (string, error) {
		result, err := s.CollectIntegrity(ctx, hostID)
		if err != nil {
			return "", err
		}
		return integritySummary(result), nil
	})
	step("网站访问日志入侵检测", func() (string, error) {
		return s.scanSiteLogs(ctx, hostID)
	})
	waitScan := func(tool, scope string, timeout time.Duration) (string, error) {
		job, err := s.StartScan(ctx, hostID, tool, scope, by)
		if err != nil {
			return "", err
		}
		return s.waitJob(ctx, job, timeout)
	}
	step("漏洞与安全更新", func() (string, error) { return waitScan("vuln", "", time.Hour) })
	step("加固审计（Lynis）", func() (string, error) {
		if !tools.Lynis {
			return "skip:未安装 Lynis", nil
		}
		return waitScan("lynis", "", time.Hour)
	})
	step("病毒快速扫描（ClamAV）", func() (string, error) {
		if !tools.ClamAV {
			return "skip:未安装 ClamAV", nil
		}
		return waitScan("clamav", "quick", 2*time.Hour)
	})
	step("网站后门（Webshell）", func() (string, error) { return waitScan("webshell", "", time.Hour) })
	step("Rootkit 检查", func() (string, error) {
		if !tools.Rkhunter {
			return "skip:未安装 Rootkit Hunter", nil
		}
		return waitScan("rkhunter", "", time.Hour)
	})
	step("容器安全", func() (string, error) {
		if !tools.Docker {
			return "skip:没有运行 Docker", nil
		}
		return waitScan("container", "", time.Hour)
	})
	events, err := s.Store.OpenEvents(ctx)
	if err == nil {
		counts := newTally()
		for _, event := range events {
			if event.HostID != hostID || counts.add(event, s.now()) == TierRecord {
				continue
			}
			report.Categories[event.Category]++
		}
		report.Open, report.Severity, report.Score = counts.Open, counts.Severity, counts.rounded()
	}
	report.FinishedAt = s.now().Format(time.RFC3339)
	_ = s.Store.SaveReport(ctx, hostID, "scan", report, s.now())
	return report, nil
}

func scanSummary(report ScanReport) string {
	failed, skipped := 0, 0
	for _, step := range report.Steps {
		switch step.Status {
		case "failed":
			failed++
		case "skipped":
			skipped++
		}
	}
	text := fmt.Sprintf("评分 %d · 待处理 %d（严重 %d、高危 %d）· %d 项检查", report.Score, report.Open, report.Severity["critical"], report.Severity["high"], len(report.Steps)-skipped)
	if failed > 0 {
		text += fmt.Sprintf(" · %d 项失败", failed)
	}
	return text
}
