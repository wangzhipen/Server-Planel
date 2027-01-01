package ai

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Every tool schema sent to the model is read again on every round, and the
// schemas dominate the prompt. The everyday tools go with each request; the
// rest are named in one line and loaded when the model asks for them.

const findToolsName = "find_tools"

type panelToolsOnlyKey struct{}

// PanelToolsOnly tells the panel toolset to skip external and personal MCP
// discovery. It is set only while assembling a focused first catalogue.
func PanelToolsOnly(ctx context.Context) bool {
	only, _ := ctx.Value(panelToolsOnlyKey{}).(bool)
	return only
}

type runCatalogue struct {
	tools []MCPTool
	load  func() []MCPTool
}

// Listing the MCP bridge can trigger live inventory, monitoring and Docker
// probes. When a selected host has the dedicated tool already, do that work
// only if this run asks for another capability. Both paths use the same
// memory setting, mode filters and actor-specific catalogue.
func (s *Service) runTools(ctx context.Context, input ChatRequest, useMemory bool) runCatalogue {
	filter := func(tools []MCPTool) []MCPTool {
		if !useMemory {
			tools = slices.DeleteFunc(tools, func(tool MCPTool) bool { return tool.Name == "memory_save" })
		}
		if input.Headless {
			tools = headlessTools(tools, input.Autonomy == HeadlessConfirm || input.Autonomy == HeadlessAuto)
		}
		if diagnosticRun(input) {
			tools = slices.DeleteFunc(tools, func(t MCPTool) bool { return !diagnosticRead(t) })
		}
		if (input.Headless && input.ContextType == "ai-fanout") || input.SubAgent != nil {
			tools = slices.DeleteFunc(tools, func(t MCPTool) bool {
				return outsideDelegation(t.Name, input.HostID != "", ActiveWorkspace(ctx) != "")
			})
		}
		if input.SubAgent != nil {
			tools = subAgentTools(tools, input.SubAgent)
		}
		if input.PermissionMode == PermissionPlan {
			tools = planModeTools(tools)
		}
		return selectNamedReadOnlyTool(input, tools)
	}
	load := sync.OnceValue(func() []MCPTool {
		localCtx := ctx
		if diagnosticRun(input) {
			localCtx = context.WithValue(ctx, panelToolsOnlyKey{}, true)
		}
		return filter(append(s.localTools(localCtx, input), s.availableTools(ctx, input.UserID, input)...))
	})
	// Sub-agents use headless execution but share the parent's selected
	// project. A batch of local reads shouldn't discover every MCP server
	// once per child. Keep autonomous runs on the full catalogue.
	if s.local != nil && (!input.Headless || input.SubAgent != nil) && !actionResultTurn(input) && len(input.Messages) > 0 {
		text := requestToolIntent(input.Messages[len(input.Messages)-1].Content)
		scope := input
		if scope.WorkspaceID == "" {
			scope.WorkspaceID = ActiveWorkspace(ctx)
		}
		focus := taskTools(scope, text)
		if (scope.HostID != "" || scope.WorkspaceID != "" || focus["panel_module_map"]) && len(focus) > 0 && !mentions(text, "mcp", "必须调用", "must call", ExternalToolPrefix, "v8_", "linux.", "docker.", "service.", "software.", "file.") {
			local := filter(s.localTools(context.WithValue(ctx, panelToolsOnlyKey{}, true), input))
			for _, tool := range local {
				if focus[tool.Name] {
					return runCatalogue{tools: local, load: load}
				}
			}
		}
	}
	return runCatalogue{tools: load()}
}

// The model can either look up a missing schema or name a tool directly.
// Expand once before resolving such calls, including JSON compatibility mode.
func (c *runCatalogue) expand(name string, known bool, arguments map[string]any) bool {
	if c.load == nil || known && name != findToolsName {
		return false
	}
	if name == findToolsName {
		query := strings.TrimSpace(stringArgument(arguments, "query"))
		for _, tool := range c.tools {
			if exactToolName(tool.Name, query) {
				return false
			}
		}
	}
	c.tools, c.load = c.load(), nil
	return true
}

var everydayTools = map[string]bool{
	"host_exec": true, "host_query": true, "host_metrics": true, "host_metrics_history": true,
	"host_diagnose": true, "host_service_logs": true, "host_service_action": true, "host_docker": true,
	"config_read": true, "config_edit": true, "config_restore": true, "file_browse": true, "file_manage": true,
	"host_job_start": true, "host_job_status": true, "plan_submit": true, "list_hosts": true, "panel_overview": true,
	"list_alerts": true, "list_tasks": true, "recent_changes": true, "memory_save": true, "knowledge_search": true,
	"web_search": true, "web_fetch": true, "project_write": true, "project_read": true, "project_deploy": true,
	"ui_link": true, "manual_search": true, "host_profile": true,
	"panel_module_map": true, "panel_automation_plan": true,
	"panel_workflow_manage": true, "panel_verify_action": true,
	"panel_world_model": true, "panel_incident_investigate": true, "panel_trace_to_eval": true,
	"panel_api_catalog": true, "panel_api_read": true, "panel_api_call": true,
}

// splitTools separates the tools sent up front from those loaded on request.
// Tools the conversation explicitly narrowed to are all kept.
func splitTools(tools []MCPTool) (everyday, deferred []MCPTool) {
	if len(tools) <= len(everydayTools) {
		return tools, nil
	}
	for _, tool := range tools {
		if everydayTools[tool.Name] {
			everyday = append(everyday, tool)
		} else {
			deferred = append(deferred, tool)
		}
	}
	if len(everyday) == 0 {
		return tools, nil
	}
	return everyday, deferred
}

func toolGroups(deferred []MCPTool) string {
	groups := map[string]bool{}
	for _, tool := range deferred {
		name := tool.Name
		if index := strings.IndexAny(name, "_."); index > 0 {
			name = name[:index]
		}
		groups[name] = true
	}
	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	sort.Strings(names)
	// Avoid letting a long list of extension names consume the discovery
	// budget. Exact-name lookup still searches the full allowed catalogue.
	if len(names) > 48 {
		names = names[:48]
	}
	return clipRunes(strings.Join(names, "、"), 256)
}

// findToolsDefinition is the one tool that reaches the others.
func findToolsDefinition(deferred []MCPTool) map[string]any {
	return map[string]any{"type": "function", "function": map[string]any{
		"name":        findToolsName,
		"description": "查找未列出的工具，包括已授权的 MCP 工具。按工具名、分类或任务关键词加载，已有工具直接使用。分类：" + toolGroups(deferred),
		"parameters": map[string]any{"type": "object", "properties": map[string]any{
			"query": map[string]any{"type": "string", "description": "要找的能力，用分类名或关键词，如 security、k8s、备份"},
		}, "required": []string{"query"}},
	}}
}

func exactToolName(name, query string) bool {
	return strings.EqualFold(name, query) || strings.HasPrefix(strings.ToLower(query), "v8_") && strings.EqualFold(providerFunctionName(name), query)
}

// Search the whole authorized catalogue, including schemas already in the
// request. A tool that mentions another in its help text must not hide it.
func matchTools(catalogue []MCPTool, query string) []MCPTool {
	query = strings.ToLower(strings.TrimSpace(query))
	for _, tool := range catalogue {
		if exactToolName(tool.Name, query) {
			return []MCPTool{tool}
		}
	}
	words := strings.FieldsFunc(query, func(r rune) bool { return r == ' ' || r == ',' || r == '，' || r == '、' || r == '/' })
	matched := []MCPTool{}
	for _, tool := range catalogue {
		text := strings.ToLower(tool.Name + " " + tool.Description)
		for _, word := range words {
			if word != "" && strings.Contains(text, word) {
				matched = append(matched, tool)
				break
			}
		}
		if len(matched) >= 12 {
			break
		}
	}
	return matched
}

func providerToolDefinition(tool MCPTool) map[string]any {
	return map[string]any{"type": "function", "function": map[string]any{"name": providerFunctionName(tool.Name), "description": providerToolDescription(tool), "parameters": tool.Parameters}}
}

// readsOnly says whether this call runs without any confirmation.
func readsOnly(tools []MCPTool, name string, arguments map[string]any) bool {
	for _, tool := range tools {
		if tool.Name != name {
			continue
		}
		if tool.local != nil {
			if tool.local.NeedsConfirm != nil {
				return !tool.local.NeedsConfirm(arguments)
			}
			return tool.local.ReadOnly
		}
		return tool.ReadOnly
	}
	return false
}

type toolOutcome struct {
	value        any
	err          error
	confirmation MCPConfirmation
	first        int // index of the call which actually ran
}

const maxParallelReads = 6

// A tool with a dynamic ConfirmWhen may run immediately in a trusted folder.
// Do not probe that folder, run validation on old files, or pin a change to
// the wrong project while a switch is waiting. Independent changes can
// still be presented as a group of approval cards.
func deferAfterApproval(tools []MCPTool, call providerToolCall, switching bool) bool {
	if isClientTool(tools, call.Name) {
		return false
	}
	if readsOnly(tools, call.Name, call.Arguments) {
		return true
	}
	switch call.Name {
	case "run_command", "run_test", "run_build", "run_lint", "git_commit", "ws_deploy":
		return true
	}
	if switching {
		if call.Name == planToolName {
			return true
		}
		for _, tool := range tools {
			if tool.Name == call.Name && tool.local != nil {
				return takesWorkspace(*tool.local)
			}
		}
	}
	return false
}

// Run one consecutive group of reads concurrently. Positions refer to the
// original batch. A new group can start only after the intervening action
// has executed, with the updated workspace and no outstanding approval.
func (s *Service) prefetchReads(ctx context.Context, userID string, input ChatRequest, calls []providerToolCall, tools []MCPTool, start int) (map[int]toolOutcome, int) {
	reads := []int{}
	next := len(calls)
	for index := start; index < len(calls); index++ {
		call := calls[index]
		if call.Name == findToolsName || call.Name == todoToolName || call.Name == contextNoteToolName {
			continue
		}
		// A later read may be a verification of this mutation. Do not move it
		// ahead of the action/confirmation boundary, even when another read follows.
		// A client tool waits for the user's own computer: never run ahead.
		if isClientTool(tools, call.Name) || !readsOnly(tools, call.Name, call.Arguments) || changesReadScope(call.Name) {
			next = index + 1
			break
		}
		reads = append(reads, index)
	}
	if len(reads) < 2 {
		return nil, next
	}
	groups := [][]int{}
	byKey := map[string]int{}
	for _, index := range reads {
		key := ""
		for _, tool := range tools {
			if tool.Name == calls[index].Name && deduplicateRead(tool) {
				if encoded, err := json.Marshal(calls[index].Arguments); err == nil {
					key = tool.Name + "\x00" + string(encoded)
				}
				break
			}
		}
		if key != "" {
			if group, ok := byKey[key]; ok {
				groups[group] = append(groups[group], index)
				continue
			}
			byKey[key] = len(groups)
		}
		groups = append(groups, []int{index})
	}
	outcomes := make(map[int]toolOutcome, len(reads))
	var mu sync.Mutex
	var wait sync.WaitGroup
	slots := make(chan struct{}, maxParallelReads)
	for _, group := range groups {
		wait.Add(1)
		go func(indices []int) {
			defer wait.Done()
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				mu.Lock()
				for _, i := range indices {
					outcomes[i] = toolOutcome{first: indices[0], err: ctx.Err()}
				}
				mu.Unlock()
				return
			}
			defer func() { <-slots }()
			index := indices[0]
			value, err, confirmation := s.invokeTool(ctx, userID, input, calls[index].Name, calls[index].Arguments, tools)
			mu.Lock()
			for _, i := range indices {
				outcomes[i] = toolOutcome{first: index, value: value, err: err, confirmation: confirmation}
			}
			mu.Unlock()
		}(group)
	}
	wait.Wait()
	return outcomes, next
}

func initiallyLoaded(initial []MCPTool) map[string]bool {
	loaded := make(map[string]bool, len(initial))
	for _, tool := range initial {
		loaded[tool.Name] = true
	}
	return loaded
}

// findToolsResult answers a native find_tools call and returns only new schemas.
func findToolsResult(catalogue []MCPTool, loaded map[string]bool, query string) (string, []MCPTool) {
	return toolSearchResult(catalogue, loaded, query, providerFunctionName)
}

func toolSearchResult(catalogue []MCPTool, loaded map[string]bool, query string, nameFor func(string) string) (string, []MCPTool) {
	matched := matchTools(catalogue, query)
	names := []string{}
	added := []MCPTool{}
	for _, tool := range matched {
		names = append(names, nameFor(tool.Name))
		if !loaded[tool.Name] {
			loaded[tool.Name] = true
			added = append(added, tool)
		}
	}
	note := "列表中的工具已经可用，请直接调用所需工具，无需重复查找。"
	if len(names) == 0 {
		note = "没有匹配的工具，换个关键词，或用已有工具完成。"
	}
	encoded, _ := json.Marshal(map[string]any{"loaded": names, "note": note})
	return string(encoded), added
}
