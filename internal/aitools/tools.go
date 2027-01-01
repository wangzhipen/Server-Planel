// Package aitools builds the panel-owned AI toolset: fleet and host evidence,
// read-only diagnostics, confirmed host commands, and long-term memory. Every
// host tool re-authorizes the actor against the requested host.
package aitools

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/marketrun"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/portmap"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
)

type Monitor interface {
	Snapshot(context.Context, hosts.User, string) (monitoring.Sample, error)
	History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
}

type Deps struct {
	Hosts      *hosts.AccessResolver
	Monitor    Monitor
	Exec       *hostexec.Executor
	Operations *operations.Service
	Alerts     *alerts.Service
	Tasks      *taskcenter.Service
	Audit      *audit.Service
	Docker     interface {
		Refresh(context.Context, hosts.User, string) (docker.Snapshot, error)
	}
	Agents interface {
		ByHost(context.Context, string) (agent.Record, error)
	}
	Memory   *ai.MemoryStore
	Market   *marketrun.Service
	Security *security.Service
	Probe    *probe.Service
	Backups  *backupcenter.Service
	// Duty is the duty card for one user (design D); panel_overview adds
	// its counts and the items that need a decision.
	Duty func(ctx context.Context, userID, role string) (map[string]any, error)
	// StoredChanges are the host's recorded changes with who made them
	// (design C: panel, system or outside), newest first.
	StoredChanges func(ctx context.Context, userID, role, hostID string, since time.Time) ([]map[string]any, error)
	Knowledge     *aiops.KnowledgeStore
	// Tasks holds the AI scheduled tasks (schedule_task / scheduled_tasks).
	Scheduled  *aiauto.Service
	PortMap    *portmap.Service
	Prometheus func(context.Context) string
	// HostAccess reports the AI access level of a host ("full", "readonly"
	// or "off"); fleet tools leave out what an "off" host would reveal.
	HostAccess func(context.Context, string) string
	// PanelAPI reaches every contract route as the calling user (see
	// panelapi.go); the web server sets it once it exists.
	PanelAPI PanelAPI
	// Trials put the AI's file edits on probation (design O1): watched for
	// ten minutes and put back when the service gets worse.
	Trials *trial.Service
	// K8s backs the k8s_* tools (k8s.go).
	K8s *k8s.Service
	// AI keeps the projects the assistant makes (projects.go).
	AI *ai.Service
	// PreviewDial connects to a port on a host (Agent tunnel or SSH) for
	// workspace dev previews (AG6).
	PreviewDial func(ctx context.Context, user hosts.User, hostID, target string) (net.Conn, error)
	// WebGuard replaces the public-address check of web_fetch in tests.
	WebGuard func(net.IP) bool
	// definitions builds the tools without anything behind them (Definitions).
	definitions bool
	// workspaceRun and workspaceHost stand in for the host in workspace tests.
	workspaceRun   func(ctx context.Context, hostID, script string) (hostexec.Result, error)
	workspaceHost  func(hostID string) error
	workspaceWrite func(file string, data []byte) error
	// gitForgeBase points the git platform calls at a test server.
	gitForgeBase string
	// clientExec stands in for the Windows client channel in tests.
	clientExec func(ctx context.Context, userID, deviceID, op string, args, out any) error
	// clientNative says, in tests, which native operations the client offers.
	clientNative func(op string) bool
}

// Definitions is every tool the assistant can be offered to a user of role,
// exactly as the model sees it (name, description, parameters, which calls
// need a confirmation and how risky they are), for evaluating models (plan
// A8). Nothing behind them is reachable: Run, Prepare, Verify, Undo and
// Revert are cleared, and the caller supplies its own Run.
func Definitions(role, hostID string) []ai.LocalTool {
	d := &Deps{definitions: true}
	tools := d.Toolset()(context.Background(), "eval", role, hostID, "ai-eval")
	for index := range tools {
		tools[index].Run, tools[index].Prepare, tools[index].Verify = nil, nil, nil
		tools[index].Undo, tools[index].Revert = nil, nil
		if !tools[index].ReadOnly {
			tools[index].NoVerify, tools[index].NoUndo = "evaluation", "evaluation"
		}
	}
	return tools
}

var (
	serviceName = regexp.MustCompile(`^[A-Za-z0-9@._:-]{1,128}$`)
	errNoHost   = errors.New("hostId is required; call list_hosts first")
)

func object(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func str(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func enum(description string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": description, "enum": values}
}

func integer(description string) map[string]any {
	return map[string]any{"type": "integer", "description": description}
}

func arg(arguments map[string]any, key string) string {
	value, _ := arguments[key].(string)
	return strings.TrimSpace(value)
}

func intArg(arguments map[string]any, key string, fallback, minimum, maximum int) int {
	value := fallback
	switch typed := arguments[key].(type) {
	case float64:
		value = int(typed)
	case int:
		value = typed
	}
	if value < minimum {
		value = minimum
	}
	if value > maximum {
		value = maximum
	}
	return value
}

func hostArg(call ai.LocalCall) (string, error) {
	hostID := arg(call.Arguments, "hostId")
	if hostID == "" {
		hostID = strings.TrimSpace(call.HostID)
	}
	if hostID == "" {
		return "", errNoHost
	}
	return hostID, nil
}

func round(value float64) float64 { return float64(int(value*10+0.5)) / 10 }

const hostIDHelp = "目标主机 ID（list_hosts 返回的 id）；已在界面选择主机时可省略"

// Toolset returns the tool list for one actor. Host changes are offered to
// every role that may change a host (each call still checks the user's
// level on that host and asks for confirmation); panel-wide changes stay
// with administrators.
func (d *Deps) Toolset() ai.LocalToolset {
	return func(ctx context.Context, userID, role, hostID, contextType string) []ai.LocalTool {
		admin := strings.EqualFold(role, "admin")
		operator := hosts.RoleCap(role) >= hosts.LevelOperate
		tools := []ai.LocalTool{
			{Name: "panel_overview", ReadOnly: true, Description: "全局概览：所有可访问主机的连接状态与实时 CPU/内存/磁盘/负载、正在触发的告警、最近失败的任务、Prometheus 状态、值班卡（需要你决定/已处理/观察中的数量与待决定事项）。回答全局/多主机问题时首先调用。", Parameters: object(map[string]any{}), Run: d.overview},
			{Name: "list_hosts", ReadOnly: true, Description: "列出可访问的主机（id、名称、地址、系统、连接方式、Agent 在线状态）。", Parameters: object(map[string]any{}), Run: d.listHosts},
			{Name: "host_metrics", ReadOnly: true, Description: "读取一台主机的实时指标：CPU（用户/系统/iowait）、内存、交换、负载、各挂载点磁盘、网络与磁盘 IO 速率、TCP 连接数、CPU/内存占用最高的进程。", Parameters: object(map[string]any{"hostId": str(hostIDHelp)}), Run: d.hostMetrics},
			{Name: "host_metrics_history", ReadOnly: true, Description: "读取一台主机的历史趋势（来自 Prometheus）：CPU、内存、磁盘、负载、网络的最小/平均/最大值以及最近的数据点，用于判断问题从何时开始。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "range": enum("时间范围", "1h", "6h", "24h", "7d")}), Run: d.hostHistory},
			{Name: "host_diagnose", ReadOnly: true, Description: "对一台主机做一次只读体检：负载、内存、磁盘与 inode、CPU/内存占用最高的进程、失败的 systemd 服务、监听端口、最近 1 小时的错误日志、内核 OOM/错误、Docker 容器状态。排查故障时优先使用。", Parameters: object(map[string]any{"hostId": str(hostIDHelp)}), Run: d.diagnose},
			{Name: "host_exec", ReadOnly: false, Risk: "L2", Description: "在主机上执行一条 shell 命令并返回输出与退出码。只读诊断命令（如 df、free、ps、ss、cat/tail 日志、systemctl status、journalctl、docker ps/logs）会直接执行；会修改系统的命令需要用户在界面确认后才执行。不要用它做交互式或长时间持续输出的命令。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "command": str("要执行的命令（非交互式）"), "reason": str("执行原因，展示给用户"), "timeoutSeconds": integer("超时秒数，默认 60，最大 600")}, "command"), NeedsConfirm: func(arguments map[string]any) bool { return !hostexec.ReadOnly(arg(arguments, "command")) }, RiskFor: func(arguments map[string]any) string { return hostexec.CommandRisk(arg(arguments, "command")) }, Summary: execSummary, Prepare: d.previewCommand, Run: d.exec},
			{Name: "host_service_logs", ReadOnly: true, Description: "读取一个 systemd 服务最近的日志（journalctl -u）。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "service": str("服务名，例如 nginx、mysqld"), "lines": integer("行数，默认 100，最大 500")}, "service"), Run: d.serviceLogs},
			{Name: "list_alerts", ReadOnly: true, Description: "列出告警（默认正在触发的），可按主机过滤。", Parameters: object(map[string]any{"hostId": str("可选，按主机过滤"), "state": enum("告警状态", "firing", "resolved", "pending", "all")}), Run: d.listAlerts},
			{Name: "list_tasks", ReadOnly: true, Description: "列出任务中心的任务（安装、部署、备份等），可按主机、状态过滤，包含失败原因。", Parameters: object(map[string]any{"hostId": str("可选，按主机过滤"), "status": enum("任务状态", "queued", "running", "success", "failed", "cancelled", "all"), "limit": integer("数量，默认 20")}), Run: d.listTasks},
			{Name: "host_docker", ReadOnly: true, Description: "读取主机的 Docker 状态：是否安装/运行、容器列表与状态、镜像。", Parameters: object(map[string]any{"hostId": str(hostIDHelp)}), Run: d.dockerStatus},
			{Name: "memory_save", ReadOnly: true, Description: "保存一条长期记忆，以后的对话会自动参考。scope=workspace 记项目里弄清楚的事实（端口、服务名、构建和部署方式、踩过的坑），在这个工作区的新对话里自动带上，每个工作区最多 200 条；带 id 更正已有的一条。用户偏好、主机用途等用 global / host。不要保存密码或密钥。", Parameters: object(map[string]any{"content": str("要记住的内容，一句话"), "key": str("简短标题（global / host）"), "scope": enum("global=对所有对话生效，host=只对该主机生效，workspace=只对这个工作区（项目）生效", "global", "host", "workspace"), "hostId": str("scope=host 时的主机 ID"), "workspaceId": str("scope=workspace 时的工作区，默认这次对话的工作区"), "id": str("scope=workspace 时要更正的那条记忆的 ID")}, "content"), Run: d.saveMemory},
		}
		if operator {
			tools = append(tools,
				ai.LocalTool{Name: "host_service_action", ReadOnly: false, Risk: "L2", Description: "启动/停止/重启/重载/启用/禁用一个 systemd 服务。需要用户确认。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "service": str("服务名"), "action": enum("操作", "start", "stop", "restart", "reload", "enable", "disable")}, "service", "action"), Summary: func(arguments map[string]any) string {
					return "服务操作：" + arg(arguments, "action") + " " + arg(arguments, "service")
				}, Run: d.serviceAction})
		}
		if admin {
			tools = append(tools,
				ai.LocalTool{Name: "list_audit", ReadOnly: true, Description: "查看最近的审计日志（谁在什么时候做了什么操作）。", Parameters: object(map[string]any{"hostId": str("可选，按主机过滤"), "limit": integer("数量，默认 30")}), Run: d.listAudit},
			)
		}
		tools = append(tools, d.webTools()...)
		tools = append(tools, d.projectTools(operator)...)
		tools = append(tools, d.marketTools(operator)...)
		tools = append(tools, d.blueprintTools(operator)...)
		tools = append(tools, d.drillTools(admin)...)
		tools = append(tools, d.portMapTools(admin)...)
		tools = append(tools, d.opsTools(admin)...)
		tools = append(tools, d.hostOpTools(operator)...)
		tools = append(tools, d.fileTools(operator)...)
		tools = append(tools, d.workspaceTools(operator)...)
		// The AI browser lives in the client the conversation runs in (DA2).
		if d.definitions || ai.ClientDeviceOf(ctx) != "" {
			tools = append(tools, d.browserTools(operator)...)
		}
		tools = append(tools, d.serverTools()...)
		tools = append(tools, d.configTools(operator)...)
		tools = append(tools, d.jobTools(operator)...)
		tools = append(tools, d.changeTools()...)
		tools = append(tools, d.recoveryTools(operator)...)
		tools = append(tools, d.logSearchTools()...)
		tools = append(tools, d.scheduleTools(admin)...)
		tools = append(tools, d.k8sTools(admin)...)
		tools = append(tools, d.moduleTools(operator, admin)...)
		tools = append(tools, d.uiLinkTool(), d.manualTool(), d.profileTool())
		if d.Alerts != nil && d.Monitor != nil {
			tools = append(tools, d.tuningTool())
		}
		if d.Alerts != nil && admin {
			tools = append(tools, d.alertRuleTool())
		}
		readOnlyRole := !operator
		tools = append(tools, d.panelAutomationTools()...)
		tools = append(tools, d.panelAPITools(!admin)...)
		available := tools[:0]
		for _, tool := range tools {
			// Read-only accounts only get tools that cannot change a host.
			if readOnlyRole && !tool.ReadOnly {
				continue
			}
			// A managed resource can also be changed through its dedicated
			// shortcut. Apply the same approval policy on both entry points.
			if !tool.ReadOnly && panelMutation(tool.Name) {
				if !admin {
					if tool.Prepare == nil || tool.Name != "fw_change" {
						continue
					}
					tool = previewFirewall(tool)
				} else {
					tool.AlwaysAsk = true
					tool.AdminApproval = true
				}
			}
			if d.supports(tool.Name) {
				available = append(available, tool)
			}
		}
		return d.withChangeContracts(available)
	}
}

func (d *Deps) supports(name string) bool {
	if d.definitions {
		return true
	}
	if supported, known := d.moduleSupported(name); known {
		return supported
	}
	switch name {
	case "host_metrics", "host_metrics_history":
		return d.Monitor != nil
	case "host_diagnose", "host_exec", "host_service_logs":
		return d.Exec != nil
	case "host_service_action":
		return d.Operations != nil
	case "list_alerts":
		return d.Alerts != nil
	case "list_tasks":
		return d.Tasks != nil
	case "list_audit":
		return d.Audit != nil
	case "host_docker":
		return d.Docker != nil
	case "memory_save":
		return d.Memory != nil
	case "market_search", "market_check", "market_installed", "market_install":
		return d.Market != nil
	case "port_mappings_list", "port_mapping_test", "port_mapping_create":
		return d.PortMap != nil
	case "panel_api_catalog", "panel_api_read", "panel_api_call", "recovery_list", ai.RecoveryRestoreTool, "audit_search", "audit_trace", "log_search":
		return d.PanelAPI != nil
	}
	if strings.HasPrefix(name, "browser_") {
		return d.AI != nil || d.clientExec != nil
	}
	return d.Hosts != nil
}

// previewCommand adds a read-only look at what a destructive command would
// touch (files an rm deletes, matches of find -delete, what docker prune
// drops) to the confirmation card.
func (d *Deps) previewCommand(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	summary := execSummary(call.Arguments)
	script, ok := hostexec.PreviewScript(arg(call.Arguments, "command"))
	if !ok {
		return summary, nil, nil
	}
	hostID, err := hostArg(call)
	if err != nil {
		return summary, nil, nil
	}
	result, err := d.Exec.Run(ctx, d.user(call), hostID, script, 20*time.Second)
	if err != nil || strings.TrimSpace(result.Output) == "" {
		return summary + "\n\n预览：无法预先检查影响范围，请仔细核对命令。", nil, nil
	}
	return summary + "\n\n执行前的只读预览：\n" + truncate(strings.TrimSpace(result.Output), 3000), nil, nil
}

func execSummary(arguments map[string]any) string {
	summary := "执行命令：" + arg(arguments, "command")
	if hostexec.Destructive(arg(arguments, "command")) {
		summary += "\n风险：L3 高危（可能删除数据、中断服务或断开连接，执行后难以恢复）"
	}
	if reason := arg(arguments, "reason"); reason != "" {
		summary += "\n原因：" + reason
	}
	return summary
}

func (d *Deps) hostAccess(ctx context.Context, hostID string) string {
	// The code editor is the person's own work: the setting limits the
	// assistant only (the host level is still checked).
	if d.HostAccess == nil || inIDE(ctx) {
		return ai.HostAIFull
	}
	return d.HostAccess(ctx, hostID)
}

func (d *Deps) user(call ai.LocalCall) hosts.User {
	return hosts.User{ID: call.UserID, Role: call.Role}
}

// requireLevel checks the caller's permission on a host before a change:
// arbitrary commands, background jobs and config edits need manage.
func (d *Deps) requireLevel(call ai.LocalCall, hostID string, need hosts.Level) error {
	if d.Hosts == nil {
		return hosts.RequireLevel(nil, d.user(call), hostID, need)
	}
	return hosts.RequireLevel(d.Hosts, d.user(call), hostID, need)
}

func (d *Deps) visibleHosts(call ai.LocalCall) ([]hosts.Host, error) {
	if d.Hosts == nil {
		return nil, errors.New("host inventory is unavailable")
	}
	items, err := d.Hosts.AccessibleHosts(d.user(call))
	if err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

func (d *Deps) agentStatus(ctx context.Context, host hosts.Host) string {
	if !strings.EqualFold(host.ConnectionMode, "agent") {
		return ""
	}
	if d.Agents == nil {
		return "unknown"
	}
	record, err := d.Agents.ByHost(ctx, host.ID)
	if err != nil {
		return "not_enrolled"
	}
	return liveAgentStatus(record, time.Now())
}

func hostRow(host hosts.Host) map[string]any {
	return map[string]any{"id": host.ID, "name": host.Name, "address": host.Address, "os": host.OS, "connectionMode": host.ConnectionMode, "environment": host.Environment, "enabled": host.Enabled}
}

func (d *Deps) listHosts(ctx context.Context, call ai.LocalCall) (any, error) {
	items, err := d.visibleHosts(call)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(items))
	for _, host := range items {
		row := hostRow(host)
		if status := d.agentStatus(ctx, host); status != "" {
			row["agentStatus"] = status
		}
		if access := d.hostAccess(ctx, host.ID); access != ai.HostAIFull {
			row["aiAccess"] = access
		}
		rows = append(rows, row)
	}
	return map[string]any{"total": len(rows), "hosts": rows}, nil
}

func sampleSummary(sample monitoring.Sample) map[string]any {
	disks := make([]map[string]any, 0, len(sample.Disk))
	for _, disk := range sample.Disk {
		disks = append(disks, map[string]any{"mount": disk.Mount, "usagePercent": round(disk.Usage), "usedGB": round(float64(disk.UsedBytes) / (1 << 30)), "totalGB": round(float64(disk.TotalBytes) / (1 << 30))})
	}
	var rx, tx float64
	for _, nic := range sample.Network {
		rx += nic.ReceiveRateBytes
		tx += nic.TransmitRateBytes
	}
	var readRate, writeRate float64
	for _, item := range sample.DiskIO {
		readRate += item.ReadRateBytes
		writeRate += item.WriteRateBytes
	}
	top := make([]map[string]any, 0, len(sample.ProcessTop))
	for _, process := range sample.ProcessTop {
		top = append(top, map[string]any{"pid": process.PID, "user": process.User, "name": process.Name, "cpuPercent": process.CPU, "memoryPercent": process.Memory})
	}
	result := map[string]any{
		"capturedAt": sample.CapturedAt.UTC().Format(time.RFC3339), "source": sample.Source, "hostname": sample.Hostname, "kernel": sample.Kernel,
		"uptimeHours": round(sample.UptimeSeconds / 3600), "cpu": map[string]any{"usagePercent": round(sample.CPU.Usage), "user": round(sample.CPU.User), "system": round(sample.CPU.System), "iowait": round(sample.CPU.IOWait), "cores": sample.CPU.Cores},
		"memory": map[string]any{"usagePercent": round(sample.Memory.Usage), "totalMB": sample.Memory.TotalBytes >> 20, "availableMB": sample.Memory.AvailableBytes >> 20},
		"swap":   map[string]any{"usedMB": sample.Swap.UsedBytes >> 20, "totalMB": sample.Swap.TotalBytes >> 20},
		"load":   []float64{sample.Load.One, sample.Load.Five, sample.Load.Fifteen}, "disks": disks,
		"networkKBps": map[string]any{"receive": round(rx / 1024), "transmit": round(tx / 1024)}, "diskIOKBps": map[string]any{"read": round(readRate / 1024), "write": round(writeRate / 1024)},
		"processCount": sample.ProcessCount, "tcpConnections": sample.TCPConnections, "topProcesses": top,
	}
	return result
}

func (d *Deps) overview(ctx context.Context, call ai.LocalCall) (any, error) {
	items, err := d.visibleHosts(call)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, len(items))
	var wait sync.WaitGroup
	slots := make(chan struct{}, 8)
	for index, host := range items {
		rows[index] = hostRow(host)
		if status := d.agentStatus(ctx, host); status != "" {
			rows[index]["agentStatus"] = status
		}
		if access := d.hostAccess(ctx, host.ID); access != ai.HostAIFull {
			rows[index]["aiAccess"] = access
			if access == ai.HostAIOff {
				rows[index]["note"] = "AI access to this host is turned off; do not query it"
				continue
			}
		}
		if d.Monitor == nil || !host.Enabled {
			continue
		}
		wait.Add(1)
		go func(index int, host hosts.Host) {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			collectCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			sample, sampleErr := d.Monitor.Snapshot(collectCtx, d.user(call), host.ID)
			if sampleErr != nil {
				rows[index]["reachable"] = false
				rows[index]["error"] = truncate(sampleErr.Error(), 160)
				return
			}
			if strings.EqualFold(sample.ConnectionStatus, "offline") {
				rows[index]["reachable"] = false
				rows[index]["error"] = "agent offline; last sample at " + sample.CapturedAt.UTC().Format(time.RFC3339) + " is stale and must not be reported as current"
				return
			}
			if sample.StaleAgentReport(time.Now()) {
				rows[index]["error"] = "agent sample at " + sample.CapturedAt.UTC().Format(time.RFC3339) + " is not current"
				return
			}
			maxDisk := 0.0
			maxMount := ""
			for _, disk := range sample.Disk {
				if disk.Usage > maxDisk {
					maxDisk, maxMount = disk.Usage, disk.Mount
				}
			}
			rows[index]["reachable"] = true
			rows[index]["cpuPercent"] = round(sample.CPU.Usage)
			rows[index]["memoryPercent"] = round(sample.Memory.Usage)
			rows[index]["fullestDisk"] = map[string]any{"mount": maxMount, "usagePercent": round(maxDisk)}
			rows[index]["load1"] = sample.Load.One
			rows[index]["cores"] = sample.CPU.Cores
			rows[index]["uptimeHours"] = round(sample.UptimeSeconds / 3600)
		}(index, host)
	}
	wait.Wait()
	result := map[string]any{"generatedAt": time.Now().UTC().Format(time.RFC3339), "hostCount": len(rows), "hosts": rows}
	if d.Alerts != nil {
		if firing, total, alertErr := d.Alerts.List(ctx, d.user(call), alerts.Filter{State: "firing", Limit: 10}); alertErr == nil {
			result["firingAlerts"] = map[string]any{"total": total, "items": alertRows(firing)}
		}
	}
	if d.Tasks != nil {
		if failed, total, taskErr := d.Tasks.List(ctx, call.UserID, call.Role, taskcenter.Filter{Status: taskcenter.Failed, Limit: 8}); taskErr == nil {
			result["failedTasks"] = map[string]any{"total": total, "recent": taskRows(failed)}
		}
	}
	if d.Duty != nil {
		if summary, dutyErr := d.Duty(ctx, call.UserID, call.Role); dutyErr == nil {
			result["duty"] = summary
		}
	}
	if d.Prometheus != nil {
		result["prometheus"] = d.Prometheus(ctx)
	}
	return result, nil
}

func alertRows(items []alerts.Instance) []map[string]any {
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		row := map[string]any{"rule": item.RuleName, "host": item.HostName, "hostId": item.HostID, "metric": item.Metric, "severity": item.Severity, "state": item.State, "current": round(item.CurrentValue), "threshold": item.Threshold, "operator": item.Operator}
		if item.MountPoint != "" {
			row["mount"] = item.MountPoint
		}
		if !item.FiredAt.IsZero() {
			row["firedAt"] = item.FiredAt.UTC().Format(time.RFC3339)
		}
		rows = append(rows, row)
	}
	return rows
}

func taskRows(items []taskcenter.Task) []map[string]any {
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		row := map[string]any{"id": item.ID, "name": item.Name, "status": item.Status, "hostId": item.HostID, "source": item.Source, "progress": item.Progress, "createdAt": item.CreatedAt.UTC().Format(time.RFC3339)}
		if item.ErrorMessage != "" {
			row["error"] = truncate(item.ErrorMessage, 400)
		} else if item.Message != "" {
			row["message"] = truncate(item.Message, 200)
		}
		rows = append(rows, row)
	}
	return rows
}

func (d *Deps) hostMetrics(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	sample, err := d.Monitor.Snapshot(ctx, d.user(call), hostID)
	if err != nil {
		return nil, err
	}
	result := sampleSummary(sample)
	result["hostId"] = hostID
	if strings.EqualFold(sample.ConnectionStatus, "offline") {
		return map[string]any{"hostId": hostID, "online": false, "note": "Agent 离线，以下为离线前最后一次样本，不代表当前状态", "lastSample": result}, nil
	}
	if sample.StaleAgentReport(time.Now()) {
		return map[string]any{"hostId": hostID, "note": "Agent 样本时间异常或过期，无法确认当前状态", "lastSample": result}, nil
	}
	return result, nil
}

func (d *Deps) hostHistory(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	if _, err := d.Hosts.AuthorizeHost(d.user(call), hostID); err != nil {
		return nil, hosts.ErrDenied
	}
	rangeName := arg(call.Arguments, "range")
	if rangeName == "" {
		rangeName = "1h"
	}
	points, err := d.Monitor.History(ctx, hostID, rangeName)
	if err != nil {
		return nil, err
	}
	if len(points) == 0 {
		return map[string]any{"hostId": hostID, "range": rangeName, "points": 0, "note": "该时间范围内没有历史数据"}, nil
	}
	type agg struct{ min, max, sum float64 }
	series := map[string]*agg{}
	add := func(name string, metric monitoring.Metric) {
		item := series[name]
		if item == nil {
			item = &agg{min: metric.Minimum, max: metric.Maximum}
			series[name] = item
		}
		if metric.Minimum < item.min {
			item.min = metric.Minimum
		}
		if metric.Maximum > item.max {
			item.max = metric.Maximum
		}
		item.sum += metric.Average
	}
	for _, point := range points {
		add("cpuPercent", point.CPU)
		add("memoryPercent", point.Memory)
		add("diskPercent", point.DiskUsage)
		add("load", point.Load)
		add("networkReceiveBps", point.NetworkReceive)
		add("networkTransmitBps", point.NetworkTransmit)
	}
	summary := map[string]any{}
	for name, item := range series {
		summary[name] = map[string]any{"min": round(item.min), "avg": round(item.sum / float64(len(points))), "max": round(item.max)}
	}
	recent := points
	if len(recent) > 12 {
		step := len(recent) / 12
		sampled := make([]monitoring.HistoryPoint, 0, 13)
		for index := 0; index < len(recent); index += step {
			sampled = append(sampled, recent[index])
		}
		recent = sampled
	}
	timeline := make([]map[string]any, 0, len(recent))
	for _, point := range recent {
		timeline = append(timeline, map[string]any{"at": point.CapturedAt.UTC().Format(time.RFC3339), "cpu": round(point.CPU.Average), "memory": round(point.Memory.Average), "load": round(point.Load.Average)})
	}
	return map[string]any{"hostId": hostID, "range": rangeName, "points": len(points), "summary": summary, "timeline": timeline}, nil
}

// windowsDiagnoseScript is the same read-only check-up for a Windows host.
// Each section is guarded so one unavailable source does not end the report.
const windowsDiagnoseScript = `function Section($name, [scriptblock]$body) { Write-Output "== $name"; try { & $body | Out-String -Width 200 | Write-Output } catch { Write-Output ("unavailable: " + $_.Exception.Message) } }
Section 'system / uptime' { $os = Get-CimInstance Win32_OperatingSystem; [pscustomobject]@{OS=$os.Caption; Version=$os.Version; Uptime=((Get-Date) - $os.LastBootUpTime).ToString('d\.hh\:mm'); MemoryUsedPct=[math]::Round((1 - $os.FreePhysicalMemory/$os.TotalVisibleMemorySize)*100,1); MemoryTotalGB=[math]::Round($os.TotalVisibleMemorySize/1MB,1)} | Format-List }
Section 'cpu load %' { Get-CimInstance Win32_Processor | Select-Object Name,LoadPercentage,NumberOfLogicalProcessors | Format-Table -AutoSize }
Section 'disk' { Get-CimInstance Win32_LogicalDisk -Filter "DriveType=3" | Select-Object DeviceID,@{n='SizeGB';e={[math]::Round($_.Size/1GB,1)}},@{n='FreeGB';e={[math]::Round($_.FreeSpace/1GB,1)}},@{n='UsedPct';e={[math]::Round((1-$_.FreeSpace/$_.Size)*100,1)}} | Format-Table -AutoSize }
Section 'top cpu' { Get-Process | Sort-Object CPU -Descending | Select-Object -First 10 Name,Id,@{n='CPUs';e={[math]::Round($_.CPU,0)}},@{n='MemMB';e={[math]::Round($_.WorkingSet64/1MB,0)}} | Format-Table -AutoSize }
Section 'top memory' { Get-Process | Sort-Object WorkingSet64 -Descending | Select-Object -First 8 Name,Id,@{n='MemMB';e={[math]::Round($_.WorkingSet64/1MB,0)}} | Format-Table -AutoSize }
Section 'automatic services not running' { Get-CimInstance Win32_Service -Filter "StartMode='Auto' AND State<>'Running'" | Select-Object Name,State,ExitCode,DisplayName | Format-Table -AutoSize }
Section 'listening ports' { Get-NetTCPConnection -State Listen | Sort-Object LocalPort | Select-Object -First 40 LocalAddress,LocalPort,OwningProcess,@{n='Process';e={(Get-Process -Id $_.OwningProcess -ErrorAction SilentlyContinue).Name}} | Format-Table -AutoSize }
Section 'errors in the last hour (System, Application)' { Get-WinEvent -FilterHashtable @{LogName='System','Application'; Level=1,2; StartTime=(Get-Date).AddHours(-1)} -MaxEvents 30 -ErrorAction SilentlyContinue | Select-Object TimeCreated,LogName,ProviderName,Id,@{n='Message';e={($_.Message -split "` + "`" + `n")[0]}} | Format-Table -AutoSize -Wrap }
Section 'defender' { Get-MpComputerStatus | Select-Object AMServiceEnabled,RealTimeProtectionEnabled,AntivirusSignatureAge | Format-List }
Section 'pending reboot' { Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired' }
Section 'docker' { if (Get-Command docker -ErrorAction SilentlyContinue) { docker ps -a --format '{{.Names}} {{.Status}} {{.Image}}' } else { 'docker not installed' } }`

const diagnoseScript = `export LANG=C LC_ALL=C
echo "== uptime / load"; uptime
echo "== memory (MB)"; free -m
echo "== disk"; df -hP -x tmpfs -x devtmpfs 2>/dev/null
echo "== inodes >= 80%"; df -iP -x tmpfs -x devtmpfs 2>/dev/null | awk 'NR==1 || $5+0 >= 80'
echo "== top cpu"; ps -eo pid,user,%cpu,%mem,etime,comm --sort=-%cpu 2>/dev/null | head -n 12
echo "== top memory"; ps -eo pid,user,%cpu,%mem,rss,comm --sort=-%mem 2>/dev/null | head -n 8
echo "== failed services"; systemctl --failed --no-legend --no-pager 2>/dev/null | head -n 20
echo "== listening ports"; (ss -lntup 2>/dev/null || netstat -lntup 2>/dev/null) | head -n 40
echo "== connections"; ss -s 2>/dev/null | head -n 4
echo "== errors in the last hour"; journalctl -p err -S -1h --no-pager -q 2>/dev/null | tail -n 40
echo "== kernel"; dmesg -T 2>/dev/null | grep -Ei 'oom|out of memory|segfault|i/o error|ext4-fs error|xfs.*error|blocked for more than' | tail -n 15
echo "== docker"; docker ps -a --format '{{.Names}}\t{{.Status}}\t{{.Image}}' 2>/dev/null | head -n 30
true`

func (d *Deps) diagnose(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	script := diagnoseScript
	if d.Hosts != nil {
		if host, hostErr := d.Hosts.AuthorizeHost(d.user(call), hostID); hostErr == nil && hostexec.IsWindows(host.OS) {
			script = windowsDiagnoseScript
		}
	}
	result, err := d.Exec.Run(ctx, d.user(call), hostID, script, 90*time.Second)
	if err != nil {
		return nil, err
	}
	return map[string]any{"hostId": hostID, "transport": result.Transport, "report": result.Output, "truncated": result.Truncated, "timedOut": result.TimedOut}, nil
}

func (d *Deps) exec(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	command := arg(call.Arguments, "command")
	if command == "" {
		return nil, hostexec.ErrInvalid
	}
	if !hostexec.ReadOnly(command) {
		if err := d.requireLevel(call, hostID, hosts.LevelManage); err != nil {
			return nil, err
		}
	}
	timeout := time.Duration(intArg(call.Arguments, "timeoutSeconds", 60, 5, 600)) * time.Second
	result, runErr := d.Exec.RunStoppable(ctx, d.user(call), hostID, command, timeout)
	if d.Audit != nil && !hostexec.ReadOnly(command) {
		outcome := "success"
		if runErr != nil || result.ExitCode != 0 {
			outcome = "failed"
		}
		audit.RecordBestEffort(context.WithoutCancel(ctx), d.Audit, audit.Event{UserID: call.UserID, Role: call.Role, Action: "ai.host_exec", HostID: hostID, Target: truncate(command, 200), Outcome: outcome, Message: hostexec.Describe(result)})
	}
	if runErr != nil {
		return nil, runErr
	}
	return result, nil
}

func (d *Deps) serviceLogs(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	service := arg(call.Arguments, "service")
	if !serviceName.MatchString(service) {
		return nil, hostexec.ErrInvalid
	}
	lines := intArg(call.Arguments, "lines", 100, 10, 500)
	command := fmt.Sprintf("journalctl -u %s -n %d --no-pager -q 2>/dev/null || tail -n %d /var/log/%s*.log 2>/dev/null", service, lines, lines, service)
	result, err := d.Exec.Run(ctx, d.user(call), hostID, command, 45*time.Second)
	if err != nil {
		return nil, err
	}
	return map[string]any{"hostId": hostID, "service": service, "output": result.Output, "truncated": result.Truncated}, nil
}

func (d *Deps) serviceAction(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	service, action := arg(call.Arguments, "service"), strings.ToLower(arg(call.Arguments, "action"))
	if !serviceName.MatchString(service) {
		return nil, hostexec.ErrInvalid
	}
	switch action {
	case "start", "stop", "restart", "reload", "enable", "disable":
	default:
		return nil, hostexec.ErrInvalid
	}
	result, err := d.Operations.Run(ctx, d.user(call), hostID, protocol.OperationRequest{Area: "services", Action: action, Name: service, Confirm: true})
	if err != nil {
		return nil, err
	}
	// verifyServiceAction records statusAfter from the post-change probe.
	return map[string]any{"hostId": hostID, "service": service, "action": action, "output": truncate(result.Output, 2000)}, nil
}

func (d *Deps) listAlerts(ctx context.Context, call ai.LocalCall) (any, error) {
	state := arg(call.Arguments, "state")
	if state == "" {
		state = "firing"
	}
	if state == "all" {
		state = ""
	}
	items, total, err := d.Alerts.List(ctx, d.user(call), alerts.Filter{HostID: arg(call.Arguments, "hostId"), State: state, Limit: 30})
	if err != nil {
		return nil, err
	}
	return map[string]any{"total": total, "alerts": alertRows(items)}, nil
}

func (d *Deps) listTasks(ctx context.Context, call ai.LocalCall) (any, error) {
	filter := taskcenter.Filter{HostID: arg(call.Arguments, "hostId"), Limit: intArg(call.Arguments, "limit", 20, 1, 50)}
	if status := arg(call.Arguments, "status"); status != "" && status != "all" {
		filter.Status = taskcenter.Status(status)
	}
	items, total, err := d.Tasks.List(ctx, call.UserID, call.Role, filter)
	if err != nil {
		return nil, err
	}
	return map[string]any{"total": total, "tasks": taskRows(items)}, nil
}

func (d *Deps) listAudit(ctx context.Context, call ai.LocalCall) (any, error) {
	if !strings.EqualFold(call.Role, "admin") {
		return nil, hosts.ErrDenied
	}
	items, err := d.Audit.List(ctx, audit.Filter{HostID: arg(call.Arguments, "hostId"), ExcludeAction: "api.v8.request", Limit: intArg(call.Arguments, "limit", 30, 1, 100)})
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		rows = append(rows, map[string]any{"at": item.CreatedAt.UTC().Format(time.RFC3339), "user": item.Username, "action": item.Action, "hostId": item.HostID, "target": truncate(item.Target, 160), "outcome": item.Outcome, "message": truncate(item.Message, 200)})
	}
	return map[string]any{"events": rows}, nil
}

func (d *Deps) dockerStatus(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	if _, err := d.Hosts.AuthorizeHost(d.user(call), hostID); err != nil {
		return nil, hosts.ErrDenied
	}
	// The AI catalogue does not refresh Docker as a side effect. Obtain the
	// current authorized state here, including when verifying a change.
	snapshot, err := d.Docker.Refresh(ctx, d.user(call), hostID)
	if err != nil {
		return nil, err
	}
	containers := make([]map[string]any, 0, len(snapshot.Containers))
	for _, item := range snapshot.Containers {
		containers = append(containers, map[string]any{"name": item.Name, "image": item.Image, "status": item.Status, "ports": item.Ports})
	}
	images := make([]map[string]any, 0, len(snapshot.Images))
	for _, item := range snapshot.Images {
		images = append(images, map[string]any{"repository": item.Repository, "tag": item.Tag, "size": item.Size})
	}
	return map[string]any{"hostId": hostID, "capturedAt": snapshot.Host.UpdatedAt.UTC().Format(time.RFC3339), "installed": snapshot.Host.Installed, "running": snapshot.Host.Running, "containers": containers, "images": images}, nil
}

func (d *Deps) saveMemory(ctx context.Context, call ai.LocalCall) (any, error) {
	content := arg(call.Arguments, "content")
	if content == "" {
		return nil, ai.ErrMemoryInvalid
	}
	if strings.EqualFold(arg(call.Arguments, "scope"), "workspace") {
		return d.saveWorkspaceMemory(ctx, call, content)
	}
	key := arg(call.Arguments, "key")
	if key == "" {
		key = truncate(content, 40)
	}
	entry := ai.MemoryEntry{UserID: call.UserID, Scope: ai.MemoryUser, Key: truncate(key, 150), Value: truncate(content, 3900), Source: ai.MemorySourceConversation, Evidence: ai.EvidenceObserved}
	if strings.EqualFold(arg(call.Arguments, "scope"), "host") {
		hostID := arg(call.Arguments, "hostId")
		if hostID == "" {
			hostID = call.HostID
		}
		if hostID == "" {
			return nil, errNoHost
		}
		if _, err := d.Hosts.AuthorizeHost(d.user(call), hostID); err != nil {
			return nil, hosts.ErrDenied
		}
		entry.Scope, entry.HostID, entry.ScopeID = ai.MemoryHost, hostID, hostID
	}
	// "记住…" is also captured verbatim by the chat pipeline; do not store
	// the same fact twice.
	if existing, err := d.Memory.Retrieve(ctx, ai.MemoryQuery{UserID: call.UserID, HostID: entry.HostID, Limit: 50}); err == nil {
		normalized := normalizeMemory(content)
		for _, item := range existing {
			// The pipeline kept this turn's "记住…" a moment ago; the model only
			// put the same thing in its own words.
			if item.Source == ai.MemorySourceUserExplicit && item.Scope == entry.Scope && time.Since(item.UpdatedAt) < 2*time.Minute {
				return map[string]any{"saved": true, "id": item.ID, "scope": item.Scope, "key": item.Key, "note": "already remembered"}, nil
			}
			value := normalizeMemory(item.Value)
			if value != "" && (strings.Contains(value, normalized) || strings.Contains(normalized, value)) {
				return map[string]any{"saved": true, "id": item.ID, "scope": item.Scope, "key": item.Key, "note": "already remembered"}, nil
			}
		}
	}
	saved, err := d.Memory.Put(ctx, entry)
	if err != nil {
		return nil, err
	}
	return map[string]any{"saved": true, "id": saved.ID, "scope": saved.Scope, "key": saved.Key}, nil
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && (value[cut]&0xC0) == 0x80 {
		cut--
	}
	return value[:cut] + "…"
}

func normalizeMemory(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	for _, prefix := range []string{"请记住：", "请记住:", "请记住", "记住：", "记住:", "记住", "remember:", "remember that", "remember"} {
		value = strings.TrimSpace(strings.TrimPrefix(value, prefix))
	}
	return strings.TrimRight(value, "。.!！ ")
}
