// Package diagnostics contains the server-owned, read-only health report for
// the panel itself.  It deliberately reports facts and safe remediation
// guidance; it never executes a repair command.
package diagnostics

import (
	"strings"
	"time"
)

type Status string

const (
	Healthy Status = "healthy"
	Warning Status = "warning"
	Failed  Status = "failed"
)

type Check struct {
	Name       string `json:"name"`
	Status     Status `json:"status"`
	Detail     string `json:"detail,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
	Ms         int64  `json:"ms,omitempty"`
}

type Report struct {
	CapturedAt time.Time `json:"capturedAt"`
	Overall    Status    `json:"overall"`
	Checks     []Check   `json:"checks"`
}

// Inputs are booleans because diagnostics must not accidentally expose
// credentials, command output, or filesystem paths to the browser.
type Inputs struct {
	PanelService bool
	Agent        bool
	Database     bool
	Disk         bool
	Runtime      bool
	Frontend     bool
	APIContract  bool
	Schema       bool
	SSE          bool
	TaskWorker   bool
	Backup       bool
	Docker       bool
	Nginx        bool
	AIProvider   bool
	Now          time.Time
}

func Evaluate(in Inputs) Report {
	now := in.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	checks := []checkInput{
		{name: "panel_service", ok: in.PanelService, suggestion: "确认 server-panel.service 处于 active 状态"},
		{name: "agent", ok: in.Agent, suggestion: "检查 Agent service、heartbeat 和能力注册"},
		{name: "database", ok: in.Database, suggestion: "检查 SQLite 文件、权限和数据库连接"},
		{name: "disk", ok: in.Disk, suggestion: "清理受控日志或备份目录后再次检查"},
		{name: "runtime_contract", ok: in.Runtime, suggestion: "重新构建并校验发布 manifest"},
		{name: "frontend_hash", ok: in.Frontend, suggestion: "重新发布 frontend-manifest 与嵌入静态资源"},
		{name: "api_contract", ok: in.APIContract, suggestion: "重新生成 API contract 并刷新浏览器资源"},
		{name: "schema", ok: in.Schema, suggestion: "运行受控单向 migration，不要手工改写 schema_version"},
		{name: "sse", ok: in.SSE, suggestion: "检查 runtime event broker 与代理的长连接配置"},
		{name: "task_worker", ok: in.TaskWorker, suggestion: "检查 Task Center store 和 worker 状态"},
		{name: "backup", ok: in.Backup, suggestion: "检查备份根目录和最近一次校验结果"},
		{name: "docker", ok: in.Docker, suggestion: "检查 Docker capability 或 Direct SSH known_hosts"},
		{name: "nginx", ok: in.Nginx, suggestion: "确认目标主机上的 nginx 服务与配置测试结果"},
		{name: "ai_provider", ok: in.AIProvider, suggestion: "在设置中配置可用 Provider；未配置时仅显示提示"},
	}
	result := Report{CapturedAt: now, Overall: Healthy, Checks: make([]Check, 0, len(checks))}
	for _, item := range checks {
		status := Healthy
		if !item.ok {
			status = Warning
			if item.name == "panel_service" || item.name == "database" || item.name == "runtime_contract" || item.name == "frontend_hash" || item.name == "api_contract" || item.name == "schema" {
				status = Failed
			}
		}
		result.Checks = append(result.Checks, Check{Name: item.name, Status: status, Detail: detail(status), Suggestion: item.suggestion})
		if status == Failed {
			result.Overall = Failed
		} else if status == Warning && result.Overall == Healthy {
			result.Overall = Warning
		}
	}
	return result
}

type checkInput struct {
	name       string
	ok         bool
	suggestion string
}

func detail(status Status) string {
	switch status {
	case Healthy:
		return "检查通过"
	case Failed:
		return "关键检查未通过"
	default:
		return "功能可用性受限，请按建议检查"
	}
}

func (s Status) String() string { return strings.TrimSpace(string(s)) }
