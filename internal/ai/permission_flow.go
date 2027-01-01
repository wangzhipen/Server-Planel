package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// How a tool call passes the rule table and the hooks (DA6), around the
// confirmation logic in invokeToolDirect and invokeLocal.

type ruleDecisionKey struct{}

func withRuleDecision(ctx context.Context, decision string) context.Context {
	return context.WithValue(ctx, ruleDecisionKey{}, decision)
}

// ruleDecisionFrom is what the rule table said about the call in progress.
func ruleDecisionFrom(ctx context.Context) string {
	decision, _ := ctx.Value(ruleDecisionKey{}).(string)
	return decision
}

func isL3(risk string) bool { return strings.EqualFold(strings.TrimSpace(risk), "L3") }

// ruleSourceLabel names a rule's layer for the model and the user.
func ruleSourceLabel(source string) string {
	switch source {
	case RuleFromSystem:
		return "管理员设置的"
	case RuleFromWorkspace:
		return "这个工作区的"
	case RuleFromFile:
		return "工作区设置文件里的"
	}
	return "你自己的"
}

// invokeTool runs a tool call: the rule table first (deny stops it here),
// then pre_tool hooks, then the call with its confirmation, then post_tool
// hooks on what it returned.
func (s *Service) invokeTool(ctx context.Context, userID string, input ChatRequest, toolName string, arguments map[string]any, tools []MCPTool) (any, error, MCPConfirmation) {
	// Check before withToolWorkspace: an argument must not select the
	// workspace whose rules and hooks will decide this delegated call.
	if err := checkDelegatedTarget(ctx, input, toolName, arguments); err != nil {
		return nil, err, MCPConfirmation{}
	}
	if toolName == planPresentName {
		return s.invokeToolDirect(ctx, userID, input, toolName, arguments, tools)
	}
	if input.UserID == "" {
		input.UserID = userID
	}
	if workspaceOpenRequired(ctx) {
		for _, t := range tools {
			if t.Name == toolName && t.local != nil && takesWorkspace(*t.local) {
				return nil, fmt.Errorf("尚未打开用户指定的主机项目，请先用 ws_open 核对项目根目录"), MCPConfirmation{}
			}
		}
	}
	// A call on a workspace (one the AI opened itself included) follows that
	// workspace's rules and runs its hooks.
	ctx = withToolWorkspace(ctx, arguments)
	decision, rule := s.permissionDecision(ctx, input, toolName, arguments)
	if decision == RuleDeny {
		return nil, fmt.Errorf("%s权限规则 %s 不允许这次调用；换一种不违反规则的做法，或请用户调整规则", ruleSourceLabel(rule.Source), rule.Text()), MCPConfirmation{}
	}
	ctx = withRuleDecision(ctx, decision)
	input.UserID = userID
	toolInput := toolInputJSON(arguments)
	if results := s.runHooks(ctx, HookPreTool, toolName, map[string]string{"SP_TOOL_INPUT": toolInput}); len(results) > 0 {
		if blocked, ok := hookBlock(results); ok {
			return nil, errHookBlocked{reason: blocked.Output}, MCPConfirmation{}
		}
	}
	value, err, confirmation := s.invokeToolDirect(ctx, userID, input, toolName, arguments, tools)
	if confirmation.Token != "" {
		if confirmation.Rule == nil && !confirmation.AdminApproval && toolName != "panel_api_call" && !isPlanTool(toolName) {
			confirmation.Rule = ruleOffer(ctx, toolName, arguments)
		}
		return value, err, confirmation
	}
	if err == nil && toolName == "ws_open" {
		adoptOpenedWorkspace(ctx, value)
	}
	if err == nil {
		if results := s.runHooks(ctx, HookPostTool, toolName, map[string]string{"SP_TOOL_INPUT": toolInput, "SP_TOOL_OUTPUT": toolInputJSONValue(value)}); len(results) > 0 {
			value = withHookOutput(value, results)
		}
	}
	return value, err, confirmation
}

// The parent can select several targets for task_fanout. Each run can
// address only its own host, and only project agents inherit a workspace.
func checkDelegatedTarget(ctx context.Context, input ChatRequest, tool string, args map[string]any) error {
	fanout := input.Headless && input.ContextType == "ai-fanout"
	diagnostic := diagnosticRun(input)
	if input.SubAgent == nil && !fanout && !diagnostic && tool != agentToolName {
		return nil
	}
	workspace := ActiveWorkspace(ctx)
	if fanout || diagnostic {
		workspace = ""
	}
	host := strings.TrimSpace(input.HostID)
	if (fanout || diagnostic || input.SubAgent != nil) && outsideDelegation(tool, host != "", workspace != "") {
		return fmt.Errorf("全局查询或工作区切换请交给主助手，子任务仅处理已分配的目标")
	}
	check := func(values map[string]any) error {
		if id, ok := values["workspaceId"]; ok && id != nil && id != "" && id != workspace {
			return fmt.Errorf("子任务只能使用当前项目，请由主助手先选择工作区")
		}
		if id, ok := values["hostId"]; ok && id != nil && id != "" && id != host {
			return fmt.Errorf("子任务只能使用分配的主机")
		}
		if ids := values["hostIds"]; ids != nil {
			list, ok := ids.([]any)
			if !ok {
				return fmt.Errorf("子任务只能使用分配的主机")
			}
			for _, id := range list {
				if id != host || host == "" {
					return fmt.Errorf("子任务只能使用分配的主机")
				}
			}
		}
		return nil
	}
	if err := check(args); err != nil {
		return err
	}
	if tool == "panel_api_read" || tool == "panel_api_call" {
		for _, key := range []string{"pathParams", "query", "body"} {
			values, _ := args[key].(map[string]any)
			if err := check(values); err != nil {
				return err
			}
		}
	}
	return nil
}

func toolInputJSONValue(value any) string {
	encoded, err := marshalPlain(value)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// withHookOutput adds what post_tool hooks printed to a tool's result.
func withHookOutput(value any, results []HookResult) any {
	report := hookReport(results)
	if object, ok := value.(map[string]any); ok {
		marked := make(map[string]any, len(object)+1)
		for key, item := range object {
			marked[key] = item
		}
		marked["hooks"] = report
		return marked
	}
	return map[string]any{"result": value, "hooks": report}
}

// hookEvent is what the page shows about hooks that ran.
func hookEvent(event string, results []HookResult) map[string]any {
	items := make([]map[string]any, 0, len(results))
	for _, result := range results {
		item := map[string]any{"command": result.Hook.Command, "source": result.Hook.Source, "exitCode": result.ExitCode, "ms": result.Millis}
		if result.Output != "" {
			item["output"] = result.Output
		}
		if result.Error != "" {
			item["error"] = result.Error
		}
		if result.TimedOut {
			item["timedOut"] = true
		}
		if result.Blocked() {
			item["blocked"] = true
		}
		items = append(items, item)
	}
	return map[string]any{"event": event, "hooks": items}
}

// messageHooks runs the user_message hooks for a new message: a hook may stop
// it (exit 2), and what they print is added to what the model reads.
func (s *Service) messageHooks(ctx context.Context, output io.Writer, input ChatRequest) (string, error) {
	if input.Headless || input.SubAgent != nil || len(input.ConfirmActions) > 0 || len(input.ClientResults) > 0 || len(input.Messages) == 0 {
		return "", nil
	}
	prompt := input.Messages[len(input.Messages)-1].Content
	results := s.runHooks(ctx, HookUserMessage, "", map[string]string{"SP_PROMPT": prompt})
	if len(results) == 0 {
		return "", nil
	}
	_ = writeEvent(output, streamEvent{Type: "status", Status: "hooks_ran", RequestID: requestID(ctx), Result: hookEvent(HookUserMessage, results)})
	if blocked, ok := hookBlock(results); ok {
		return "", ErrMessageBlocked{Reason: blocked.Output}
	}
	var section strings.Builder
	for _, result := range results {
		if result.Output == "" {
			continue
		}
		if section.Len() == 0 {
			section.WriteString("\n\n## 工作区 hook 的输出（用户发这条消息时运行）\n")
		}
		section.WriteString("$ " + result.Hook.Command + "\n" + result.Output + "\n")
	}
	return section.String(), nil
}

// runEndHooks runs the run_end hooks when a run completed and shows what
// they printed.
func (s *Service) runEndHooks(ctx context.Context, output io.Writer) {
	results := s.runHooks(ctx, HookRunEnd, "", nil)
	if len(results) > 0 && output != nil {
		_ = writeEvent(output, streamEvent{Type: "status", Status: "hooks_ran", RequestID: requestID(ctx), Result: hookEvent(HookRunEnd, results)})
	}
}

// withToolWorkspace makes the workspace a call names the active one for its
// rules and hooks.
func withToolWorkspace(ctx context.Context, arguments map[string]any) context.Context {
	id := strings.TrimSpace(stringArgument(arguments, "workspaceId"))
	if id == "" || id == ActiveWorkspace(ctx) {
		return ctx
	}
	ctx = WithActiveWorkspace(ctx, id)
	if scope := hookScopeFrom(ctx); scope != nil {
		copied := *scope
		copied.workspaceID = id
		ctx = withHookScope(ctx, &copied)
	}
	return ctx
}

// adoptOpenedWorkspace: a run without a workspace that opens one runs that
// workspace's message and run-end hooks from then on.
func adoptOpenedWorkspace(ctx context.Context, value any) {
	scope := hookScopeFrom(ctx)
	if scope == nil || scope.workspaceID != "" {
		return
	}
	var opened struct {
		Workspace struct {
			ID string `json:"id"`
		} `json:"workspace"`
	}
	if json.Unmarshal([]byte(toolInputJSONValue(value)), &opened) == nil && opened.Workspace.ID != "" {
		scope.workspaceID = opened.Workspace.ID
	}
}
