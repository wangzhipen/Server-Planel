package aitools

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A discovery snapshot is descriptive only. Execution and approval must
// still check the live actor, parameters, host and workspace policy.
type panelScope struct {
	HostID       string `json:"hostId,omitempty"`
	WorkspaceID  string `json:"workspaceId,omitempty"`
	Level        string `json:"level"`
	Access       string `json:"aiAccess,omitempty"`
	Connection   string `json:"connection,omitempty"`
	AgentStatus  string `json:"agentStatus,omitempty"`
	AgentBlocked bool   `json:"agentBlocked,omitempty"`
	AgentVersion string `json:"agentVersion,omitempty"`
	ReadOnly     bool   `json:"readOnly"`
	role         string
	tools        map[string]ai.PanelToolInfo
}

func (d *Deps) controlScope(ctx context.Context, call ai.LocalCall, status bool) (panelScope, error) {
	scope := panelScope{role: call.Role, HostID: strings.TrimSpace(call.HostID), WorkspaceID: ai.ActiveWorkspace(ctx), tools: ai.PanelInventory(ctx)}
	level := hosts.RoleCap(call.Role)
	if scope.HostID != "" {
		if d.Hosts != nil {
			var err error
			level, err = d.Hosts.HostLevel(d.user(call), scope.HostID)
			if err != nil || level == hosts.LevelNone {
				return panelScope{}, hosts.ErrDenied
			}
		}
		scope.Access = d.hostAccess(ctx, scope.HostID)
		switch scope.Access {
		case ai.HostAIFull:
		case ai.HostAIReadOnly:
			level = min(level, hosts.LevelView)
		default:
			return panelScope{}, ai.ErrHostAIOff
		}
		if status && d.Hosts != nil {
			h, err := d.Hosts.AuthorizeHost(d.user(call), scope.HostID)
			if err != nil {
				return panelScope{}, err
			}
			scope.Connection = h.ConnectionMode
			if strings.EqualFold(h.ConnectionMode, "agent") {
				scope.AgentStatus = "unknown"
				if d.Agents != nil {
					rec, err := d.Agents.ByHost(ctx, h.ID)
					if err == nil {
						scope.AgentVersion = rec.Version
						scope.AgentStatus = liveAgentStatus(rec, time.Now())
					}
				}
				scope.AgentBlocked = scope.AgentStatus != "online"
			}
		}
	}
	scope.Level = level.String()
	scope.ReadOnly = level < hosts.LevelOperate
	// Direct in-process callers have no chat catalogue. They may use
	// the panel's own registration only, never the external MCP client.
	if scope.tools == nil && (call.UserID != "" || call.Role != "") {
		scope.tools = map[string]ai.PanelToolInfo{}
		for _, t := range d.Toolset()(ctx, call.UserID, call.Role, call.HostID, "panel-map") {
			scope.tools[t.Name] = ai.DescribePanelTool(t)
		}
	}
	if scope.tools != nil && !scope.ReadOnly {
		scope.ReadOnly = true
		for _, tool := range scope.tools {
			if !tool.ReadOnly {
				scope.ReadOnly = false
				break
			}
		}
	}
	return scope, nil
}

func liveAgentStatus(record agent.Record, now time.Time) string {
	if !strings.EqualFold(record.Status, "online") {
		if record.Status == "" {
			return "unknown"
		}
		return record.Status
	}
	if record.LastHeartbeat.IsZero() || record.LastHeartbeat.After(now.Add(5*time.Second)) || now.Sub(record.LastHeartbeat) > agent.OfflineAfter {
		return "stale"
	}
	return "online"
}

// Without a principal this is the static contract documentation. No
// execution method uses this shortcut.
func (s panelScope) permits(name string) bool {
	if s.tools == nil {
		return true
	}
	t, ok := s.tools[name]
	if !ok || s.ReadOnly && !t.ReadOnly {
		return false
	}
	if s.AgentBlocked && !t.ReadOnly {
		// Repair is described separately. An offline agent cannot attest
		// to the outcome of an ordinary host operation.
		return false
	}
	if s.HostID != "" && s.Level != "manage" {
		switch name {
		case "host_exec", "host_job_start", "config_edit", "config_restore", "term_open":
			return false
		}
	}
	return true
}

// Intent narrows advice only. It never authorises an operation.
func changeRequested(goal string) bool {
	g := strings.ToLower(goal)
	if containsAny(g, "只读", "不要", "无需", "不做", "只查", "仅查", "仅排查", "只排查", "只诊断", "只看", "不动", "不改", "不要改", "不要修", "不修改", "禁止", "不执行", "不要执行", "先别", "先不", "只给", "仅分析", "只分析", "仅建议", "只做检查", "read-only", "read only", "do not", "don't ", "without changing", "dry run") {
		return false
	}
	return containsAny(g, "修复", "执行变更", "安装", "重启", "启动", "重载", "停止", "开通", "放行", "启用", "关闭", "封禁", "修改", "添加", "移除", "删除", "创建", "新增", "新建", "部署", "发布", "升级", "上线", "配置反代", "配反代", "申请", "续期", "加固", "收紧", "立即备份", "做备份", "还原", "恢复", "挂载", "扩容", "接入主机", "开发", "实现", "写入", "apply ", "create ", "deploy ", "restart ", "install ", "repair ", "fix ", "update ", "restore ", "implement ")
}

func (s panelScope) planStages(scenario, goal string, stages []automationStage) []automationStage {
	selected := s.HostID != ""
	g := strings.ToLower(goal)
	cluster := containsAny(g, "k8s", "kubernetes", "集群", "pod", "helm")
	if selected && scenario == "incident_triage" && !cluster {
		stages[0] = automationStage{TitleZh: "检查当前主机", TitleEn: "Check selected host", Risk: "read", Tools: []string{"host_diagnose"}, Guidance: "优先一次聚合诊断，已有当前证据时跳过。"}
		stages[1] = automationStage{TitleZh: "按缺口补充证据", TitleEn: "Fill evidence gaps", Risk: "read", Tools: []string{"site_logs", "host_service_logs", "recent_changes"}, Guidance: "只在首步不足时读取相关站点或服务的日志及变更。"}
		if !containsAny(g, "网站", "站点", "nginx", "反代", "502", "503", "504", "website", "https") {
			stages[1].Tools = []string{"host_service_logs", "recent_changes"}
		}
	}
	out := make([]automationStage, 0, len(stages))
	for _, step := range stages {
		if s.ReadOnly && step.Risk != "read" {
			continue
		}
		if s.ReadOnly && scenario == "incident_triage" && step.Stage == 4 {
			continue
		}
		if scenario == "project_work" && step.Stage == 1 {
			switch {
			case s.WorkspaceID != "":
				step.Tools = []string{"ws_summary"}
			case containsAny(g, "域名", "端口", "domain", "port "):
				step.Tools = []string{"server_app_map"}
			case !selected:
				step.Tools = []string{"list_hosts"}
			default:
				step.Tools = []string{"ws_open"}
			}
		}
		if scenario == "agent_connection" && !selected && step.Stage == 1 {
			step.Tools = []string{"list_hosts"}
		}
		if selected && scenario == "cost_and_health" && step.Stage == 1 {
			step.Tools = []string{"host_diagnose", "storage_overview"}
			step.Guidance = "仅检查已选主机。先读取一份最新证据，缺少存储详情时再补查。"
		}
		tools := []string{}
		for _, name := range step.Tools {
			if !s.permits(name) || selected && (name == "list_hosts" || name == "panel_overview") {
				continue
			}
			if !cluster && scenario != "k8s_delivery" && strings.HasPrefix(name, "k8s_") {
				continue
			}
			if s.tools != nil && step.Risk == "read" && !s.tools[name].ReadOnly {
				continue
			}
			tools = append(tools, name)
		}
		if len(tools) == 0 {
			continue
		}
		step.Stage = len(out) + 1
		step.Tools = tools
		out = append(out, step)
	}
	return out
}

func (s panelScope) allowed(names ...string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if s.permits(name) {
			out = append(out, name)
		}
	}
	return out
}

func (s panelScope) allowsRoute(op apiOperation) bool {
	if s.tools == nil {
		return !s.ReadOnly || readOperation(op)
	}
	if op.Permission == "admin" && s.role != hosts.RoleAdmin {
		return false
	}
	if op.Permission == "host.write" && s.ReadOnly {
		return false
	}
	if readOperation(op) {
		return s.permits("panel_api_read")
	}
	return s.role == hosts.RoleAdmin && !s.ReadOnly && s.permits("panel_api_call")
}

func (s panelScope) routes(c apiCatalog) apiCatalog {
	if s.tools == nil || s.role == hosts.RoleAdmin && !s.ReadOnly && s.permits("panel_api_call") && s.permits("panel_api_read") {
		return c
	}
	out := apiCatalog{modules: map[string][]apiOperation{}, operations: map[string]apiOperation{}}
	for name, entries := range c.modules {
		for _, op := range entries {
			if s.allowsRoute(op) {
				out.modules[name] = append(out.modules[name], op)
				out.operations[op.Name] = op
			}
		}
	}
	return out
}

// The control view is a compact index of entry points, not a second tool
// registry or a grant. A verify or undo handler may decline a specific call.
type controlBoard struct {
	Module       string   `json:"module"`
	Title        string   `json:"title"`
	Reads        []string `json:"reads,omitempty"`
	Changes      []string `json:"changes,omitempty"`
	Verify       []string `json:"verify,omitempty"`
	Undo         []string `json:"undo,omitempty"`
	ReadRoutes   int      `json:"readRoutes"`
	ChangeRoutes int      `json:"changeRoutes"`
}

func (s panelScope) controlView(modules []moduleCapability) ([]controlBoard, error) {
	if s.tools == nil {
		return nil, errors.New("当前会话没有可核对的工具目录")
	}
	catalog := panelCatalog()
	out := make([]controlBoard, 0, len(modules))
	for _, m := range modules {
		board := controlBoard{Module: m.Module, Title: m.TitleZh}
		for _, name := range m.PrimaryTools {
			info := s.tools[name]
			if info.ReadOnly {
				board.Reads = append(board.Reads, name)
			} else {
				board.Changes = append(board.Changes, name)
				if info.Verify {
					board.Verify = append(board.Verify, name)
				}
				if info.Undo {
					board.Undo = append(board.Undo, name)
				}
			}
		}
		for _, module := range m.APIModules() {
			for _, op := range catalog.modules[module] {
				if !s.allowsRoute(op) {
					continue
				}
				if len(m.OperationPrefixes) != 0 {
					matched := false
					for _, prefix := range m.OperationPrefixes {
						if operationPrefixMatches(op.Name, prefix) {
							matched = true
							break
						}
					}
					if !matched {
						continue
					}
				}
				if readOperation(op) {
					board.ReadRoutes++
				} else {
					board.ChangeRoutes++
				}
			}
		}
		out = append(out, board)
	}
	return out, nil
}
