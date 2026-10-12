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
