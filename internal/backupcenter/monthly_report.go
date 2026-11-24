package backupcenter

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// MonthlyBackupReport summarizes backup policy coverage, enabled schedules,
// and reliability posture as structured JSON + downloadable Markdown.

type MonthlyBackupReport struct {
	GeneratedAt     time.Time `json:"generatedAt"`
	TotalPolicies   int       `json:"totalPolicies"`
	EnabledPolicies int       `json:"enabledPolicies"`
	Markdown        string    `json:"markdown"`
}

func (s *Service) GenerateMonthlyReport(ctx context.Context, actor hosts.User) (MonthlyBackupReport, error) {
	policies, err := s.ListPoliciesForActor(ctx, actor)
	if err != nil {
		return MonthlyBackupReport{}, err
	}
	now := time.Now().UTC()
	enabled := 0
	var b strings.Builder
	fmt.Fprintf(&b, "# 备份可靠性月度报告\n\n")
	fmt.Fprintf(&b, "- **生成时间**：`%s`\n", now.Format(time.RFC3339))
	fmt.Fprintf(&b, "- **策略总数**：%d\n\n", len(policies))
	b.WriteString("| 策略名称 | 类型 | 目标主机 | 调度 | 状态 | 保留份数 |\n| --- | --- | --- | --- | --- | --- |\n")
	for _, p := range policies {
		st := "已停用"
		if p.Enabled {
			enabled++
			st = "已启用"
		}
		fmt.Fprintf(&b, "| %s | `%s` | `%s` | `%s` | %s | %d |\n",
			p.Name, string(p.Source.Kind), p.Source.HostID, p.Schedule, st, p.RetentionCount)
	}
	return MonthlyBackupReport{
		GeneratedAt:     now,
		TotalPolicies:   len(policies),
		EnabledPolicies: enabled,
		Markdown:        b.String(),
	}, nil
}
