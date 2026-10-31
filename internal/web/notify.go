package web

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

// Messages for the external notification channels. Text is bilingual so a
// single group robot serves both audiences.

func alertMessage(item alerts.Instance, state alerts.State) notification.Message {
	host := item.HostName
	if host == "" {
		host = item.HostAddress
	}
	target := item.Metric
	if item.MountPoint != "" {
		target += " " + item.MountPoint
	}
	if state == alerts.Resolved {
		return notification.Message{Kind: notification.EventAlertResolved, Level: "resolved", Title: fmt.Sprintf("告警恢复 · %s · %s", item.RuleName, host), Text: fmt.Sprintf("主机 Host: %s (%s)\n指标 Metric: %s\n当前值 Value: %.1f（峰值 peak %.1f）\n原因 Reason: %s\n时间 Time: %s", host, item.HostAddress, target, item.CurrentValue, item.PeakValue, item.ResolvedReason, item.ResolvedAt.Local().Format("2006-01-02 15:04:05"))}
	}
	level := "warning"
	if strings.EqualFold(item.Severity, "critical") {
		level = "critical"
	}
	return notification.Message{Kind: notification.EventAlertFiring, Level: level, Title: fmt.Sprintf("告警触发 · %s · %s", item.RuleName, host), Text: fmt.Sprintf("主机 Host: %s (%s)\n指标 Metric: %s %s %.1f\n当前值 Value: %.1f\n级别 Severity: %s\n时间 Time: %s", host, item.HostAddress, target, item.Operator, item.Threshold, item.CurrentValue, item.Severity, item.FiredAt.Local().Format("2006-01-02 15:04:05"))}
}

// alertReminderMessage says an alert is still firing and for how long.
func alertReminderMessage(item alerts.Instance, count int, firing time.Duration) notification.Message {
	message := alertMessage(item, alerts.Firing)
	host := item.HostName
	if host == "" {
		host = item.HostAddress
	}
	message.Title = fmt.Sprintf("告警仍未恢复（第 %d 次提醒）· %s · %s", count, item.RuleName, host)
	message.Text = fmt.Sprintf("已持续 Firing for: %s\n", humanDuration(firing)) + message.Text + "\n处理后会自动发送恢复通知；不需要关注的规则可在 监控 → 告警规则 中调整阈值或停用。"
	return message
}

// alertDigestMessage is the daily review of every alert still firing.
func alertDigestMessage(items []alerts.Instance, now time.Time) notification.Message {
	level := "warning"
	lines := make([]string, 0, len(items))
	for index, item := range items {
		if strings.EqualFold(item.Severity, "critical") {
			level = "critical"
		}
		if index == 20 {
			lines = append(lines, fmt.Sprintf("……另有 %d 条", len(items)-20))
			break
		}
		host := item.HostName
		if host == "" {
			host = item.HostAddress
		}
		target := item.Metric
		if item.MountPoint != "" {
			target += " " + item.MountPoint
		}
		lines = append(lines, fmt.Sprintf("· %s · %s · %s 当前 %.1f · 已持续 %s", host, item.RuleName, target, item.CurrentValue, humanDuration(now.Sub(item.FiredAt))))
	}
	return notification.Message{Kind: notification.EventAlertFiring, Level: level, Title: fmt.Sprintf("每日告警复查 · %d 条未恢复", len(items)), Text: strings.Join(lines, "\n") + "\n时间 Time: " + now.Format("2006-01-02 15:04")}
}

func humanDuration(value time.Duration) string {
	if value < time.Hour {
		return fmt.Sprintf("%d 分钟", int(value.Minutes()))
	}
	if value < 48*time.Hour {
		return fmt.Sprintf("%d 小时 %d 分钟", int(value.Hours()), int(value.Minutes())%60)
	}
	return fmt.Sprintf("%d 天 %d 小时", int(value.Hours())/24, int(value.Hours())%24)
}

func (s *Server) taskMessage(event taskcenter.LifecycleEvent) notification.Message {
	name, detail := string(event.Source), ""
	if s.services.TaskCenter != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if task, err := s.services.TaskCenter.Get(ctx, event.UserID, "admin", event.TaskID); err == nil {
			name = task.Name
			detail = task.ErrorMessage
			if detail == "" {
				detail = task.Message
			}
		}
		cancel()
	}
	host := event.HostID
	if s.services.Hosts != nil && event.HostID != "" {
		if items, err := s.services.Hosts.ManagedHosts(hosts.User{ID: "system", Role: "admin"}); err == nil {
			for _, item := range items {
				if item.ID == event.HostID {
					host = item.Name + " (" + item.Address + ")"
				}
			}
		}
	}
	text := fmt.Sprintf("任务 Task: %s\n主机 Host: %s\n来源 Source: %s\n编号 ID: %s", name, host, event.Source, event.TaskID)
	if detail != "" {
		text += "\n详情 Detail: " + detail
	}
	if event.Status == taskcenter.Success {
		return notification.Message{Kind: notification.EventTaskSucceeded, Level: "success", Title: "任务完成 · " + name, Text: text}
	}
	if event.Status == taskcenter.Cancelled {
		return notification.Message{Kind: notification.EventTaskFailed, Level: "warning", Title: "任务已取消 · " + name, Text: text}
	}
	return notification.Message{Kind: notification.EventTaskFailed, Level: "failed", Title: "任务失败 · " + name, Text: text}
}

func (s *Server) notifySecurity(title, text string) {
	if s.services.NotifyChannels != nil {
		s.services.NotifyChannels.Notify(notification.Message{Kind: notification.EventSecurity, Level: "warning", Title: title, Text: text + "\n时间 Time: " + time.Now().Format("2006-01-02 15:04:05")})
	}
}

func splitList(value string) []string {
	out := []string{}
	for _, item := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
