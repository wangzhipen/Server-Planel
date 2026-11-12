package aitools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

// alert_rule_save applies an alert rule change the user approved. Rules live
// in the panel, not on the host, so the argument is targetHost rather than
// hostId: a host whose AI access is read-only can still get better alerts.

var metricNames = map[string]string{"cpu_percent": "CPU 使用率", "memory_percent": "内存使用率", "disk_percent": "磁盘使用率", "load_1": "1 分钟负载", "failed_services": "失败或反复重启的服务数", "disk_health_problems": "SMART 报告有问题的磁盘数", "agent_offline": "Agent 离线", "collection_failed": "采集失败", "tunnel_disconnected": "隧道断开"}

func ruleInput(arguments map[string]any) alerts.RuleInput {
	enabled := true
	if value, ok := arguments["enabled"].(bool); ok {
		enabled = value
	}
	threshold := 0.0
	if value, ok := arguments["threshold"].(float64); ok {
		threshold = value
	}
	severity := arg(arguments, "severity")
	if severity != "critical" {
		severity = "warning"
	}
	operator := arg(arguments, "operator")
	if operator == "" {
		operator = ">"
	}
	return alerts.RuleInput{
		Name: arg(arguments, "name"), HostID: arg(arguments, "targetHost"), Metric: arg(arguments, "metric"), Operator: operator, Threshold: threshold, Severity: severity,
		DurationSeconds: intArg(arguments, "durationSeconds", 300, 0, 86400), RecoveryDurationSeconds: intArg(arguments, "recoverySeconds", 120, 0, 86400), CooldownSeconds: intArg(arguments, "cooldownSeconds", 1800, 0, 86400), Enabled: enabled,
	}
}

func ruleText(input alerts.RuleInput) string {
	metric := metricNames[input.Metric]
	if metric == "" {
		metric = input.Metric
	}
	return fmt.Sprintf("%s：%s %s %g，持续 %d 秒 · %s · 冷却 %d 秒", input.Name, metric, input.Operator, input.Threshold, input.DurationSeconds, map[string]string{"critical": "严重", "warning": "警告"}[input.Severity], input.CooldownSeconds)
}

func (d *Deps) alertRuleTool() ai.LocalTool {
	return ai.LocalTool{
		Name: "alert_rule_save", ReadOnly: false, Risk: "L2",
		Description: "创建、修改或删除一条监控告警规则（规则按主机生效）。通常在 alert_tuning 给出建议、用户同意后使用；多台主机或多条规则用 plan_submit 合成一次确认。修改/删除需要 ruleId（来自 alert_tuning 的 ruleId）。",
		Parameters: object(map[string]any{
			"action":          enum("操作", "create", "update", "delete"),
			"ruleId":          str("要修改或删除的规则 ID"),
			"targetHost":      str("规则所属主机的 hostId（create 必填）"),
			"name":            str("规则名称，例如：web01 CPU 过高"),
			"metric":          enum("指标", "cpu_percent", "memory_percent", "disk_percent", "load_1", "failed_services", "disk_health_problems", "agent_offline"),
			"operator":        enum("比较方式，默认 >", ">", ">=", "<", "<="),
			"threshold":       map[string]any{"type": "number", "description": "阈值（百分比指标填 0-100）"},
			"durationSeconds": integer("持续多少秒才触发，默认 300"),
			"cooldownSeconds": integer("重复通知的冷却秒数，默认 1800"),
			"severity":        enum("级别", "warning", "critical"),
			"enabled":         map[string]any{"type": "boolean", "description": "是否启用，默认 true"},
		}, "action"),
		Summary: func(arguments map[string]any) string {
			input := ruleInput(arguments)
			switch arg(arguments, "action") {
			case "delete":
				return "删除告警规则：" + arg(arguments, "ruleId")
			case "update":
				return "修改告警规则（" + arg(arguments, "ruleId") + "）为 " + ruleText(input)
			}
			return "新建告警规则：" + ruleText(input)
		},
		Prepare: func(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
			input := ruleInput(call.Arguments)
			action := arg(call.Arguments, "action")
			host := input.HostID
			if d.Hosts != nil && host != "" {
				if found, err := d.Hosts.AuthorizeHost(d.user(call), host); err == nil && found.Name != "" {
					host = found.Name
				}
			}
			switch action {
			case "delete", "update":
				if arg(call.Arguments, "ruleId") == "" {
					return "", nil, errors.New("ruleId is required; get it from alert_tuning")
				}
			case "create":
				if input.HostID == "" || input.Name == "" || input.Metric == "" {
					return "", nil, errors.New("create needs targetHost, name and metric")
				}
			default:
				return "", nil, errors.New("action must be create, update or delete")
			}
			if action == "delete" {
				return "删除告警规则 " + arg(call.Arguments, "ruleId"), nil, nil
			}
			verb := map[string]string{"create": "新建", "update": "修改"}[action]
			return fmt.Sprintf("%s告警规则 · %s\n%s\n规则保存在面板里，不改动主机。", verb, host, ruleText(input)), nil, nil
		},
		Run: func(ctx context.Context, call ai.LocalCall) (any, error) {
			if !strings.EqualFold(call.Role, "admin") {
				return nil, errors.New("this action requires an administrator")
			}
			user, input, id := d.user(call), ruleInput(call.Arguments), arg(call.Arguments, "ruleId")
			var (
				rule alerts.Rule
				err  error
			)
			action := arg(call.Arguments, "action")
			switch action {
			case "create":
				rule, err = d.Alerts.CreateRule(ctx, user, input)
			case "update":
				rule, err = d.Alerts.UpdateRule(ctx, user, id, input)
			case "delete":
				err = d.Alerts.DeleteRule(ctx, user, id)
			default:
				err = errors.New("unknown action")
			}
			outcome := "success"
			if err != nil {
				outcome = "failed"
			}
			audit.RecordBestEffort(ctx, d.Audit, audit.Event{UserID: call.UserID, Role: call.Role, Action: "ai.alert_rule." + action, HostID: firstNonEmpty(rule.HostID, input.HostID), Target: firstNonEmpty(rule.ID, id), Outcome: outcome})
			if err != nil {
				if errors.Is(err, alerts.ErrInvalidRule) {
					return nil, errors.New("invalid rule: check metric, operator, threshold, severity and the duration limits")
				}
				return nil, err
			}
			if action == "delete" {
				return map[string]any{"deleted": true, "ruleId": id}, nil
			}
			return map[string]any{"saved": true, "ruleId": rule.ID, "rule": ruleText(input)}, nil
		},
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
