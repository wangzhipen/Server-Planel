package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	planToolName    = "plan_submit"
	planMaxSteps    = 8
	panelBatchLimit = 20
)

// toolset is the actor's local tools plus the runbook tools and
// plan_submit, which bundles several changes into one confirmation.
func (s *Service) toolset(ctx context.Context, userID, role, hostID, contextType string) []LocalTool {
	if s == nil || s.local == nil {
		return nil
	}
	items := s.local(ctx, userID, role, hostID, contextType)
	items = append(items, s.runbookTools(strings.EqualFold(role, "admin"))...)
	items = append(items, s.skillTool(), s.reviewTool())
	// A sub-run of task_fanout never fans out again, nor does a sub-agent
	// start sub-agents (DA5).
	if contextType != "ai-fanout" && contextType != agentContextType && len(items) > 0 {
		items = append(items, s.fanoutTool(strings.EqualFold(role, "admin")), s.agentTool())
	}
	if strings.EqualFold(role, "admin") {
		plan := s.planTool(items)
		for _, t := range items {
			if t.Name == "panel_api_call" && !t.ReadOnly {
				items = append(items, panelBatchTool(plan, t))
				break
			}
		}
		items = append(items, plan)
	}
	return items
}

// planStepLabel is how a step reads on the approval card.
func planStepLabel(tool, risk string) string {
	labels := map[string]string{"config_edit": "修改文件", "host_exec": "执行命令", "host_service_action": "操作服务", "host_job_start": "后台执行", "file_manage": "管理文件", "market_install": "安装软件"}
	label := labels[tool]
	if label == "" {
		label = "执行操作"
	}
	if risk == "L3" {
		return label + "（高危）"
	}
	return label
}

// Only runAction sets this marker, after claiming a real confirmation.
type approvedPlanKey struct{}
type interactiveAutoKey struct{}
type singlePlanKey struct{}

func stepCtxSingle(ctx context.Context) bool { return ctx.Value(singlePlanKey{}) == true }

func interactiveAuto(ctx context.Context) bool {
	return ctx.Value(interactiveAutoKey{}) == true && !AutoModeDisabled()
}

// Only the interactive administrator can use this exception. In particular,
// an MCP token, an allow rule or a scheduled job cannot opt itself in.
func automaticPanelAction(tool LocalTool, args map[string]any) bool {
	if !tool.AdminApproval {
		return false
	}
	switch tool.Name {
	case "db_backup_now", "backup_run_policy":
		return true
	case "panel_api_call":
		switch stringArgument(args, "operation") {
		case "hostgroups.create", "hostgroups.update", "hosttags.create", "hosttags.update", "database.backup.create":
			return true
		}
	}
	return false
}

type planStep struct {
	tool      LocalTool
	arguments map[string]any
	why       string
	// check marks a read-only step: a verification that runs after the
	// changes before it, inside the same approval.
	check bool
}

// Check the step using the same actor, workspace and canonical name as an
// individual call. A decision for the wrapper cannot override a stricter step.
func (s *Service) planStepPolicy(ctx context.Context, actor LocalCall, step planStep) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := s.CheckHostAccess(ctx, toolHosts(step.arguments, actor.HostID, true), !step.check); err != nil {
		return false, err
	}
	decision, rule := s.permissionDecision(ctx, ChatRequest{UserID: actor.UserID, UserRole: actor.Role}, step.tool.Name, step.arguments)
	if decision == RuleDeny {
		return false, fmt.Errorf("permission rule %s denies %s", rule.Text(), step.tool.Name)
	}
	if decision == RuleAsk || step.tool.Pinned != nil && step.tool.Pinned(step.arguments) {
		return true, nil
	}
	if interactiveAuto(ctx) && !step.check {
		risk := step.tool.Risk
		if risk == "" && stepCtxSingle(ctx) {
			risk = "L2"
		}
		if step.tool.RiskFor != nil {
			risk = step.tool.RiskFor(step.arguments)
		}
		if risk != "L1" && risk != "L2" {
			return true, nil
		}
		if automaticPanelAction(step.tool, step.arguments) {
			return false, nil
		}
	}
	return step.tool.Name == "panel_api_call" || step.tool.AlwaysAsk, nil
}

// planTool lets the model propose a multi-step change (edit a config, then
// restart; the same fix on three hosts) that the user approves once. Every
// step goes through its own tool's checks and preview; on approval the steps
// run in order and the first failure stops the rest.
func (s *Service) planTool(items []LocalTool) LocalTool {
	byName := make(map[string]LocalTool, len(items))
	toolNames := make(map[string]string, len(items))
	for _, item := range items {
		byName[item.Name] = item
		toolNames[providerFunctionName(item.Name)] = item.Name
	}
	parse := func(arguments map[string]any) ([]planStep, error) {
		raw, _ := arguments["steps"].([]any)
		if len(raw) == 0 {
			return nil, errors.New("steps is required")
		}
		if len(raw) > panelBatchLimit {
			return nil, fmt.Errorf("面板批量最多 %d 步，请拆分确认", panelBatchLimit)
		}
		steps := make([]planStep, 0, len(raw))
		changes := 0
		settings := map[string]int{}
		for index, value := range raw {
			entry, _ := value.(map[string]any)
			name := stringArgument(entry, "tool")
			// Models know their tools by the function name they were given.
			canonical, ok := resolveToolName(toolNames, name)
			if !ok {
				return nil, fmt.Errorf("step %d: unknown tool %q", index+1, name)
			}
			name = canonical
			if len(raw) > planMaxSteps && name != "panel_api_call" && name != "panel_api_read" {
				return nil, fmt.Errorf("a mixed plan has at most %d steps", planMaxSteps)
			}
			tool := byName[name]
			stepArguments, _ := entry["arguments"].(map[string]any)
			if (name == "panel_api_call" || name == "panel_api_read") && (stepArguments == nil || stringArgument(stepArguments, "operation") == "") {
				return nil, fmt.Errorf("第 %d 步需要明确提供面板操作名", index+1)
			}
			if name == "panel_api_call" {
				op := stringArgument(stepArguments, "operation")
				if strings.HasPrefix(op, "settings.") && strings.HasSuffix(op, ".update") ||
					op == "notifications.channels.update" || op == "aiops.settings.save" {
					if prev := settings[op]; prev != 0 {
						return nil, fmt.Errorf("第 %d 步与第 %d 步重复修改同一组完整设置，请合并后提交", index+1, prev)
					}
					settings[op] = index + 1
				}
			}
			if stepArguments == nil {
				stepArguments = map[string]any{}
			}
			needsConfirm := !tool.ReadOnly
			if tool.NeedsConfirm != nil {
				needsConfirm = tool.NeedsConfirm(stepArguments)
			}
			if !needsConfirm && changes == 0 {
				return nil, fmt.Errorf("step %d: %s does not change anything; read-only steps are only for checking the result after a change, so call it directly instead", index+1, name)
			}
			if needsConfirm {
				changes++
			}
			steps = append(steps, planStep{tool: tool, arguments: stepArguments, why: stringArgument(entry, "why"), check: !needsConfirm})
		}
		return steps, nil
	}
	stepHost := func(step planStep, fallback string) string {
		if step.tool.Name == "panel_api_call" || step.tool.Name == "panel_api_read" {
			if id := stringArgument(step.arguments, "hostId"); id != "" {
				return id
			}
			for _, k := range []string{"pathParams", "body", "query"} {
				fields, _ := step.arguments[k].(map[string]any)
				if id := stringArgument(fields, "hostId"); id != "" {
					return id
				}
			}
		}
		if hostID := stringArgument(step.arguments, "hostId"); hostID != "" {
			return hostID
		}
		return fallback
	}
	stepRisk := func(step planStep) string {
		if step.check {
			return "L1"
		}
		risk := step.tool.Risk
		if risk == "" {
			risk = "L2"
		}
		if step.tool.RiskFor != nil {
			risk = step.tool.RiskFor(step.arguments)
		}
		return risk
	}
	return LocalTool{
		Name:        planToolName,
		NoVerify:    "计划的每一步单独检查并单独记录",
		NoUndo:      "每一步的回执单独说明可否撤销",
		Pinned:      func(arguments map[string]any) bool { return arguments["requiresConfirmation"] == true },
		Description: "把同一任务需要确认的多个变更步骤合成一个计划，用户只确认一次，系统按顺序执行，任一步失败即停止后续步骤。适合「修改配置 → 重启服务 → 验证」或在多台主机上做同样的变更。每一步填写要调用的工具名和它的参数。变更之后应追加只读的验证步骤（如 host_exec 执行 systemctl is-active、curl -I、ss -lntp），它们在同一次确认里于变更后自动运行；变更之前的只读查询不要放进计划，先直接调用。混合计划最多 8 步。仅用 panel_api_call 和 panel_api_read 时最多 20 步，支持批量新增、修改、删除。每步 arguments 填 operation、pathParams、query、body，跨主机时每步明确 hostId。管理员自动模式下仅全部步骤均符合自动执行策略时直接执行。",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{
			"title": map[string]any{"type": "string", "description": "计划要达成的目标，一句话"},
			"steps": map[string]any{"type": "array", "maxItems": panelBatchLimit, "items": map[string]any{"type": "object", "properties": map[string]any{
				"tool":      map[string]any{"type": "string", "description": "需要确认的工具名，如 config_edit、host_service_action、host_exec"},
				"arguments": map[string]any{"type": "object", "description": "该工具的参数，与单独调用时相同"},
				"why":       map[string]any{"type": "string", "description": "这一步的目的"},
			}, "required": []string{"tool", "arguments"}}},
		}, "required": []string{"title", "steps"}},
		Risk: "L2",
		RiskFor: func(arguments map[string]any) string {
			steps, err := parse(arguments)
			if err != nil {
				return "L2"
			}
			risk := "L2"
			for _, step := range steps {
				if value := stepRisk(step); value > risk {
					risk = value
				}
			}
			return risk
		},
		Prepare: func(ctx context.Context, call LocalCall) (string, map[string]any, error) {
			steps, err := parse(call.Arguments)
			if err != nil {
				return "", nil, err
			}
			if call.Role != "admin" {
				return "", nil, ErrActionDenied
			}
			ctx = context.WithValue(ctx, singlePlanKey{}, len(steps) == 1)
			var summary strings.Builder
			title := clipRunes(strings.Join(strings.Fields(stringArgument(call.Arguments, "title")), " "), 160)
			if title == "" {
				title = "执行计划"
			}
			fmt.Fprintf(&summary, "计划：%s（共 %d 步，按顺序执行，失败即停止）", title, len(steps))
			prepared := make([]any, 0, len(steps))
			switching, ask := false, len(steps) > 1 && !interactiveAuto(ctx)
			for index, step := range steps {
				// Approval can be completed in a different run. Resolve each
				// workspace now, including read-only verification steps. A
				// future ws_create cannot supply an ID for this preview yet.
				if takesWorkspace(step.tool) && (workspaceOpenRequired(ctx) || switching && stringArgument(step.arguments, "workspaceId") == "") {
					return "", nil, fmt.Errorf("第 %d 步需要先打开目标工作区，再提交依赖它的操作", index+1)
				}
				switching = switching || step.tool.Name == "ws_create" || step.tool.Name == "ws_open"
				stepCtx := withToolWorkspace(ctx, step.arguments)
				step.arguments = pinWorkspace(stepCtx, step.tool, step.arguments)
				hostID := stepHost(step, call.HostID)
				actor := call
				actor.HostID = hostID
				required, err := s.planStepPolicy(stepCtx, actor, step)
				if err != nil {
					return "", nil, fmt.Errorf("step %d: %w", index+1, err)
				}
				ask = ask || required
				if step.tool.Name == "panel_api_read" && step.tool.Validate != nil {
					if err := step.tool.Validate(stepCtx, LocalCall{UserID: call.UserID, Role: call.Role, HostID: hostID, Arguments: step.arguments}); err != nil {
						return "", nil, fmt.Errorf("step %d: %w", index+1, err)
					}
				}
				stepSummary := step.tool.Name
				if step.tool.Summary != nil {
					stepSummary = step.tool.Summary(step.arguments)
				}
				if step.tool.Prepare != nil && !step.check {
					text, arguments, err := step.tool.Prepare(stepCtx, LocalCall{UserID: call.UserID, Role: call.Role, HostID: hostID, Arguments: step.arguments})
					if err != nil {
						return "", nil, fmt.Errorf("step %d (%s): %w", index+1, step.tool.Name, err)
					}
					if text != "" {
						stepSummary = text
					}
					if arguments != nil {
						step.arguments = pinWorkspace(stepCtx, step.tool, arguments)
						if stepHost(step, call.HostID) != hostID || ActiveWorkspace(withToolWorkspace(stepCtx, step.arguments)) != ActiveWorkspace(stepCtx) {
							return "", nil, fmt.Errorf("step %d: target changed during preview", index+1)
						}
						required, err := s.planStepPolicy(stepCtx, actor, step)
						if err != nil {
							return "", nil, fmt.Errorf("step %d: %w", index+1, err)
						}
						ask = ask || required
					}
				}
				if step.check {
					fmt.Fprintf(&summary, "\n\n第 %d 步 · 验证结果", index+1)
				} else {
					fmt.Fprintf(&summary, "\n\n第 %d 步 · %s", index+1, planStepLabel(step.tool.Name, stepRisk(step)))
				}
				if hostID != "" {
					fmt.Fprintf(&summary, " · %s", strings.Join(strings.Fields(hostID), " "))
				}
				step.why = clipRunes(strings.Join(strings.Fields(step.why), " "), 160)
				if step.why != "" {
					fmt.Fprintf(&summary, "\n目的：%s", step.why)
				}
				if view, _ := ctx.Value(panelPreviewKey{}).(*[]PanelPreviewStep); view != nil && step.tool.Name == "panel_api_call" {
					op := stringArgument(step.arguments, "operation")
					// The plan summary repeats the same operation and risk on
					// the first line for legacy clients.
					detail := strings.TrimPrefix(stepSummary, "面板操作："+op+" · "+stepRisk(step)+"\n")
					detail, warning := extractPreviewWarning(detail)
					*view = append(*view, PanelPreviewStep{Operation: op, HostID: hostID, Risk: stepRisk(step), Detail: detail, Warning: warning})
				}
				summary.WriteString("\n" + stepSummary)
				prepared = append(prepared, map[string]any{"tool": step.tool.Name, "arguments": step.arguments, "why": step.why})
			}
			if summary.Len() > 14000 {
				return "", nil, errors.New("计划超出完整预览上限，请拆分确认")
			}
			args := map[string]any{"title": title, "steps": prepared}
			if ask {
				args["requiresConfirmation"] = true
			}
			return summary.String(), args, nil
		},
		Run: func(ctx context.Context, call LocalCall) (any, error) {
			steps, err := parse(call.Arguments)
			if err != nil {
				return nil, err
			}
			if call.Role != "admin" || len(steps) > 1 && !interactiveAuto(ctx) && ctx.Value(approvedPlanKey{}) != true {
				return nil, ErrActionDenied
			}
			ctx = context.WithValue(ctx, singlePlanKey{}, len(steps) == 1)
			// Check every target again before the first write. Keep the per-step
			// checks below too, since a previous action can change policy.
			for index, step := range steps {
				if !interactiveAuto(ctx) && step.tool.Name != "panel_api_call" && step.tool.Name != "panel_api_read" {
					continue
				}
				stepCtx := withToolWorkspace(ctx, step.arguments)
				target := stepHost(step, call.HostID)
				actor := call
				actor.HostID = target
				actor.Arguments = step.arguments
				required, err := s.planStepPolicy(stepCtx, actor, step)
				if err != nil {
					return nil, fmt.Errorf("step %d: %w", index+1, err)
				}
				if required && ctx.Value(approvedPlanKey{}) != true {
					return nil, ErrActionDenied
				}
				if step.tool.Validate != nil {
					if err := step.tool.Validate(stepCtx, actor); err != nil {
						return nil, fmt.Errorf("step %d: %w", index+1, err)
					}
				}
			}
			results := make([]map[string]any, 0, len(steps))
			remaining := make([]map[string]any, 0, len(steps))
			retryable := true
			anyPending := false
			var failed error
			for index, step := range steps {
				entry := map[string]any{"step": index + 1, "tool": step.tool.Name, "hostId": stepHost(step, call.HostID), "risk": stepRisk(step)}
				if step.tool.Name == "panel_api_call" || step.tool.Name == "panel_api_read" {
					entry["operation"] = stringArgument(step.arguments, "operation")
				}
				if step.tool.Name != "panel_api_call" || stringArgument(step.arguments, "hostId") != "" {
					retryable = false
				}
				if ctx.Value(interactiveAutoKey{}) == true && AutoModeDisabled() && failed == nil {
					failed = ErrActionDenied
				}
				retrySpec := func() map[string]any {
					spec := map[string]any{"tool": step.tool.Name, "arguments": cleanRetryArguments(step.arguments)}
					if step.why != "" {
						spec["why"] = step.why
					}
					return spec
				}
				if failed != nil {
					entry["status"] = "skipped"
					results = append(results, entry)
					remaining = append(remaining, retrySpec())
					continue
				}
				hostID := stepHost(step, call.HostID)
				if step.check {
					entry["check"] = true
				}
				stepCtx := withToolWorkspace(ctx, step.arguments)
				actor := call
				actor.HostID = hostID
				required, policyErr := s.planStepPolicy(stepCtx, actor, step)
				if policyErr != nil {
					failed = fmt.Errorf("step %d: %w", index+1, policyErr)
				} else if required && ctx.Value(approvedPlanKey{}) != true {
					failed = fmt.Errorf("step %d requires confirmation", index+1)
				} else if value, err, change := s.runPlanStep(stepCtx, step.tool, step.check, LocalCall{UserID: call.UserID, Role: call.Role, HostID: hostID, ConversationID: call.ConversationID, Arguments: step.arguments}); err != nil {
					failed = fmt.Errorf("step %d (%s): %w", index+1, step.tool.Name, err)
				} else {
					entry["status"] = "success"
					entry["result"] = boundedToolResult(compactStepResult(value), 3000)
					for key, item := range change {
						entry[key] = item
					}
					if reason := planStepBlocked(step.tool.Name, value, change); reason != "" {
						if step.tool.Name == "panel_api_call" {
							if result, ok := value.(map[string]any); ok && result["taskStatus"] == nil && (fmt.Sprint(result["status"]) == "202" || reason == "后台任务未确认成功" || reason == "任务仍在执行") {
								entry["pending"] = true
								entry["verified"] = false
								entry["verification"] = "后台受理，需查询任务终态"
								anyPending = true
								if taskID := extractReceiptTaskID(result); taskID != "" {
									entry["taskId"] = taskID
								}
							}
						}
						failed = fmt.Errorf("第 %d 步（%s）%s。后续步骤已停止，请先核对回执，勿重放已执行的操作", index+1, step.tool.Name, reason)
					}
				}
				if failed != nil {
					entry["status"] = "failed"
					entry["error"] = redact(failed.Error(), "")
					// A failed write may have taken effect. Only skipped items are safe to present again.
				}
				results = append(results, entry)
			}
			out := map[string]any{"steps": results}
			// Only offer a safe retry-remaining spec when at least one step has
			// been skipped, no uncertain async task is still pending, and
			// no remaining step carries sensitive fields that should stay off
			// stored transcript receipts.
			if failed != nil && !anyPending && retryable && len(remaining) > 0 && !containsSensitiveArg(remaining) {
				out["remaining"] = map[string]any{
					"title": clipRunes(strings.Join(strings.Fields(stringArgument(call.Arguments, "title")), " "), 120),
					"steps": remaining, "hostId": call.HostID,
				}
			}
			return out, failed
		},
	}
}

// A tool can return a valid receipt for an unsuccessful operation. Keep
// that receipt, but don't run dependent steps before the outcome is known.
func planStepBlocked(name string, value any, change map[string]any) string {
	if verified, ok := verifiedResult(change); ok && !verified {
		return "变更验收未通过"
	}
	result, _ := value.(map[string]any)
	if name == "panel_verify_action" {
		passed := false
		switch v := value.(type) {
		case interface{ VerificationPassed() bool }:
			passed = v.VerificationPassed()
		case map[string]any:
			passed, _ = v["passed"].(bool)
		}
		if !passed {
			return "探针验收未通过"
		}
	}
	if reason := planReceiptIssue(name, result); reason != "" {
		return reason
	}
	if name == "panel_api_call" || name == "panel_api_read" {
		if result == nil || result["ok"] != true {
			return "接口没有返回成功状态"
		}
		if status := fmt.Sprint(result["status"]); result["status"] != nil && (len(status) != 3 || status[0] != '2') {
			return "接口没有返回成功状态"
		}
		if fmt.Sprint(result["status"]) == "202" {
			return "后台任务未确认成功"
		}
		if body, ok := result["result"].(map[string]any); ok {
			if reason := planReceiptIssue(name, body); reason != "" {
				return reason
			}
			if name == "panel_api_call" {
				if reason := panelTaskIssue(body); reason != "" {
					return reason
				}
			}
			for _, key := range []string{"results", "items"} {
				rows, _ := body[key].([]any)
				for _, row := range rows {
					item, ok := row.(map[string]any)
					if !ok {
						continue
					}
					if name == "panel_api_call" {
						if reason := panelTaskIssue(item); reason != "" {
							return reason
						}
					}
					if name == "panel_api_call" || item["taskId"] != nil || item["jobId"] != nil || item["pending"] == true {
						if reason := planReceiptIssue(name, item); reason != "" {
							return reason
						}
					}
				}
			}
		}
	}
	return ""
}

// Some handlers return HTTP 200 and a nested task. An empty object is
// also used for synchronous Docker operations, so ignore that sentinel.
func panelTaskIssue(receipt map[string]any) string {
	for _, key := range []string{"task", "job", "run", "deployment", "restore", "upgrade", "drill", "transfer"} {
		raw := receipt[key]
		if raw == nil || raw == "" {
			continue
		}
		task, ok := raw.(map[string]any)
		if !ok && key != "task" && key != "job" {
			continue
		}
		if !ok {
			return "后台任务未确认成功"
		}
		if len(task) == 0 {
			continue
		}
		if reason := planReceiptIssue("panel_api_call", task); reason != "" {
			return reason
		}
		status := strings.ToLower(firstNonEmpty(stringArgument(task, "status"), stringArgument(task, "state")))
		// Resource objects like restore/upgrade/drill/transfer without any status
		// or task markers may be synchronous summaries; only require a terminal
		// status on task/job/run/deployment or when an async state is present.
		if status == "" && (key == "restore" || key == "upgrade" || key == "drill" || key == "transfer") {
			if task["pending"] != true && task["queued"] != true && stringArgument(task, "taskId") == "" && stringArgument(task, "jobId") == "" {
				continue
			}
		}
		switch status {
		case "success", "succeeded", "completed", "done", "passed":
		case "finished":
			if task["exitCode"] == nil && task["success"] != true {
				return "后台任务未确认成功"
			}
		default:
			return "后台任务未确认成功"
		}
	}
	return ""
}

func extractPreviewWarning(detail string) (string, string) {
	lines := strings.Split(detail, "\n")
	kept := make([]string, 0, len(lines))
	warnings := make([]string, 0, 2)
	for _, line := range lines {
		if strings.HasPrefix(line, "危险提示：") {
			if w := strings.TrimSpace(strings.TrimPrefix(line, "危险提示：")); w != "" {
				warnings = append(warnings, w)
			}
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n"), strings.Join(warnings, "；")
}

func extractReceiptTaskID(result map[string]any) string {
	candidates := []map[string]any{result}
	if body, ok := result["result"].(map[string]any); ok {
		candidates = append(candidates, body)
		for _, key := range []string{"task", "job", "run", "deployment", "restore", "upgrade", "drill", "transfer"} {
			if nested, ok := body[key].(map[string]any); ok {
				candidates = append(candidates, nested)
			}
		}
	}
	for _, obj := range candidates {
		for _, key := range []string{"taskId", "jobId", "runId", "deploymentId", "restoreId", "drillId", "transferId"} {
			if id := strings.TrimSpace(stringArgument(obj, key)); id != "" {
				return id
			}
		}
		if _, hasStatus := obj["status"]; hasStatus {
			if id := strings.TrimSpace(stringArgument(obj, "id")); id != "" {
				return id
			}
		}
	}
	return ""
}

// An acknowledgement of a background launch is not evidence of completion.
// Leave the id in the receipt so a later read can determine what happened.
func planReceiptIssue(name string, result map[string]any) string {
	if result["verified"] == false {
		return "结果未通过验收"
	}
	if result["truncated"] == true || result["complete"] == false && (name == "panel_api_read" || name == "panel_api_call") {
		return "回执不完整"
	}
	if result["ok"] == false || result["success"] == false || result["passed"] == false || result["timedOut"] == true {
		return "操作返回失败"
	}
	if exit, ok := result["exitCode"]; ok && fmt.Sprint(exit) != "0" {
		return "命令未成功"
	}
	if result["pending"] == true || result["queued"] == true {
		return "任务仍在执行"
	}
	status := strings.ToLower(firstNonEmpty(stringArgument(result, "status"), stringArgument(result, "state")))
	switch status {
	case "failed", "failure", "cancelled", "canceled", "timeout", "timed_out", "error", "rejected":
		return "操作返回失败"
	case "waiting_confirmation", "pending_approval", "pending", "queued", "in_progress", "verifying", "restoring", "upgrading":
		return "任务仍在执行"
	}
	if name == "k8s_release" && status == "promoted" {
		return ""
	}
	if name == "backup_drill_run" && result["ok"] == true && (status == "passed" || status == "success") {
		return ""
	}
	if stringArgument(result, "jobId") != "" || stringArgument(result, "taskId") != "" || stringArgument(result, "restoreId") != "" || stringArgument(result, "deploymentId") != "" || name == "k8s_build_run" || name == "k8s_release" || name == "backup_drill_run" || name == "blueprint_run" || name == "backup_run_policy" && result["pending"] != false {
		switch status {
		case "success", "succeeded", "completed", "done":
			return ""
		case "finished":
			if result["exitCode"] != nil || result["success"] == true {
				return ""
			}
		case "stopped":
			if name == "host_job_stop" {
				return ""
			}
		case "running", "starting", "started":
			return "任务仍在执行"
		}
		return "后台任务未确认成功"
	}
	return ""
}

// compactStepResult drops the diff (already shown on the confirmation card)
// so the fields that matter afterwards, such as a backup path, survive the
// size limit.
func compactStepResult(value any) any {
	result, ok := value.(map[string]any)
	if !ok {
		return value
	}
	out := make(map[string]any, len(result))
	for key, item := range result {
		if key != "diff" {
			out[key] = item
		}
	}
	return out
}

// runPlanStep runs one approved step. A step that changes something is
// checked and recorded like any other change, so it can be undone alone.
func (s *Service) runPlanStep(ctx context.Context, tool LocalTool, check bool, call LocalCall) (any, error, map[string]any) {
	if check || tool.ReadOnly || (tool.NeedsConfirm != nil && !tool.NeedsConfirm(call.Arguments)) {
		value, err := tool.Run(ctx, call)
		return value, err, nil
	}
	risk := tool.Risk
	if tool.RiskFor != nil {
		risk = tool.RiskFor(call.Arguments)
	}
	return s.applyChange(ctx, tool, call, "", risk, "plan")
}
