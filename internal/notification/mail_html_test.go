package notification

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestDiagnoseExplainsCommonAlerts(t *testing.T) {
	cases := []struct {
		message Message
		want    string
	}{
		{Message{Kind: EventAlertFiring, Level: "critical", Source: "monitor", Title: "告警触发 · 磁盘 · web01", Text: "指标 Metric: disk_percent / > 90.0"}, "磁盘空间不足"},
		{Message{Kind: EventAlertFiring, Level: "critical", Source: "monitor", Title: "告警触发 · Agent 离线 · web01", Text: "指标 Metric: agent_offline < 1.0"}, "Agent 离线"},
		{Message{Kind: EventAlertFiring, Level: "warning", Source: "monitor", Title: "告警触发 · 内存 · web01", Text: "指标 Metric: memory_percent > 85.0"}, "内存不足"},
		{Message{Kind: EventProbe, Level: "critical", Source: "probe", Title: "拨测失败 · 官网", Text: "HTTP 502 Bad Gateway"}, "5xx"},
		{Message{Kind: "alert.firing", Level: "warning", Source: "k8s", Title: "Pod api-1", Text: "Back-off restarting failed container"}, "CrashLoopBackOff"},
		{Message{Kind: EventTaskFailed, Level: "failed", Title: "任务失败 · 安装 nginx", Text: "exit status 1"}, "任务失败"},
	}
	for _, item := range cases {
		diag, ok := Diagnose(item.message)
		if !ok || !strings.Contains(diag.Type, item.want) || diag.Cause == "" || len(diag.Fixes) == 0 {
			t.Errorf("%s: got %+v %v, want %q", item.message.Title, diag, ok, item.want)
		}
	}
	if _, ok := Diagnose(Message{Kind: EventAlertResolved, Level: "resolved", Title: "告警恢复"}); ok {
		t.Error("a recovery needs no diagnosis")
	}
}

func TestAlertMailCarriesCauseDetailsAndFixes(t *testing.T) {
	message := Message{Kind: EventAlertFiring, Level: "critical", Source: "monitor", Title: "告警触发 · 磁盘 · web01 <b>",
		Text: "主机 Host: web01 (10.0.0.5)\n指标 Metric: disk_percent / > 90.0\n当前值 Value: 96.2\n\n打开处理 / Open: https://panel.example.com/alerts?event=e1"}
	raw := string(mailMessage("Panel <p@example.com>", []string{"me@example.com"}, "[严重] 告警", message, time.Date(2026, 11, 9, 14, 0, 0, 0, time.UTC)))
	if !strings.Contains(raw, "multipart/alternative") || strings.Count(raw, "Content-Transfer-Encoding: base64") != 2 {
		t.Fatalf("not a two-part message:\n%s", raw[:400])
	}
	htmlBody, plain := mailBodies("[严重] 告警", message, time.Now())
	for _, want := range []string{"故障原因", "报错内容", "修复建议", "磁盘空间不足", "当前值 Value", "96.2", `href="https://panel.example.com/alerts?event=e1"`, "&lt;b&gt;"} {
		if !strings.Contains(htmlBody, want) {
			t.Errorf("HTML lacks %q", want)
		}
	}
	if strings.Contains(htmlBody, "<b>") || strings.Contains(htmlBody, "打开处理 / Open:") {
		t.Error("the title must be escaped and the Open line becomes the button")
	}
	for _, want := range []string{"【故障原因 Cause】", "【修复建议 What to do】", "1. ", "打开处理 Open: https://panel.example.com/alerts?event=e1"} {
		if !strings.Contains(plain, want) {
			t.Errorf("plain text lacks %q", want)
		}
	}
	// Every body line stays within the 76 columns mail allows.
	for _, line := range strings.Split(raw, "\r\n") {
		if len(line) > 998 {
			t.Fatal("a line is too long for SMTP")
		}
		if decoded, err := base64.StdEncoding.DecodeString(line); err == nil && len(line) > 76 && len(decoded) > 0 {
			t.Fatal("base64 lines must wrap at 76")
		}
	}
	if htmlBody, _ := mailBodies("x", Message{Level: "warning", Title: "t", Link: "javascript:alert(1)"}, time.Now()); strings.Contains(htmlBody, "javascript:") {
		t.Error("only web links become buttons")
	}
}
