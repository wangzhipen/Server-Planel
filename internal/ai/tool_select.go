package ai

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

// Every tool schema sent to the model is read again on every round, and the
// schemas dominate the prompt. The everyday tools go with each request; the
// rest are named in one line and loaded when the model asks for them.

const findToolsName = "find_tools"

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

// findToolsDefinition is the one tool that reaches the others.
func findToolsDefinition(deferred []MCPTool) map[string]any {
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
	return map[string]any{"type": "function", "function": map[string]any{
		"name":        findToolsName,
		"description": "加载当前列表之外的工具后才能调用。可用分类：" + strings.Join(names, "、") + "。找不到所需能力时，用工具名、分类或任务关键词加载；已加载的工具不必重复查找。",
		"parameters": map[string]any{"type": "object", "properties": map[string]any{
			"query": map[string]any{"type": "string", "description": "要找的能力，用分类名或关键词，如 security、k8s、备份"},
		}, "required": []string{"query"}},
	}}
}

// matchTools picks the deferred tools a query is about.
func matchTools(deferred []MCPTool, query string) []MCPTool {
	query = strings.ToLower(strings.TrimSpace(query))
	words := strings.FieldsFunc(query, func(r rune) bool { return r == ' ' || r == ',' || r == '，' || r == '、' || r == '/' })
	matched := []MCPTool{}
	for _, tool := range deferred {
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
}

const maxParallelReads = 6

// prefetchReads runs the read-only calls of one round at the same time: the
// model asked for them together and none depends on another. Their results
// are reported in the order the model asked.
func (s *Service) prefetchReads(ctx context.Context, userID string, input ChatRequest, calls []providerToolCall, tools []MCPTool) map[int]toolOutcome {
	reads := []int{}
	for index, call := range calls {
		if call.Name == findToolsName || call.Name == todoToolName || call.Name == contextNoteToolName {
			continue
		}
		// A later read may be a verification of this mutation. Do not move it
		// ahead of the action/confirmation boundary, even when another read follows.
		// A client tool waits for the user's own computer: never run ahead.
		if isClientTool(tools, call.Name) || !readsOnly(tools, call.Name, call.Arguments) || call.Name == "memory_save" || call.Name == "knowledge_save" {
			break
		}
		reads = append(reads, index)
	}
	if len(reads) < 2 {
		return nil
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
					outcomes[i] = toolOutcome{err: ctx.Err()}
				}
				mu.Unlock()
				return
			}
			defer func() { <-slots }()
			index := indices[0]
			value, err, confirmation := s.invokeTool(ctx, userID, input, calls[index].Name, calls[index].Arguments, tools)
			mu.Lock()
			for _, i := range indices {
				outcomes[i] = toolOutcome{value: value, err: err, confirmation: confirmation}
			}
			mu.Unlock()
		}(group)
	}
	wait.Wait()
	return outcomes
}

// findToolsResult answers a find_tools call and returns the loaded tools.
func findToolsResult(deferred []MCPTool, loaded map[string]bool, query string) (string, []MCPTool) {
	matched := matchTools(deferred, query)
	names := []string{}
	added := []MCPTool{}
	for _, tool := range matched {
		names = append(names, providerFunctionName(tool.Name))
		if !loaded[tool.Name] {
			loaded[tool.Name] = true
			added = append(added, tool)
		}
	}
	encoded, _ := json.Marshal(map[string]any{"loaded": names, "note": map[bool]string{true: "没有匹配的工具，换个关键词，或用已有工具完成。", false: "这些工具现在可以调用了。"}[len(names) == 0]})
	return string(encoded), added
}
