package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/mcp"
)

// Automatic plans may stop after a successful write. Keep their bounded
// receipts in the failure event so the next turn can reconcile the changes.
func failedToolContent(name string, result any, err error, safeDetail string) map[string]any {
	out := map[string]any{"error": "MCP tool invocation failed", "errorCode": mcp.ErrorCode(err), "detail": truncate(safeDetail, 300), "status": "failed"}
	if isPlanTool(name) {
		if obj, ok := result.(map[string]any); ok && obj["steps"] != nil {
			out["steps"] = mcp.FilterSensitive(obj["steps"])
			if obj["remaining"] != nil {
				out["remaining"] = obj["remaining"]
			}
		}
	}
	return out
}

func providerSafeToolContent(value any) any {
	if object, ok := value.(map[string]any); ok {
		copyValue := make(map[string]any, len(object))
		for key, item := range object {
			if key == "remaining" || strings.EqualFold(strings.TrimSpace(key), "confirmationToken") || key == "preview" && object["tool"] == panelBatchName && object["status"] == "confirmation_required" {
				continue
			}
			copyValue[key] = item
		}
		return copyValue
	}
	return value
}

// compactToolMessages shortens earlier tool results in place, keeping a
// prefix and telling the model the full result was already shown.
func compactToolMessages(messages []map[string]any, limit int) {
	for _, message := range messages {
		if message["role"] != "tool" {
			continue
		}
		content, ok := message["content"].(string)
		if !ok || len(content) <= limit {
			continue
		}
		if summary, ok := compactDelegation(content, limit); ok {
			message["content"] = summary
			continue
		}
		cut := limit
		for cut > 0 && !utf8.RuneStart(content[cut]) {
			cut--
		}
		encoded, _ := json.Marshal(map[string]any{"compacted": true, "preview": content[:cut], "originalBytes": len(content), "note": "Earlier tool result, shortened to save tokens; rerun the tool if the full output is needed."})
		message["content"] = string(encoded)
	}
}

// maxToolEvidence bounds one tool result sent to the model: every later round
// carries it again.
const maxToolEvidence = 6000

// toolEvidenceLimit is how much of one tool's result the model gets. A file
// or page it is about to change has to arrive whole: cut at a few KB, the
// model could not edit the code it was shown and gave up.
func toolEvidenceLimit(name string) int {
	switch name {
	case "project_read", "config_read", "web_fetch", "browser_snapshot", "browser_console", "code_read":
		return 48000
	case "host_exec", "host_query", "host_service_logs", "host_job_status", "file_browse", "term_open", "term_send", "term_read", "host_diagnose", "ws_summary":
		return 16000
	// panel_api_read pages a list to fit 14 KiB itself and says whether more
	// is left; cutting it again here would hide that (audit F-04).
	case "panel_api_read", "panel_api_call", "panel_api_catalog", "panel_module_map", planToolName, panelBatchName:
		return 16000
	}
	return maxToolEvidence
}

func boundedToolResult(value any, limit int) any {
	if limit <= 0 {
		limit = 12000
	}
	encoded, err := marshalPlain(value)
	if err != nil || len(encoded) <= limit {
		return value
	}
	if object, ok := value.(map[string]any); ok {
		if result, ok := boundedDelegation(object, limit); ok {
			return result
		}
	}
	// Cutting the one long text field keeps the rest readable as it was; a
	// cut through the encoded JSON hands the model escaped fragments.
	if clipped, ok := clipLongestText(value, limit); ok {
		return clipped
	}
	// Keep the marker machine-readable and make it explicit to the model that
	// the evidence is incomplete; never silently present a prefix as a full
	// command/log result.
	return map[string]any{"truncated": true, "complete": false, "output": truncate(string(encoded), limit), "originalBytes": len(encoded), "note": "结果过大，只显示了开头，内容不完整；不能据此判断某项不存在。能分页的工具请分页读取。"}
}

// invokeTool keeps AI writes in the human-confirmed plan path. A provider can
// request a mutating tool, but it can never self-approve it by sending
// confirm=true; the browser receives a short-lived plan token instead.
func (s *Service) invokeToolDirect(ctx context.Context, userID string, input ChatRequest, toolName string, arguments map[string]any, tools []MCPTool) (any, error, MCPConfirmation) {
	for _, tool := range tools {
		if tool.Name != toolName {
			continue
		}
		if diagnosticRun(input) && !diagnosticRead(tool) {
			return nil, errHeadlessChange, MCPConfirmation{}
		}
		// The host access table applies before anything runs or is planned.
		change := !tool.ReadOnly
		if tool.local != nil {
			change = !tool.local.ReadOnly
			if tool.local.NeedsConfirm != nil {
				change = tool.local.NeedsConfirm(arguments)
			}
		}
		if err := s.CheckHostAccess(ctx, toolHosts(arguments, input.HostID, tool.local == nil || hostBound(tool.Parameters)), change); err != nil {
			return nil, err, MCPConfirmation{}
		}
		if tool.local != nil {
			input.UserID = userID
			if needsPanelInventory(toolName) {
				ctx = withPanelInventory(ctx, tools, input)
			}
			return s.invokeLocal(ctx, input, *tool.local, arguments)
		}
		if s.mcp.Invoke == nil {
			return nil, mcp.ErrToolMissing, MCPConfirmation{}
		}
		// Host-bound MCP tools run against the selected host. A model may
		// name another host explicitly; the MCP gateway re-authorizes it.
		hostID := input.HostID
		if override := stringArgument(arguments, "hostId"); override != "" {
			hostID = override
			delete(arguments, "hostId")
		}
		if tool.ReadOnly {
			value, err := s.mcp.Invoke(ctx, userID, input.UserRole, hostID, toolName, arguments)
			return value, err, MCPConfirmation{}
		}
		if input.PermissionMode == PermissionPlan {
			return nil, errPlanModeChange, MCPConfirmation{}
		}
		if input.SubAgent != nil {
			return nil, errSubAgentChange, MCPConfirmation{}
		}
		if input.Headless {
			return nil, errHeadlessChange, MCPConfirmation{}
		}
		if s.mcp.Plan == nil {
			// Mutations must fail closed when the confirmation planner is not
			// wired. A provider-supplied confirm flag is never an approval.
			return nil, mcp.ErrConfirmation, MCPConfirmation{}
		}
		plan, err := s.mcp.Plan(ctx, userID, input.UserRole, hostID, toolName, arguments)
		if plan.Source == "" {
			plan.Source = "mcp"
		}
		if plan.Token != "" && strings.TrimSpace(plan.Summary) == "" {
			plan.Summary = mcpPlanSummary(toolName, arguments)
		}
		decision := ruleDecisionFrom(ctx)
		if err == nil && plan.Token != "" && decision != RuleAsk && (autoApproved(input, plan.Risk) || decision == RuleAllow && !isL3(plan.Risk)) {
			value, runErr := s.mcp.Invoke(ctx, userID, input.UserRole, hostID, toolName, map[string]any{"confirmationToken": plan.Token})
			if input.OnAutoAction != nil {
				input.OnAutoAction(toolName, hostID, plan.Summary, runErr)
			}
			return markAutoApproved(value), runErr, MCPConfirmation{}
		}
		return nil, err, plan
	}
	return nil, mcp.ErrToolMissing, MCPConfirmation{}
}

func verifiedResult(value any) (bool, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return false, false
	}
	verified, ok := object["verified"].(bool)
	return verified, ok
}

func pendingResult(value any) bool {
	object, ok := value.(map[string]any)
	if !ok {
		return false
	}
	pending, _ := object["pending"].(bool)
	_, taskOK := object["taskId"].(string)
	return pending && taskOK
}

func taskCompleted(value any) (bool, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return false, false
	}
	if status, ok := object["status"].(string); ok && status != "" {
		return status == "success" || status == "completed", status == "success" || status == "completed" || status == "failed" || status == "cancelled"
	}
	task, ok := object["task"].(map[string]any)
	if !ok {
		return false, false
	}
	status, _ := task["status"].(string)
	if status == "" {
		return false, false
	}
	return status == "success" || status == "completed", true
}
func providerToolDescription(tool MCPTool) string {
	description := strings.TrimSpace(tool.Description)
	if tool.ReadOnly {
		return description + " [safety=L1 read-only]"
	}
	return description + " [safety=" + strings.TrimSpace(tool.Risk) + "; server confirmation required]"
}

func systemPrompt(reasoning bool) string {
	if reasoning {
		return agentSystemPrompt() + "\n9. 深入推理：列出关键证据链后再下结论。"
	}
	return agentSystemPrompt()
}
func sqlInt64(value int64) sql.NullInt64 { return sql.NullInt64{Int64: value, Valid: true} }

func providerEndpoint(raw string, allowHTTP, allowPrivate bool) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", ErrProviderUnavailable
	}
	if parsed.Scheme != "https" && !(allowHTTP && parsed.Scheme == "http") {
		return "", errors.New("AI endpoint must use HTTPS")
	}
	host := parsed.Hostname()
	private, lookupErr := isPrivateHost(host)
	if host == "" || lookupErr != nil || (private && !allowPrivate) {
		return "", errors.New("AI endpoint cannot target a private address")
	}
	if parsed.Path == "" || parsed.Path == "/" {
		parsed.Path = "/v1/chat/completions"
	} else if !strings.HasSuffix(parsed.Path, "/chat/completions") {
		parsed.Path = strings.TrimRight(parsed.Path, "/") + "/chat/completions"
	}
	return parsed.String(), nil
}

func isPrivateHost(host string) (bool, error) {
	if net.ParseIP(host) != nil {
		return isPrivateIP(net.ParseIP(host)), nil
	}
	addresses, err := net.LookupIP(host)
	if err != nil {
		return false, err
	}
	for _, address := range addresses {
		if isPrivateIP(address) {
			return true, nil
		}
	}
	return false, nil
}

func isPrivateIP(address net.IP) bool {
	if address == nil {
		return true
	}
	if address.IsLoopback() || address.IsPrivate() || address.IsLinkLocalUnicast() || address.IsUnspecified() {
		return true
	}
	return address.IsLinkLocalMulticast()
}

// mcpPlanSummary renders a structured MCP mutation for the confirmation
// card, so the operator sees what will change (file.write: path and content)
// rather than only the tool name.
func mcpPlanSummary(toolName string, arguments map[string]any) string {
	keys := make([]string, 0, len(arguments))
	for key := range arguments {
		switch key {
		case "confirm", "strongConfirm", "confirmationToken", "hostId":
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	title := toolName
	if target, ok := arguments["path"].(string); ok && target != "" {
		title += " " + target
	}
	lines := []string{title}
	for _, key := range keys {
		value := arguments[key]
		text, ok := value.(string)
		if !ok {
			encoded, _ := json.Marshal(value)
			text = string(encoded)
		}
		if key == "data" || key == "content" {
			if text == "" {
				text = "（空文件）"
			} else if runes := []rune(text); len(runes) > 400 {
				text = string(runes[:400]) + fmt.Sprintf("…（共 %d 字符）", len(runes))
			}
			lines = append(lines, key+"：\n"+text)
			continue
		}
		if runes := []rune(text); len(runes) > 200 {
			text = string(runes[:200]) + "…"
		}
		lines = append(lines, key+"："+text)
	}
	return redact(strings.Join(lines, "\n"), "")
}

// emitUsage tells the client what this turn used, from the provider's report
// or, when it reported nothing, an estimate.
func (s *Service) emitUsage(ctx context.Context, output io.Writer) {
	meter := meterFrom(ctx)
	prompt, completion, total, reported := meter.Totals()
	if total <= 0 {
		return
	}
	_ = writeEvent(output, streamEvent{Type: "usage", Result: map[string]any{"promptTokens": prompt, "completionTokens": completion, "totalTokens": total, "cachedTokens": meter.Cached(), "estimated": !reported}})
}
