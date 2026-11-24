package ai

import (
	"encoding/json"
	"sort"
	"strings"
)

// This narrows only the schemas sent up front. Every allowed tool remains in
// the deferred catalogue, and execution still goes through invokeTool.
const initialToolSchemaBytes = 10 * 1024
const initialToolCount = 16

var baseRequestTools = map[string]bool{"list_hosts": true, "panel_overview": true, "host_query": true, "host_exec": true, "web_search": true, "web_fetch": true}

type toolTopic struct {
	words []string
	names []string
}

var requestToolTopics = []toolTopic{
	{[]string{"自动化", "编排", "建站", "加固", "巡检", "体检", "全盘", "晋级", "交接", "面板", "板块", "模块", "验收", "工作流", "拓扑", "影响半径", "自愈", "复盘", "automate", "workflow", "verify", "world", "incident", "panel_automation_plan", "panel_module_map"}, []string{"panel_automation_plan", "panel_module_map", "panel_workflow_manage", "panel_verify_action", "panel_world_model", "panel_incident_investigate", "panel_trace_to_eval", "panel_api_catalog", "panel_api_read", "panel_api_call"}},
	{[]string{"指标", "cpu", "内存", "磁盘", "负载", "监控", "metric", "monitor", "memory", "disk"}, []string{"host_metrics", "host_metrics_history"}},
	{[]string{"排查", "诊断", "故障", "异常", "报错", "健康", "diagnos", "troubleshoot", "incident", "health"}, []string{"host_diagnose"}},
	{[]string{"日志", "journal", "logs"}, []string{"host_service_logs"}},
	{[]string{"文件", "目录", "配置", "file", "folder", "directory", "config"}, []string{"config_read", "config_edit", "config_restore", "file_browse", "file_manage"}},
	{[]string{"服务", "重启", "启动", "停止", "systemd", "service", "restart"}, []string{"host_service_logs", "host_service_action", "plan_submit"}},
	{[]string{"docker", "容器", "container"}, []string{"host_docker"}},
	{[]string{"告警", "alert"}, []string{"list_alerts"}},
	{[]string{"所有主机", "全部主机", "每台", "各主机", "批量", "all hosts", "every host", "each host", "fleet"}, []string{"task_fanout", "list_hosts", "plan_submit"}},
	{[]string{"任务", "task", "job", "进度"}, []string{"list_tasks", "host_job_start", "host_job_status"}},
	{[]string{"记住", "记忆", "remember", "memory"}, []string{"memory_save", "knowledge_search"}},
	{[]string{"知识", "knowledge"}, []string{"knowledge_search"}},
	{[]string{"联网", "搜索", "最新", "新闻", "查找", "search", "latest", "news", "http://", "https://"}, []string{"web_search", "web_fetch"}},
	{[]string{"浏览器", "页面", "截图", "控制台", "点一下", "browser", "screenshot", "console"}, []string{"browser_open", "browser_snapshot", "browser_screenshot", "browser_console"}},
	{[]string{"定义", "引用", "重命名", "改名", "类型错误", "编译错误", "语言服务器", "definition", "references", "rename", "type error", "compile error", "lsp"}, []string{"lsp_definition", "lsp_references", "lsp_hover", "lsp_diagnostics", "lsp_rename"}},
	{[]string{"终端", "交互", "开发服务器", "terminal", "interactive", "dev server", "repl"}, []string{"term_open", "term_send", "term_read"}},
	{[]string{"审查", "评审", "review", "code review"}, []string{"review_findings", "agent_task", "pr_review", "git_status"}},
	{[]string{"pull request", "合并请求", "拉取请求", "提pr", "提 pr", "开pr", "开 pr", "创建pr", "创建 pr", "审查pr", "审查 pr", "/pull/", "/pulls/"}, []string{"git_pr", "pr_review", "pr_comment"}},
	{[]string{"worktree", "分支隔离", "并行改", "实验性", "合并回", "experiment"}, []string{"ws_worktree", "ws_worktree_list", "ws_worktree_merge", "ws_worktree_discard"}},
	{[]string{"项目", "网站", "网页", "代码", "编程", "开发", "部署", "project", "website", "webpage", "code", "coding", "develop", "deploy"}, []string{"project_write", "project_read", "project_deploy", "plan_submit"}},
	{[]string{"子代理", "子 agent", "子agent", "并行调查", "并行看", "并行查", "sub-agent", "subagent", "in parallel"}, []string{"agent_task"}},
}

// workspaceRequestTools are offered up front when the run works in a picked
// folder: without them a conversation that began about hosts kept them behind
// find_tools, and the model said it had no file tools (found in acceptance,
// r422).
var workspaceRequestTools = []string{"ws_summary", "code_tree", "code_read", "code_grep", "code_edit", "code_write", "run_command"}

func selectRequestTools(tools []MCPTool, input ChatRequest) (initial, deferred []MCPTool) {
	text := strings.ToLower(input.ContextType)
	// Follow-ups retain the preceding intent. Do not scan tool output, credentials
	// or the full historical transcript to choose a tool catalogue.
	turns := 0
	for i := len(input.Messages) - 1; i >= 0 && turns < 3; i-- {
		if input.Messages[i].Role == "user" {
			text += " " + requestToolIntent(input.Messages[i].Content)
			turns++
		}
	}
	wanted := map[string]bool{}
	for _, topic := range requestToolTopics {
		for _, word := range topic.words {
			if strings.Contains(text, word) {
				for _, name := range topic.names {
					wanted[name] = true
				}
				break
			}
		}
	}
	if strings.TrimSpace(input.WorkspaceID) != "" {
		for _, name := range workspaceRequestTools {
			wanted[name] = true
		}
	}
	type candidate struct {
		tool  MCPTool
		score int
	}
	ranked := make([]candidate, 0, len(tools))
	for _, tool := range tools {
		score := 0
		if len(tools) <= 6 {
			score = 10
		}
		if baseRequestTools[tool.Name] {
			score = 100
		}
		if wanted[tool.Name] {
			score = 200
		}
		if strings.Contains(text, strings.ToLower(tool.Name)) {
			score = 300
		}
		ranked = append(ranked, candidate{tool, score})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].tool.Name < ranked[j].tool.Name
	})
	selected := map[string]bool{}
	size := 0
	for _, item := range ranked {
		if item.score == 0 || len(initial) >= initialToolCount {
			continue
		}
		encoded, err := json.Marshal(providerToolDefinition(item.tool))
		if err != nil || size+len(encoded) > initialToolSchemaBytes {
			continue
		}
		initial = append(initial, item.tool)
		selected[item.tool.Name] = true
		size += len(encoded)
	}
	for _, tool := range tools {
		if !selected[tool.Name] {
			deferred = append(deferred, tool)
		}
	}
	// Stable order improves reuse of an unchanged catalogue and avoids map order
	// changing the request prefix from one call to another.
	sort.SliceStable(initial, func(i, j int) bool { return initial[i].Name < initial[j].Name })
	sort.SliceStable(deferred, func(i, j int) bool { return deferred[i].Name < deferred[j].Name })
	return initial, deferred
}

// Only known side-effect-free local reads may share one result in a batch.
// host_exec, external tools and memory_save are deliberately excluded.
func deduplicateRead(tool MCPTool) bool {
	if tool.local == nil || !tool.local.ReadOnly || tool.local.NeedsConfirm != nil {
		return false
	}
	switch tool.Name {
	case "panel_overview", "list_hosts", "host_metrics", "host_metrics_history", "host_diagnose", "host_service_logs", "host_docker", "config_read", "file_browse", "recent_changes", "list_alerts", "list_tasks", "project_read":
		return true
	}
	return false
}

// Negative instructions must not preload the very tools the user excluded.
// This affects schema size only, never authorization or execution policy.
func requestToolIntent(text string) string {
	clauses := strings.FieldsFunc(strings.ToLower(clipText(text, 2000)), func(r rune) bool { return r == ',' || r == '，' || r == ';' || r == '；' || r == '。' || r == '\n' })
	kept := []string{}
	for _, clause := range clauses {
		clause = strings.TrimSpace(clause)
		negative := false
		for _, prefix := range []string{"不要", "不调用", "不读取", "不执行", "不使用", "无需", "禁止", "do not ", "don't ", "never ", "without "} {
			if strings.HasPrefix(clause, prefix) {
				negative = true
				break
			}
		}
		if !negative {
			kept = append(kept, clause)
		}
	}
	return strings.Join(kept, " ")
}
