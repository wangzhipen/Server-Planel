package aitools

import (
	"context"
	"sort"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Cross-module panel automation tools: give the AI assistant a complete map of
// every panel module and turn any natural-language user goal into a structured,
// multi-stage execution blueprint (Inspect -> Preview/Confirm -> Execute ->
// Verify) spanning hosts, websites, databases, firewall, backups, Docker,
// Kubernetes, monitoring, and audit.

type moduleCapability struct {
	Module       string   `json:"module"`
	TitleZh      string   `json:"titleZh"`
	TitleEn      string   `json:"titleEn"`
	UIPath       string   `json:"uiPath"`
	PrimaryTools []string `json:"primaryTools"`
	// PanelAPIModule is the main panel_api_catalog module of the board and
	// PanelAPIModules every catalog module its operations live in; both name
	// real catalog modules (audit F-01, checked by a test).
	PanelAPIModule  string   `json:"panelApiModule,omitempty"`
	PanelAPIModules []string `json:"panelApiModules,omitempty"`
	// OperationPrefixes are operation-name prefixes of the board that live
	// in a module of another name (terminal.* and files.* under hosts).
	OperationPrefixes []string `json:"operationPrefixes,omitempty"`
	Capabilities      string   `json:"capabilities"`
}

// APIModules is every catalog module of the board.
func (m moduleCapability) APIModules() []string {
	if len(m.PanelAPIModules) > 0 {
		return m.PanelAPIModules
	}
	if m.PanelAPIModule != "" {
		return []string{m.PanelAPIModule}
	}
	return nil
}

type automationStage struct {
	Stage    int      `json:"stage"`
	TitleZh  string   `json:"titleZh"`
	TitleEn  string   `json:"titleEn"`
	Risk     string   `json:"risk"` // read | L1 | L2 | L3
	Tools    []string `json:"tools"`
	Guidance string   `json:"guidance"`
}

type matchedAPIRoute struct {
	Operation string   `json:"operation"`
	Module    string   `json:"module"`
	Method    string   `json:"method"`
	Path      string   `json:"path"`
	Params    []string `json:"params,omitempty"`
}

func allPanelModules() []moduleCapability {
	return []moduleCapability{
		{Module: "dashboard", TitleZh: "总览与值班", TitleEn: "Dashboard & Duty", UIPath: "/", PrimaryTools: []string{"panel_overview", "list_hosts", "list_alerts", "list_tasks"}, PanelAPIModule: "dashboard", PanelAPIModules: []string{"dashboard"}, Capabilities: "全局健康、待决策值班项、告警汇总、任务进度"},
		{Module: "hosts", TitleZh: "主机与监控", TitleEn: "Hosts & Monitoring", UIPath: "/hosts", PrimaryTools: []string{"list_hosts", "host_metrics", "host_metrics_history", "host_diagnose", "host_profile", "host_service_logs", "host_service_action"}, PanelAPIModule: "hosts", PanelAPIModules: []string{"hosts", "monitoring", "host_accounts", "hostapps", "storage"}, Capabilities: "主机状态、实时/历史指标、服务启停、故障诊断、系统日志"},
		{Module: "websites", TitleZh: "网站与 SSL 证书", TitleEn: "Websites & SSL", UIPath: "/operations/websites", PrimaryTools: []string{"site_list", "site_logs", "site_config_diff", "site_proxy", "cert_list", "site_cert_issue", "cert_renew"}, PanelAPIModule: "sitessl", PanelAPIModules: []string{"sitessl"}, Capabilities: "Nginx/反代建站、HTTPS 证书申请续期、访问与错误日志；主机用 Apache 提供网站时 site_list 会返回 apache 字段，这些网站只读不接管"},
		{Module: "databases", TitleZh: "数据库管理", TitleEn: "Databases", UIPath: "/operations/databases", PrimaryTools: []string{"db_list", "db_query", "db_explain", "db_slow_queries", "db_backup_now", "db_replication_status"}, PanelAPIModule: "database", PanelAPIModules: []string{"database", "dbreplica"}, Capabilities: "MySQL/PostgreSQL/Redis 实例管理、只读查询、慢查询、主从、备份"},
		{Module: "security", TitleZh: "防火墙与安全中心", TitleEn: "Firewall & Security", UIPath: "/security", PrimaryTools: []string{"fw_rules", "fw_change", "port_reach", "security_overview", "security_events", "security_scan"}, PanelAPIModule: "security", PanelAPIModules: []string{"security"}, Capabilities: "端口放行/封禁、入侵事件、安全基线扫描"},
		{Module: "backups", TitleZh: "备份与容灾演练", TitleEn: "Backups & Recovery", UIPath: "/backups", PrimaryTools: []string{"backup_status", "backup_run_policy", "backup_restore_plan", "backup_restore", "backup_drill_status", "backup_drill_run", "recovery_list"}, PanelAPIModule: "backup", PanelAPIModules: []string{"backup"}, Capabilities: "定时备份策略、立即备份、恢复预演、沙箱还原验证、回收站"},
		{Module: "k8s", TitleZh: "Kubernetes 全流程", TitleEn: "Kubernetes", UIPath: "/k8s", PrimaryTools: []string{"k8s_clusters", "k8s_list", "k8s_diagnose", "k8s_logs", "k8s_delivery", "k8s_release", "k8s_blueprint_apply", "k8s_ops_audit", "k8s_promote_compare", "k8s_apply_yaml"}, PanelAPIModule: "k8s", PanelAPIModules: []string{"k8s"}, Capabilities: "就绪度、代码构建、蓝图、灰度/蓝绿发布、规格优化、高可用加固、漏洞扫描、网络策略、端口转发、跨环境晋级、托管数据库、历史日志、交接手册"},
		{Module: "docker", TitleZh: "Docker 与 Compose", TitleEn: "Docker & Compose", UIPath: "/docker", PrimaryTools: []string{"host_docker", "project_write", "project_deploy"}, PanelAPIModule: "docker", PanelAPIModules: []string{"docker", "deployment", "appcenter"}, Capabilities: "容器/镜像/卷管理、Compose 项目编排与部署"},
		{Module: "files_terminal", TitleZh: "文件与命令执行", TitleEn: "Files & Terminal", UIPath: "/files", PrimaryTools: []string{"file_browse", "file_manage", "config_read", "config_edit", "config_restore", "host_exec", "term_open"}, PanelAPIModule: "hosts", PanelAPIModules: []string{"hosts"}, OperationPrefixes: []string{"files", "terminal", "guard"}, Capabilities: "目录浏览、配置文件安全修改（带试用期回滚）、终端会话"},
		{Module: "cron", TitleZh: "计划任务与自动化", TitleEn: "Cron & Automation", UIPath: "/operations/cron", PrimaryTools: []string{"cron_list", "cron_next_runs", "cron_history", "cron_save", "scheduled_tasks", "schedule_task"}, PanelAPIModule: "cron", PanelAPIModules: []string{"cron"}, Capabilities: "主机 Cron 任务、AI 周期巡检任务"},
		{Module: "network", TitleZh: "端口映射与拨测", TitleEn: "Port Map & Probes", UIPath: "/probe", PrimaryTools: []string{"port_mappings_list", "port_mapping_test", "port_mapping_create", "probe_checks", "probe_test", "probe_block_check"}, PanelAPIModule: "probe", PanelAPIModules: []string{"probe", "portmap"}, Capabilities: "TCP/HTTP 端口映射、站点可用性与连通性拨测"},
		{Module: "storage", TitleZh: "存储与磁盘", TitleEn: "Storage", UIPath: "/storage", PrimaryTools: []string{"storage_overview", "storage_grow", "storage_mount"}, PanelAPIModule: "storage", PanelAPIModules: []string{"storage"}, Capabilities: "磁盘/分区查看、在线扩容、挂载"},
		{Module: "audit", TitleZh: "审计、日志与黑匣子", TitleEn: "Audit & Logs", UIPath: "/audit", PrimaryTools: []string{"list_audit", "audit_search", "audit_trace", "log_search", "recent_changes"}, PanelAPIModule: "workflows", PanelAPIModules: []string{"workflows"}, OperationPrefixes: []string{"audit", "logsearch", "tasks"}, Capabilities: "全站操作审计、跨主机统一日志检索、链路追踪、面板外改动"},
		{Module: "market", TitleZh: "软件与应用市场", TitleEn: "Software & Market", UIPath: "/market", PrimaryTools: []string{"market_search", "market_check", "market_installed", "market_install", "blueprint_list", "blueprint_plan", "blueprint_run"}, PanelAPIModule: "market", PanelAPIModules: []string{"market", "software", "plugin"}, Capabilities: "一键应用安装、服务器蓝图编排"},
		{Module: "vm_desktop", TitleZh: "虚拟机与远程桌面", TitleEn: "VM Lab & Remote Desktop", UIPath: "/vmlab", PrimaryTools: []string{"vm_list", "vm_power", "panel_api_catalog", "panel_api_read", "panel_api_call"}, PanelAPIModule: "vmlab", PanelAPIModules: []string{"vmlab", "remote_desktop"}, OperationPrefixes: []string{"vmlab", "desktop"}, Capabilities: "虚拟机实验室（需要 KVM）、Windows/Linux 远程桌面会话与桌面账号"},
		{Module: "alerts_users", TitleZh: "告警规则、用户与设置", TitleEn: "Alerts, Users & Settings", UIPath: "/alerts", PrimaryTools: []string{"list_alerts", "alert_rule_save", "alert_tuning", "user_list", "panel_api_catalog", "panel_api_read", "panel_api_call"}, PanelAPIModule: "monitoring", PanelAPIModules: []string{"monitoring", "users", "hostgroups", "settings", "system"}, OperationPrefixes: []string{"alerts", "users", "hostgroups", "settings"}, Capabilities: "告警规则增改、告警降噪、主机分组、用户与安全策略"},
	}
}

func (d *Deps) panelAutomationTools() []ai.LocalTool {
	tools := []ai.LocalTool{
		{
			Name:     "panel_module_map",
			ReadOnly: true,
			Description: "获取整个服务器面板全部功能板块的完整能力地图（每个板块的首选专用工具、panel_api_catalog 里对应的模块名 panelApiModules 与前端页面路径）。" +
				"当用户提出跨模块或任意面板操作需求时，先查此地图或调用 panel_automation_plan 确定最短自动化路径。",
			Parameters: object(map[string]any{
				"keyword":  str("可选：按关键词过滤板块，留空返回全部板块"),
				"page":     map[string]any{"type": "integer", "description": "页码，从 1 开始；结果里 hasMore 为 true 时读下一页"},
				"pageSize": map[string]any{"type": "integer", "description": "每页板块数，默认 20，最多 40"},
			}),
			Run: d.runPanelModuleMap,
		},
		{
			Name:     "panel_automation_plan",
			ReadOnly: true,
			Description: "根据用户自然语言需求，生成跨面板模块的分阶段自动化执行方案（只读探测 → 预演确认 → 变更执行 → 验收跳转），" +
				"并自动从 V8 契约中匹配最相关的 panel_api 路由与专用工具。适用于一键建站、故障全链路排查、安全加固、数据库运维、K8s 全流程交付、容灾校验及任意跨板块操作。",
			Parameters: object(map[string]any{
				"goal":     str("用户的完整自然语言需求，例如：'给主站配反代并开启 HTTPS 且放行 443 端口' 或 '全面体检 K8s 集群并优化超配容器'"),
				"scenario": map[string]any{"type": "string", "enum": []string{"auto", "site_launch", "incident_triage", "security_harden", "db_ops", "k8s_delivery", "backup_assurance", "cost_and_health", "custom"}},
			}, "goal"),
			Run: d.runPanelAutomationPlan,
		},
	}
	tools = append(tools, d.workflowAndVerifierTools()...)
	return append(tools, d.agentL3L4Tools()...)
}

func (d *Deps) runPanelModuleMap(_ context.Context, call ai.LocalCall) (any, error) {
	kw := strings.ToLower(strings.TrimSpace(arg(call.Arguments, "keyword")))
	all := allPanelModules()
	out := make([]moduleCapability, 0, len(all))
	for _, m := range all {
		if kw != "" {
			hay := strings.ToLower(m.Module + " " + m.TitleZh + " " + m.TitleEn + " " + m.Capabilities + " " + strings.Join(m.PrimaryTools, " ") + " " + strings.Join(m.APIModules(), " ") + " " + strings.Join(m.OperationPrefixes, " "))
			if !strings.Contains(hay, kw) {
				continue
			}
		}
		out = append(out, m)
	}
	// Paged so the whole map can always be read (it outgrew one tool result
	// and was cut with no way to read the rest).
	page := intArg(call.Arguments, "page", 1, 1, 1<<10)
	size := intArg(call.Arguments, "pageSize", 20, 1, 40)
	total := len(out)
	start := min((page-1)*size, total)
	end := min(start+size, total)
	result := map[string]any{
		"total":    total,
		"page":     page,
		"pageSize": size,
		"hasMore":  end < total,
		"complete": start == 0 && end == total,
		"modules":  out[start:end],
		"tip":      "任何未在专用工具中直接列出的面板功能，均可用 panel_api_catalog 按 panelApiModules 里的模块名（或板块名、operationPrefixes 里的前缀）查询，再用 panel_api_read / panel_api_call（自动带权限校验与确认卡片）操作。",
	}
	if end < total {
		result["next"] = map[string]any{"page": page + 1, "pageSize": size}
	}
	return result, nil
}

func detectAutomationScenario(goal, explicit string) string {
	explicit = strings.ToLower(strings.TrimSpace(explicit))
	if explicit != "" && explicit != "auto" {
		return explicit
	}
	g := strings.ToLower(goal)
	switch {
	case containsAny(g, "数据库", "mysql", "postgres", "redis", "慢查询", "主从", "sql", "database"):
		return "db_ops"
	case containsAny(g, "备份", "还原", "演练", "交接", "容灾", "恢复", "backup", "restore", "handover"):
		return "backup_assurance"
	case containsAny(g, "k8s", "kubernetes", "集群", "pod", "deployment", "灰度", "金丝雀", "晋级", "networkpolicy", "helm", "trivy"):
		return "k8s_delivery"
	case containsAny(g, "建站", "网站", "反代", "域名", "https", "ssl", "证书", "nginx", "website"):
		return "site_launch"
	case containsAny(g, "安全", "防火墙", "端口", "漏洞", "加固", "入侵", "cve", "security", "firewall"):
		return "security_harden"
	case containsAny(g, "故障", "排查", "502", "500", "打不开", "挂了", "崩溃", "慢", "异常", "告警", "incident", "diagnose"):
		return "incident_triage"
	case containsAny(g, "体检", "巡检", "降本", "优化", "规格", "磁盘", "成本", "rightsizing", "health"):
		return "cost_and_health"
	default:
		return "custom"
	}
}

func containsAny(text string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

func buildScenarioStages(scenario string) (titleZh, titleEn string, stages []automationStage, uiPaths []string) {
	switch scenario {
	case "site_launch":
		return "一站式建站、HTTPS 与放行", "End-to-end site launch", []automationStage{
			{Stage: 1, TitleZh: "探测主机与现有站点/端口", TitleEn: "Inspect host, sites & firewall", Risk: "read", Tools: []string{"list_hosts", "site_list", "fw_rules", "cert_list"}, Guidance: "确认目标主机、端口占用和已有站点配置"},
			{Stage: 2, TitleZh: "配置反代站点与防火墙放行", TitleEn: "Configure proxy & firewall", Risk: "L2", Tools: []string{"site_proxy", "fw_change"}, Guidance: "通过确认卡片创建反代规则并放行 80/443"},
			{Stage: 3, TitleZh: "签发 HTTPS 证书与配置拨测", TitleEn: "Issue HTTPS cert & probe", Risk: "L2", Tools: []string{"site_cert_issue", "probe_test"}, Guidance: "自动申请证书并验证域名可达性"},
			{Stage: 4, TitleZh: "验收与直达链接", TitleEn: "Verify & link", Risk: "read", Tools: []string{"ui_link"}, Guidance: "返回网站管理与拨测页面直达链接"},
		}, []string{"/operations/websites", "/security", "/probe"}
	case "incident_triage":
		return "跨模块全链路故障排查", "Cross-module incident triage", []automationStage{
			{Stage: 1, TitleZh: "全局状态与告警收敛", TitleEn: "Fleet & alert overview", Risk: "read", Tools: []string{"panel_overview", "list_alerts", "recent_changes"}, Guidance: "先看全局告警、值班待决项与近期变更"},
			{Stage: 2, TitleZh: "主机/容器/日志深度取证", TitleEn: "Host, container & log forensics", Risk: "read", Tools: []string{"host_diagnose", "host_metrics", "host_service_logs", "log_search", "audit_trace"}, Guidance: "定位根因（资源打满、服务崩溃、外部改动或配置错误）"},
			{Stage: 3, TitleZh: "低风险止血修复", TitleEn: "Targeted remediation", Risk: "L2", Tools: []string{"host_service_action", "config_restore", "k8s_workload_action"}, Guidance: "仅在确认根因后提出带回滚保护的修复操作"},
			{Stage: 4, TitleZh: "复查指标与沉淀知识", TitleEn: "Re-verify & record", Risk: "read", Tools: []string{"probe_test", "ui_link"}, Guidance: "验证服务恢复正常并附上审计/监控直达入口"},
		}, []string{"/alerts", "/audit", "/monitoring"}
	case "security_harden":
		return "主机与集群安全体检加固", "Security audit & hardening", []automationStage{
			{Stage: 1, TitleZh: "全面安全态势采集", TitleEn: "Collect security posture", Risk: "read", Tools: []string{"security_overview", "security_events", "fw_rules", "k8s_ops_audit"}, Guidance: "并行收集主机安全事件、防火墙规则、K8s 镜像 CVE 与面板外改动"},
			{Stage: 2, TitleZh: "收敛暴露面与网络策略", TitleEn: "Harden firewall & netpol", Risk: "L2", Tools: []string{"fw_change", "security_scan", "panel_api_call"}, Guidance: "关闭高危多余端口、应用 K8s NetworkPolicy 预设"},
			{Stage: 3, TitleZh: "输出加固清单与复检", TitleEn: "Verify & report", Risk: "read", Tools: []string{"ui_link"}, Guidance: "汇总已收敛风险并附上安全中心与 K8s 网络页链接"},
		}, []string{"/security", "/k8s", "/audit"}
	case "db_ops":
		return "数据库巡检、优化与备份闭环", "Database ops & backup", []automationStage{
			{Stage: 1, TitleZh: "实例状态与慢查询诊断", TitleEn: "Inspect instances & slow queries", Risk: "read", Tools: []string{"db_list", "db_slow_queries", "db_replication_status", "k8s_ops_audit"}, Guidance: "核查主机数据库与 K8s 托管数据库状态、慢 SQL 和复制延迟"},
			{Stage: 2, TitleZh: "只读执行计划分析", TitleEn: "Explain queries", Risk: "read", Tools: []string{"db_explain"}, Guidance: "对慢查询给出索引/SQL 优化建议"},
			{Stage: 3, TitleZh: "触发立即备份与校验", TitleEn: "Run backup & verify", Risk: "L2", Tools: []string{"db_backup_now", "backup_drill_run"}, Guidance: "执行备份并验证可恢复性"},
		}, []string{"/operations/databases", "/backups"}
	case "k8s_delivery":
		return "Kubernetes 全生命周期自动化", "Kubernetes end-to-end ops", []automationStage{
			{Stage: 1, TitleZh: "集群就绪度与全景体检", TitleEn: "Readiness & full audit", Risk: "read", Tools: []string{"k8s_clusters", "k8s_delivery", "k8s_ops_audit", "k8s_promote_compare"}, Guidance: "检查集群就绪度、规格优化、高可用评分、CVE 扫描、外改追踪与节点黑匣子"},
			{Stage: 2, TitleZh: "预演变更（蓝图/发布/加固/晋级）", TitleEn: "Plan changes", Risk: "L2", Tools: []string{"k8s_blueprint_apply", "k8s_release", "panel_api_call"}, Guidance: "通过标准 Plan -> Apply 或灰度发布执行变更，绝不跳过差异预演"},
			{Stage: 3, TitleZh: "日志/演练验收与交接", TitleEn: "Verify logs, drill & handover", Risk: "read", Tools: []string{"k8s_logs", "k8s_diagnose", "k8s_ops_audit", "ui_link"}, Guidance: "检查 Pod 健康、历史日志、备份演练结果与交接手册"},
		}, []string{"/k8s"}
	case "backup_assurance":
		return "备份策略、还原演练与交接保障", "Backup & DR assurance", []automationStage{
			{Stage: 1, TitleZh: "盘点主机与 K8s 备份状态", TitleEn: "Check backup posture", Risk: "read", Tools: []string{"backup_status", "backup_drill_status", "k8s_ops_audit"}, Guidance: "核查主机备份策略、上次成功时间及 K8s 演练记录"},
			{Stage: 2, TitleZh: "触发补备与沙箱还原验证", TitleEn: "Run backup & restore drill", Risk: "L2", Tools: []string{"backup_run_policy", "backup_drill_run", "panel_api_call"}, Guidance: "对缺口策略立即备份并运行还原演练"},
			{Stage: 3, TitleZh: "导出交接手册", TitleEn: "Generate handover doc", Risk: "read", Tools: []string{"k8s_ops_audit", "ui_link"}, Guidance: "生成集群交接与逃生手册并给出备份中心直达链接"},
		}, []string{"/backups", "/k8s"}
	case "cost_and_health":
		return "全站健康巡检与资源降本", "Fleet health & right-sizing", []automationStage{
			{Stage: 1, TitleZh: "采集主机与集群资源画像", TitleEn: "Collect resource profile", Risk: "read", Tools: []string{"panel_overview", "list_hosts", "host_metrics", "storage_overview", "k8s_ops_audit"}, Guidance: "识别高负载/闲置主机、磁盘余量与 K8s 超配工作负载"},
			{Stage: 2, TitleZh: "生成规格优化与高可用建议", TitleEn: "Apply right-sizing & HA", Risk: "L2", Tools: []string{"panel_api_call", "storage_grow"}, Guidance: "按需应用 K8s Right-Sizing 或高可用加固补丁"},
			{Stage: 3, TitleZh: "输出优化汇总", TitleEn: "Summarize gains", Risk: "read", Tools: []string{"ui_link"}, Guidance: "列出可回收 CPU/内存估算并附上页面直达链接"},
		}, []string{"/", "/monitoring", "/storage", "/k8s"}
	default:
		return "自定义跨模块自动化编排", "Custom cross-module automation", []automationStage{
			{Stage: 1, TitleZh: "定位目标板块与读取现状", TitleEn: "Discover & inspect", Risk: "read", Tools: []string{"panel_module_map", "panel_api_catalog", "panel_api_read"}, Guidance: "先只读获取目标资源现状与 ID，严禁凭空猜测参数"},
			{Stage: 2, TitleZh: "按风险等级执行变更", TitleEn: "Execute with confirmation", Risk: "L2", Tools: []string{"panel_api_call"}, Guidance: "调用匹配到的 V8 路由执行变更，自动经过用户确认卡片与权限校验"},
			{Stage: 3, TitleZh: "复检结果与页面直达", TitleEn: "Verify & link", Risk: "read", Tools: []string{"panel_api_read", "ui_link"}, Guidance: "复查变更后状态并提供对应板块页面链接"},
		}, []string{"/"}
	}
}

func matchRelevantCatalogRoutes(goal string, limit int) []matchedAPIRoute {
	if limit <= 0 {
		limit = 12
	}
	cat := panelCatalog()
	words := strings.FieldsFunc(strings.ToLower(goal), func(r rune) bool {
		return r == ' ' || r == ',' || r == '，' || r == '、' || r == '/' || r == '。' || r == '+' || r == '-' || r == '_'
	})
	// Expand common Chinese intent tokens into English API terms for high recall.
	cnToEn := map[string][]string{
		"网站": {"site", "website"}, "证书": {"ssl", "cert"}, "数据库": {"db", "database"},
		"防火墙": {"firewall", "fw"}, "备份": {"backup", "restore", "drill"}, "监控": {"monitor", "metric", "probe"},
		"告警": {"alert"}, "容器": {"docker", "compose"}, "集群": {"k8s", "cluster"},
		"日志": {"log", "audit"}, "文件": {"file"}, "任务": {"task", "cron"},
		"端口": {"port", "forward"}, "用户": {"user"}, "主机": {"host"},
		"扫描": {"scan", "security"}, "晋级": {"promote"}, "交接": {"handover"},
		"故障": {"alert", "diagnose", "health", "log"}, "排查": {"diagnose", "log", "audit", "alert"},
		"主站": {"site", "website"}, "优化": {"rightsizing", "availability"}, "巡检": {"audit", "availability", "health"},
	}
	expanded := make([]string, 0, len(words)*2)
	for _, w := range words {
		if w == "" {
			continue
		}
		expanded = append(expanded, w)
		for cn, ens := range cnToEn {
			if strings.Contains(w, cn) {
				expanded = append(expanded, ens...)
			}
		}
	}

	type scored struct {
		route matchedAPIRoute
		score int
	}
	hits := []scored{}
	for _, op := range cat.operations {
		hay := strings.ToLower(op.Name + " " + op.Module + " " + op.Path)
		s := 0
		for _, tok := range expanded {
			if len(tok) >= 2 && strings.Contains(hay, tok) {
				s++
			}
		}
		if s > 0 {
			hits = append(hits, scored{
				route: matchedAPIRoute{
					Operation: op.Name,
					Module:    op.Module,
					Method:    op.Method,
					Path:      op.Path,
					Params:    op.Params,
				},
				score: s,
			})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].route.Operation < hits[j].route.Operation
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]matchedAPIRoute, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.route)
	}
	return out
}

func (d *Deps) runPanelAutomationPlan(_ context.Context, call ai.LocalCall) (any, error) {
	goal := strings.TrimSpace(arg(call.Arguments, "goal"))
	scenario := detectAutomationScenario(goal, arg(call.Arguments, "scenario"))
	titleZh, titleEn, stages, uiPaths := buildScenarioStages(scenario)
	routes := matchRelevantCatalogRoutes(goal, 12)
	return map[string]any{
		"scenario":       scenario,
		"titleZh":        titleZh,
		"titleEn":        titleEn,
		"goal":           goal,
		"stages":         stages,
		"matchedRoutes":  routes,
		"suggestedPages": uiPaths,
		"executionRule":  "先并发执行第 1 阶段只读探测，拿到真实 ID 与现状后，再按阶段顺序调用变更工具或 panel_api_call（所有写操作会自动弹出确认卡片并经过权限与审计），完成后复查并用 ui_link 给出直达链接。",
	}, nil
}
