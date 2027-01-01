package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const panelBatchName = "panel_api_batch"

func isPlanTool(name string) bool { return name == planToolName || name == panelBatchName }

// An API-only batch is a compact input format for the existing plan engine.
// A caller supplies operations, never arbitrary tool names or an approval.
func panelBatchTool(plan, api LocalTool) LocalTool {
	expand := func(args map[string]any) (map[string]any, error) {
		for key := range args {
			if key != "items" && key != "title" {
				return nil, fmt.Errorf("未知批次参数 %s", key)
			}
		}
		items, ok := args["items"].([]any)
		if !ok || len(items) < 2 || len(items) > panelBatchLimit {
			return nil, fmt.Errorf("请提交 2 至 %d 条面板变更", panelBatchLimit)
		}
		title := strings.Join(strings.Fields(stringArgument(args, "title")), " ")
		if title == "" {
			return nil, errors.New("需要批次标题")
		}
		steps := make([]any, 0, len(items))
		seen := map[string]int{}
		for i, raw := range items {
			input, ok := raw.(map[string]any)
			if !ok || stringArgument(input, "operation") == "" {
				return nil, fmt.Errorf("第 %d 项缺少操作名", i+1)
			}
			if _, ok := input["reason"].(string); !ok && input["reason"] != nil {
				return nil, fmt.Errorf("第 %d 项原因必须为文本", i+1)
			}
			op := stringArgument(input, "operation")
			fields := map[string]any{}
			for k, v := range input {
				switch k {
				case "reason":
					continue
				case "operation", "body", "query", "pathParams":
					if k == "operation" {
						v = op
					}
					if k != "operation" {
						part, valid := v.(map[string]any)
						if !valid {
							return nil, errors.New("无效的请求体")
						}
						if len(part) == 0 {
							continue
						}
					}
					fields[k] = v
				default:
					return nil, fmt.Errorf("第 %d 项有未知参数 %s", i+1, k)
				}
			}
			b, err := json.Marshal(fields)
			if err != nil || len(b) > 8192 {
				return nil, fmt.Errorf("第 %d 项无法完整预览，请拆分", i+1)
			}
			key := string(b)
			if last, ok := seen[key]; ok {
				return nil, fmt.Errorf("第 %d 项与第 %d 项重复，请核对目标", i+1, last)
			}
			seen[key] = i + 1
			// Freeze maps and slices even for the in-memory approval store.
			fields = nil
			if err := json.Unmarshal(b, &fields); err != nil {
				return nil, err
			}
			if reason := stringArgument(input, "reason"); reason != "" {
				fields["reason"] = reason
			}
			steps = append(steps, map[string]any{"tool": "panel_api_call", "arguments": fields})
		}
		return map[string]any{"steps": steps, "title": title}, nil
	}
	batch := plan
	batch.Name = panelBatchName
	batch.AlwaysAsk = true
	batch.RiskFor = func(args map[string]any) string {
		if args["items"] != nil {
			var err error
			args, err = expand(args)
			if err != nil {
				return "L3"
			}
		}
		return plan.RiskFor(args)
	}
	batch.Description = "管理员批量新增、修改、删除面板资源或更新设置。先用 panel_api_catalog 查询 access=write，读取实际 ID。items 每项为一次 panel_api_call，2 至 20 项。自动模式下符合授权的批次直接顺序执行，其余一次确认，失败或待核实即停，已执行项不会自动撤销。"
	batch.Parameters = map[string]any{"type": "object", "required": []string{"title", "items"}, "additionalProperties": false, "properties": map[string]any{
		"title": map[string]any{"type": "string", "description": "本批次目的"},
		"items": map[string]any{"type": "array", "minItems": 2, "maxItems": panelBatchLimit, "items": api.Parameters},
	}}
	batch.Prepare = func(ctx context.Context, c LocalCall) (string, map[string]any, error) {
		if c.Role != "admin" || c.UserID == "" {
			return "", nil, ErrActionDenied
		}
		expanded, err := expand(c.Arguments)
		if err != nil {
			return "", nil, err
		}
		c.Arguments = expanded
		summary, prepared, err := plan.Prepare(ctx, c)
		if err != nil {
			return "", nil, err
		}
		return summary + "\n\n已执行项不会自动撤销。", prepared, nil
	}
	batch.Run = func(ctx context.Context, c LocalCall) (any, error) {
		if (!interactiveAuto(ctx) && ctx.Value(approvedPlanKey{}) != true) || c.Role != "admin" || c.UserID == "" {
			return nil, ErrActionDenied
		}
		steps, _ := c.Arguments["steps"].([]any)
		if len(steps) < 2 || len(steps) > panelBatchLimit {
			return nil, ErrActionDenied
		}
		for _, v := range steps {
			e, _ := v.(map[string]any)
			if stringArgument(e, "tool") != "panel_api_call" {
				return nil, ErrActionDenied
			}
		}
		return plan.Run(ctx, c)
	}
	return batch
}

// The preview contains only the exact redacted descriptions from Prepare.
// The executor never reads these presentation fields.
type PanelPreviewStep struct {
	Operation string `json:"operation"`
	HostID    string `json:"hostId,omitempty"`
	Risk      string `json:"risk"`
	Detail    string `json:"detail"`
	Warning   string `json:"warning,omitempty"`
}
type panelPreviewKey struct{}

// cleanRetryArguments strips internal snapshot keys (such as _approvedSettingsVersion)
// and deep-copies the map so a retry card always goes through a fresh Prepare.
func cleanRetryArguments(arguments map[string]any) map[string]any {
	if len(arguments) == 0 {
		return map[string]any{}
	}
	raw, err := json.Marshal(arguments)
	if err != nil {
		return map[string]any{}
	}
	var copied map[string]any
	if json.Unmarshal(raw, &copied) != nil || copied == nil {
		return map[string]any{}
	}
	for k := range copied {
		if strings.HasPrefix(k, "_") {
			delete(copied, k)
		}
	}
	return copied
}

var retrySensitiveReplacer = strings.NewReplacer("_", "", "-", "")

var retrySensitiveKeys = map[string]bool{
	"password": true, "passwd": true, "newpassword": true, "oldpassword": true, "authpassword": true,
	"secret": true, "clientsecret": true, "secretkey": true, "secretid": true, "accesssecret": true,
	"accesskeysecret": true, "webhooksecret": true, "token": true, "accesstoken": true, "refreshtoken": true,
	"sessiontoken": true, "bottoken": true, "gittoken": true, "webhooktoken": true, "bearertoken": true,
	"privatekey": true, "keypem": true, "sshkey": true, "apikey": true, "authorization": true,
	"cookie": true, "passphrase": true, "keypassword": true, "kubeconfig": true, "smtppassword": true,
	"registrypassword": true, "signingkey": true, "encryptionkey": true, "entrancepath": true,
}

func containsSensitiveArg(value any) bool {
	switch cur := value.(type) {
	case string:
		return strings.Contains(cur, "PRIVATE KEY-----") || strings.Contains(cur, "sk-") && len(cur) > 18
	case map[string]any:
		for k, v := range cur {
			norm := strings.ToLower(retrySensitiveReplacer.Replace(k))
			if retrySensitiveKeys[norm] || strings.HasSuffix(norm, "secret") || strings.HasSuffix(norm, "token") || strings.HasSuffix(norm, "password") || norm == "auth" || norm == "sealedauth" || norm == "clientkey" || norm == "p256dh" || norm == "env" || norm == "script" || norm == "command" || norm == "content" || norm == "url" || norm == "channels" {
				if text, ok := v.(string); !ok || text != "" {
					if v != nil {
						return true
					}
				}
			}
			if containsSensitiveArg(v) {
				return true
			}
		}
	case []map[string]any:
		for _, item := range cur {
			if containsSensitiveArg(item) {
				return true
			}
		}
	case []any:
		for _, item := range cur {
			if containsSensitiveArg(item) {
				return true
			}
		}
	}
	return false
}

// PrepareRetryAction builds a fresh single-use admin confirmation card for the
// unfinished steps of a partially-failed batch or plan. Already-completed steps
// are never included, and every remaining step is re-validated through Prepare
// (including fresh settings version snapshots and host access checks).
func (s *Service) PrepareRetryAction(ctx context.Context, userID, role, conversationID, hostID, title string, rawSteps []any) (string, map[string]any, error) {
	if s == nil {
		return "", nil, ErrUnavailable
	}
	if !strings.EqualFold(strings.TrimSpace(role), "admin") || strings.TrimSpace(userID) == "" {
		return "", nil, ErrActionDenied
	}
	if conversationID = strings.TrimSpace(conversationID); conversationID != "" {
		if _, err := s.GetConversation(ctx, userID, conversationID); err != nil {
			return "", nil, ErrActionDenied
		}
	}
	if len(rawSteps) == 0 || len(rawSteps) > panelBatchLimit {
		return "", nil, fmt.Errorf("可重试的未完成步骤数量必须在 1 至 %d 之间", panelBatchLimit)
	}
	cleaned := make([]any, 0, len(rawSteps))

	for i, raw := range rawSteps {
		entry, ok := raw.(map[string]any)
		if !ok {
			return "", nil, fmt.Errorf("第 %d 项重试步骤格式无效", i+1)
		}
		toolName := strings.TrimSpace(stringArgument(entry, "tool"))
		if toolName == "" {
			return "", nil, fmt.Errorf("第 %d 项缺少工具名", i+1)
		}
		argsMap, _ := entry["arguments"].(map[string]any)
		if argsMap == nil || argsMap["hostId"] != nil || containsSensitiveArg(argsMap) {
			return "", nil, ErrActionDenied
		}
		cleanArgs := cleanRetryArguments(argsMap)
		if toolName != "panel_api_call" {
			return "", nil, ErrActionDenied
		}
		step := map[string]any{"tool": toolName, "arguments": cleanArgs}
		if why := strings.TrimSpace(stringArgument(entry, "why")); why != "" {
			step["why"] = why
		}
		cleaned = append(cleaned, step)
	}
	baseTitle := clipRunes(strings.Join(strings.Fields(title), " "), 120)
	if baseTitle == "" {
		baseTitle = "批量变更"
	}
	if !strings.HasSuffix(baseTitle, "（仅未完成项）") {
		baseTitle += "（仅未完成项）"
	}
	var targetTool string
	var targetArgs map[string]any
	if len(cleaned) == 1 {
		step := cleaned[0].(map[string]any)
		targetTool = "panel_api_call"
		targetArgs = step["arguments"].(map[string]any)
		if stringArgument(targetArgs, "reason") == "" {
			if why := stringArgument(step, "why"); why != "" {
				targetArgs["reason"] = why
			} else {
				targetArgs["reason"] = baseTitle
			}
		}
	} else {
		items := make([]any, 0, len(cleaned))
		for _, v := range cleaned {
			step := v.(map[string]any)
			item := cleanRetryArguments(step["arguments"].(map[string]any))
			delete(item, "hostId")
			if stringArgument(item, "reason") == "" {
				if why := stringArgument(step, "why"); why != "" {
					item["reason"] = why
				}
			}
			items = append(items, item)
		}
		targetTool = panelBatchName
		targetArgs = map[string]any{"title": baseTitle, "items": items}
	}
	var chosen *LocalTool
	for _, item := range s.toolset(ctx, userID, role, hostID, "") {
		if item.Name == targetTool {
			copyItem := item
			chosen = &copyItem
			break
		}
	}
	if chosen == nil {
		return "", nil, ErrActionDenied
	}
	req := ChatRequest{
		UserID:         userID,
		UserRole:       role,
		ConversationID: strings.TrimSpace(conversationID),
		HostID:         strings.TrimSpace(hostID),
		PermissionMode: PermissionDefault,
		Autonomy:       "manual",
	}
	if err := s.CheckHostAccess(ctx, toolHosts(targetArgs, hostID, true), true); err != nil {
		return "", nil, err
	}
	if decision, _ := s.permissionDecision(ctx, req, targetTool, targetArgs); decision == RuleDeny {
		return "", nil, ErrActionDenied
	}
	_, err, confirmation := s.invokeLocal(withRuleDecision(ctx, RuleAsk), req, *chosen, targetArgs)
	if err != nil {
		return "", nil, err
	}
	if confirmation.Token == "" {
		return "", nil, errors.New("未生成新的管理员确认卡")
	}
	card := confirmation.card()
	if req.ConversationID != "" {
		s.persistTool(ctx, userID, req, "retry-"+uuid.NewString(), confirmation.Tool, "confirmation_required", card, 0)
	}
	return confirmation.Tool, card, nil
}

func (c MCPConfirmation) card() map[string]any {
	out := map[string]any{"confirmationToken": c.Token, "tool": c.Tool, "hostId": c.HostID, "risk": c.Risk, "expiresAt": c.ExpiresAt, "status": "confirmation_required", "source": c.Source, "summary": c.Summary}
	if c.AdminApproval {
		out["adminApproval"] = true
	}
	if c.Undo != nil {
		out["undo"] = c.Undo
	}
	if c.Rule != nil {
		out["rule"] = c.Rule
	}
	if len(c.Preview) > 0 {
		out["preview"] = c.Preview
		// Small cards retain the full text for older clients. A large
		// approval always keeps the complete text in preference to an
		// additional structured view that might truncate the token.
		if data, err := json.Marshal(out); err != nil || len(data) > toolEvidenceLimit(c.Tool)-256 {
			delete(out, "preview")
		}
	}
	return out
}
