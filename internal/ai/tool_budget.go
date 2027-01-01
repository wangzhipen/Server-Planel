package ai

import (
	"context"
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
	{[]string{"设置", "批量", "批处理", "增删改", "settings", "bulk ", "batch "}, []string{"panel_api_catalog", "panel_api_read", "panel_api_call", panelBatchName, "plan_submit"}},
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
	{[]string{"子智能体", "子代理", "子 agent", "子agent", "并行调查", "并行看", "并行查", "sub-agent", "subagent", "in parallel"}, []string{"agent_task"}},
}

// workspaceRequestTools are offered up front when the run works in a picked
// folder: without them a conversation that began about hosts kept them behind
// find_tools, and the model said it had no file tools (found in acceptance,
// r422).
var workspaceRequestTools = []string{"ws_summary", "code_tree", "code_read", "code_grep", "code_edit", "code_write", "run_command"}

func mentions(text string, terms ...string) bool {
	for _, term := range terms {
		if strings.Contains(text, term) {
			return true
		}
	}
	return false
}

// Select the entry point, the reads that follow it, and the means to verify
// a change together. All other authorized tools stay reachable via find_tools.
func taskTools(input ChatRequest, text string) map[string]bool {
	focus := map[string]bool{}
	add := func(names ...string) {
		for _, name := range names {
			focus[name] = true
		}
	}
	if mentions(text, "批量", "批处理", "bulk ", "batch ", "panel_api_batch") && mentions(text, "修改", "更新", "删除", "移除", "添加", "新建", "创建", "新增", "增删改", "设置", "update", "create", "delete", "panel_api_batch") {
		add("panel_api_catalog", "panel_api_read")
		if strings.EqualFold(input.UserRole, "admin") && !mentions(text, "只读", "不要", "仅查", "只查", "不执行", "read only", "read-only", "dry run") {
			add(panelBatchName)
		}
		return focus
	}
	if mentions(text, "接管", "托管范围", "管理哪些", "面板能力", "管理能力", "能操作什么", "panel capabilities", "take over", "takeover") {
		add("panel_module_map", "panel_automation_plan")
		return focus
	}
	host := strings.TrimSpace(input.HostID) != ""
	workspace := strings.TrimSpace(input.WorkspaceID) != ""
	project := mentions(text, "项目", "代码", "工作区", "仓库", "开发", "前端", "后端", "project", "repo ", "repository", "workspace", "develop", "codebase")
	project = project || hostProjectPath(text) != ""
	locate := mentions(text, "域名", "端口", "domain", "port ") && mentions(text, "目录", "定位", "对应", "源码", "locate", "source")
	project = project || locate
	panelProject := mentions(text, "面板项目", "面板里的项目", "panel project")
	if host || mentions(text, "主机", "服务器", "server", "host") {
		metric := mentions(text, "指标", "cpu", "内存", "磁盘", "负载", "metric", "memory", "disk")
		unit := mentions(strings.ReplaceAll(text, "服务器", ""), "服务", "systemd", "systemctl", "service", "nginx")
		docker := mentions(text, "docker", "容器", "container")
		status := mentions(text, "状态", "运行", "日志", "健康", "检查", "正常", "报错", "故障", "status", "running", "logs", "health", "check")
		hostCheck := mentions(text, "主机", "服务器", "机器", "server", "host") &&
			mentions(text, "状态", "异常", "正常", "健康", "有问题", "运行如何", "运行得", "health", "status", "how is")
		change := mentions(text, "重启", "启动", "停止", "重载", "启用", "禁用", "restart", "start ", "stop ", "reload", "enable ", "disable ")
		switch {
		case metric:
			add("host_metrics")
			if mentions(text, "历史", "趋势", "过去", "近 ", "小时", "昨日", "最近", "history", "trend", "last ", "24h", "7d") {
				add("host_metrics_history")
			}
		case host && !project && docker && status && !change:
			add("host_docker")
		case host && !project && unit && (status || change):
			add("host_query", "host_service_logs")
			if change {
				add("host_service_action")
			}
		case !unit && !docker && !mentions(text, "数据库", "任务", "防火墙", "网站状态", "database", "firewall") &&
			(hostCheck || mentions(text, "运行状态", "当前状态", "现在状态", "目前状态", "运行情况", "运行状况", "运行得怎么样", "检查主机", "检查服务器", "健康", "体检", "巡检", "正常吗", "有没有问题", "health check")):
			add("host_diagnose")
		}
		if mentions(text, "档案", "用途", "最近变更", "主机信息", "host profile") {
			add("host_profile")
		}
	}
	if host && !project && (focus["host_metrics"] || focus["host_diagnose"] || focus["host_query"] || focus["host_docker"]) {
		return focus
	}
	if panelProject {
		add("project_read", "project_write")
	} else if workspace || host && project {
		add(workspaceRequestTools...)
		if !workspace || mentions(text, "打开目录", "打开项目", "另一个项目", "ws_open") {
			add("ws_open")
		}
		if host && mentions(text, "新建", "创建", "从零", "搭建", "新项目", "create", "new project") {
			add("ws_create")
		}
		if host && mentions(text, "站点", "线上", "端口", "域名", "网站", "domain", "port ", "website") {
			add("server_app_map")
		}
		if mentions(text, "测试", "修复", "验证", "test", "fix") {
			add("run_test")
		}
		if mentions(text, "构建", "编译", "build", "compile") {
			add("run_build")
		}
	}
	return focus
}

func selectRunTools(ctx context.Context, tools []MCPTool, input ChatRequest) ([]MCPTool, []MCPTool) {
	if input.WorkspaceID == "" {
		input.WorkspaceID = ActiveWorkspace(ctx)
	}
	return selectRequestTools(tools, input)
}

func selectRequestTools(tools []MCPTool, input ChatRequest) (initial, deferred []MCPTool) {
	text := strings.ToLower(input.ContextType)
	// Follow-ups retain the preceding intent. Do not scan tool output, credentials
	// or the full historical transcript to choose a tool catalogue.
	turns := 0
	current := ""
	for i := len(input.Messages) - 1; i >= 0 && turns < 3; i-- {
		if input.Messages[i].Role == "user" {
			intent := requestToolIntent(input.Messages[i].Content)
			if turns == 0 {
				current = intent
			}
			text += " " + intent
			turns++
		}
	}
	if current == "" || current == "继续" || current == "continue" || actionResultTurn(input) {
		current = text
	}
	focus := taskTools(input, current)
	// A specific task in a selected scope should not inherit unrelated
	// schemas from an earlier subject. A continuation still uses its history.
	focused := false
	if input.HostID != "" || input.WorkspaceID != "" {
		for _, tool := range tools {
			if focus[tool.Name] {
				focused = true
				text = current
				break
			}
		}
	}
	wanted := map[string]bool{}
	for _, topic := range requestToolTopics {
		for _, word := range topic.words {
			// 服务器 means host, not a request to restart system services.
			if word == "服务" && !strings.Contains(strings.ReplaceAll(text, "服务器", ""), word) {
				continue
			}
			if focused && focus["host_diagnose"] && (word == "巡检" || word == "体检") {
				continue
			}
			if strings.Contains(text, word) {
				for _, name := range topic.names {
					wanted[name] = true
				}
				break
			}
		}
	}
	if focus["panel_module_map"] {
		// Start with the actor's scope without preloading commands, fleet metrics or writes.
		wanted = map[string]bool{}
		focused = true
	}
	if focus["code_read"] {
		// A project file belongs to the selected workspace. The panel's
		// config and artifact editors are different destinations.
		for _, name := range []string{"project_read", "project_write", "project_deploy", "config_read", "config_edit", "config_restore", "file_browse", "file_manage"} {
			delete(wanted, name)
		}
		if !mentions(current, "批量", "上线", "发布", "部署", "重启", "deploy", "restart") {
			delete(wanted, "plan_submit")
		}
	}
	if focus["host_metrics"] && !focus["host_metrics_history"] {
		delete(wanted, "host_metrics_history")
	}
	if (focus["host_query"] || focus["host_docker"]) && !focus["host_service_action"] {
		delete(wanted, "host_service_action")
		if !mentions(current, "批量", "所有主机", "每台", "all hosts", "fleet") {
			delete(wanted, "plan_submit")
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
		if !focused && baseRequestTools[tool.Name] {
			score = 100
		}
		if wanted[tool.Name] {
			score = 200
		}
		if focus[tool.Name] {
			score = 300
		}
		if strings.Contains(current, strings.ToLower(tool.Name)) {
			score = 400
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

// Only server-owned reads may share one result in a batch. External MCP
// servers and personal servers are LocalTools; never trust their read hint.
func deduplicateRead(tool MCPTool) bool {
	if tool.client || !tool.ReadOnly {
		return false
	}
	if tool.local == nil {
		// The built-in MCP bridge, including linux.host.info.
		return !strings.HasPrefix(tool.Name, ExternalToolPrefix)
	}
	if !tool.local.ReadOnly || tool.local.NeedsConfirm != nil || tool.local.ConfirmWhen != nil {
		return false
	}
	switch tool.Name {
	case "panel_overview", "list_hosts", "host_metrics", "host_metrics_history", "host_diagnose", "host_service_logs", "host_docker", "host_query", "host_profile",
		"config_read", "file_browse", "recent_changes", "list_alerts", "list_tasks", "project_read", "server_inspect", "server_app_map",
		"ws_summary", "code_tree", "code_read", "code_grep", "code_glob", "code_outline", "git_status", "git_diff":
		return true
	}
	return false
}

// Negative instructions must not preload the very tools the user excluded.
// This affects schema size only, never authorization or execution policy.
func requestToolIntent(text string) string {
	return strings.ToLower(positiveClauses(text))
}

// Preserve case when the same request is used to match Linux paths.
func positiveClauses(text string) string {
	clauses := strings.FieldsFunc(clipText(text, 2000), func(r rune) bool { return r == ',' || r == '，' || r == ';' || r == '；' || r == '。' || r == '\n' })
	kept := []string{}
	for _, clause := range clauses {
		clause = strings.TrimSpace(clause)
		lower := strings.ToLower(clause)
		negative := false
		for _, prefix := range []string{"不要", "不调用", "不读取", "不执行", "不使用", "无需", "禁止", "do not ", "don't ", "never ", "without "} {
			if strings.HasPrefix(lower, prefix) {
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
