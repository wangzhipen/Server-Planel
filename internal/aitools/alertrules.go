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
	return ruleInputOver(arguments, nil)
}

// ruleInputOver reads the tool arguments over base: on an update only the
// fields the model sent change, the rest (durations, channel, enabled) stay
// as the rule had them instead of falling back to the create defaults.
func ruleInputOver(arguments map[string]any, base *alerts.Rule) alerts.RuleInput {
	input := alerts.RuleInput{Operator: ">", Severity: "warning", DurationSeconds: 300, RecoveryDurationSeconds: 120, CooldownSeconds: 1800, Enabled: true}
	if base != nil {
		input = alerts.RuleInput{Name: base.Name, HostID: base.HostID, Metric: base.Metric, Operator: base.Operator, Threshold: base.Threshold, Severity: base.Severity, DurationSeconds: base.DurationSeconds, RecoveryDurationSeconds: base.RecoveryDurationSeconds, CooldownSeconds: base.CooldownSeconds, ChannelID: base.ChannelID, Enabled: base.Enabled}
	}
	if value, ok := arguments["enabled"].(bool); ok {
		input.Enabled = value
	}
	if value, ok := arguments["threshold"].(float64); ok {
		input.Threshold = value
	}
	if severity := arg(arguments, "severity"); severity != "" {
		input.Severity = "warning"
		if severity == "critical" {
			input.Severity = "critical"
		}
	}
	for key, target := range map[string]*string{"name": &input.Name, "targetHost": &input.HostID, "metric": &input.Metric, "operator": &input.Operator, "channelId": &input.ChannelID} {
		if value := arg(arguments, key); value != "" {
			*target = value
		}
	}
	input.DurationSeconds = intArg(arguments, "durationSeconds", input.DurationSeconds, 0, 86400)
	// recoverySeconds is the documented name; the store calls it
	// recoveryDurationSeconds and models copy that from rule listings.
	recovery := intArg(arguments, "recoveryDurationSeconds", input.RecoveryDurationSeconds, 0, 86400)
	input.RecoveryDurationSeconds = intArg(arguments, "recoverySeconds", recovery, 0, 86400)
	input.CooldownSeconds = intArg(arguments, "cooldownSeconds", input.CooldownSeconds, 0, 86400)
	return input
}

// ruleInputFor is the rule an alert_rule_save call asks for; an update
// starts from the stored rule.
func (d *Deps) ruleInputFor(ctx context.Context, call ai.LocalCall) alerts.RuleInput {
	id := arg(call.Arguments, "ruleId")
	if arg(call.Arguments, "action") == "update" && id != "" && d.Alerts != nil {
		if rules, err := d.Alerts.ListRules(ctx, d.user(call), ""); err == nil {
			for i := range rules {
				if rules[i].ID == id {
					return ruleInputOver(call.Arguments, &rules[i])
				}
			}
		}
	}
	return ruleInput(call.Arguments)
}

func ruleText(input alerts.RuleInput) string {
	metric := metricNames[input.Metric]
	if metric == "" {
		metric = input.Metric
	}
	condition := fmt.Sprintf("%s %s %g", metric, input.Operator, input.Threshold)
	if input.Operator == alerts.OperatorUnusual {
		condition = fmt.Sprintf("%s 高于过去一周均值 %g 个标准差", metric, input.Threshold)
	}
	return fmt.Sprintf("%s：%s，持续 %d 秒 · 恢复需正常 %d 秒 · %s · 冷却 %d 秒", input.Name, condition, input.DurationSeconds, input.RecoveryDurationSeconds, map[string]string{"critical": "严重", "warning": "警告"}[input.Severity], input.CooldownSeconds)
}

func (d *Deps) alertRuleTool() ai.LocalTool {
	return ai.LocalTool{
		Name: "alert_rule_save", ReadOnly: false, Risk: "L2",
		Description: "创建、修改或删除一条监控告警规则（规则按主机生效）。通常在 alert_tuning 给出建议、用户同意后使用；多台主机或多条规则用 plan_submit 合成一次确认。修改/删除需要 ruleId（来自 alert_tuning 的 ruleId）；修改时只传要改的字段，其余保持原值。",
		Parameters: object(map[string]any{
			"action":          enum("操作", "create", "update", "delete"),
			"ruleId":          str("要修改或删除的规则 ID"),
			"targetHost":      str("规则所属主机的 hostId（create 必填）"),
			"name":            str("规则名称，例如：web01 CPU 过高"),
			"metric":          enum("指标", "cpu_percent", "memory_percent", "swap_percent", "inode_percent", "disk_percent", "load_1", "failed_services", "disk_health_problems", "collection_failed", "agent_offline", "tunnel_disconnected"),
			"operator":        enum("比较方式，默认 >。unusual 表示高于这台主机过去一周的常态（均值 + threshold 个标准差，threshold 填 1-10，只支持 cpu_percent、memory_percent、load_1、disk_percent，需要 Prometheus 历史）；agent_offline 等状态指标用 ==", ">", ">=", "<", "<=", "==", "unusual"),
			"threshold":       map[string]any{"type": "number", "description": "阈值（百分比指标填 0-100；operator=unusual 时填标准差倍数 1-10）"},
			"durationSeconds": integer("持续多少秒才触发，默认 300"),
			"recoverySeconds": integer("恢复正常持续多少秒才算恢复（避免抖动反复告警），默认 120，最大 86400"),
			"cooldownSeconds": integer("重复通知的冷却秒数，默认 1800"),
			"channelId":       str("可选，通知渠道 ID；不填沿用原规则或默认渠道"),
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
			input := d.ruleInputFor(ctx, call)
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
			user, input, id := d.user(call), d.ruleInputFor(ctx, call), arg(call.Arguments, "ruleId")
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
