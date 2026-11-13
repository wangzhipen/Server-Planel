package aitools

import (
	"context"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
)

// Host operations are the closed vocabulary behind the panel's websites,
// cron, firewall, process, port, network and log pages. host_query reads,
// host_change makes the same changes as those pages (each one confirmed).

var hostQueryActions = map[string][]string{
	"overview":  {"get"},
	"services":  {"list", "status", "logs"},
	"processes": {"list"},
	"ports":     {"list", "connections"},
	"firewall":  {"status"},
	"network":   {"status", "interfaces", "routes", "dns", "ports", "connections", "ping", "traceroute", "lookup", "tcp_check", "http_check"},
	"website":   {"list", "status", "config", "access_logs", "error_logs", "ssl_status"},
	"cron":      {"list", "logs"},
	"logs":      {"read"},
	"database":  {"status", "redis_status", "postgres_status"},
	"security":  {"scan"},
}

var hostChangeActions = map[string][]string{
	"website":   {"create", "update", "delete", "enable", "disable", "install"},
	"cron":      {"create", "update", "delete", "enable", "disable", "run", "adopt"},
	"firewall":  {"open", "close"},
	"processes": {"terminate"},
}

func actionList(table map[string][]string) string {
	parts := []string{}
	for _, area := range []string{"overview", "services", "processes", "ports", "firewall", "network", "website", "cron", "logs", "database", "security"} {
		if actions, ok := table[area]; ok {
			parts = append(parts, area+": "+strings.Join(actions, "/"))
		}
	}
	return strings.Join(parts, "；")
}

func allowedAction(table map[string][]string, area, action string) bool {
	for _, item := range table[area] {
		if item == action {
			return true
		}
	}
	return false
}

func keys(table map[string][]string) []string {
	out := []string{}
	for _, area := range []string{"overview", "services", "processes", "ports", "firewall", "network", "website", "cron", "logs", "database", "security"} {
		if _, ok := table[area]; ok {
			out = append(out, area)
		}
	}
	return out
}

func hostOpParameters(table map[string][]string) map[string]any {
	return object(map[string]any{
		"hostId":   str(hostIDHelp),
		"area":     enum("功能区域", keys(table)...),
		"action":   str("操作，取值见工具说明中该区域的列表"),
		"name":     str("名称：服务名 / 计划任务名 / 防火墙端口（如 8080/tcp、3000-3010/udp）/ logs 的服务名"),
		"domain":   str("网站域名，或 network 诊断的目标主机/IP"),
		"root":     str("网站根目录（website create/update）"),
		"proxy":    str("反向代理目标，例如 http://127.0.0.1:3000（website create/update，可选）"),
		"port":     integer("网站端口，或 tcp_check/http_check 的端口"),
		"schedule": str("cron 表达式，5 段，例如 0 3 * * *"),
		"command":  str("计划任务要执行的命令（单行）"),
		"scope":    str("cron：user（默认）或 system；http_check：http 或 https"),
		"user":     str("cron 任务的运行用户（可选）"),
		"pid":      integer("进程号（processes terminate）"),
		"reason":   str("操作原因，展示给用户"),
	}, "area", "action")
}

func hostOpRequest(arguments map[string]any) protocol.OperationRequest {
	return protocol.OperationRequest{
		Area: strings.ToLower(arg(arguments, "area")), Action: strings.ToLower(arg(arguments, "action")),
		Name: arg(arguments, "name"), Domain: arg(arguments, "domain"), Root: arg(arguments, "root"), Proxy: arg(arguments, "proxy"),
		Port: intArg(arguments, "port", 0, 0, 65535), Schedule: arg(arguments, "schedule"), Command: arg(arguments, "command"),
		Scope: arg(arguments, "scope"), User: arg(arguments, "user"), PID: intArg(arguments, "pid", 0, 0, 1<<30),
	}
}

// hostOpRisk: deleting a site or task, killing a process and closing a
// port (which can cut off a running service or the operator) are L3.
func hostOpRisk(arguments map[string]any) string {
	request := hostOpRequest(arguments)
	switch request.Area + "." + request.Action {
	case "website.delete", "cron.delete", "processes.terminate", "firewall.close":
		return "L3"
	}
	return "L2"
}

func hostOpSummary(arguments map[string]any) string {
	request := hostOpRequest(arguments)
	parts := []string{request.Area + " " + request.Action}
	for _, item := range [][2]string{{"名称", request.Name}, {"域名", request.Domain}, {"根目录", request.Root}, {"代理", request.Proxy}, {"计划", request.Schedule}, {"命令", request.Command}, {"用户", request.User}} {
		if item[1] != "" {
			parts = append(parts, item[0]+"："+item[1])
		}
	}
	if request.Port > 0 {
		parts = append(parts, fmt.Sprintf("端口：%d", request.Port))
	}
	if request.PID > 0 {
		parts = append(parts, fmt.Sprintf("进程：%d", request.PID))
	}
	summary := "主机操作：" + strings.Join(parts, "\n")
	if hostOpRisk(arguments) == "L3" {
		summary += "\n风险：L3 高危（删除、结束进程或关闭端口，可能中断服务）"
	}
	if reason := arg(arguments, "reason"); reason != "" {
		summary += "\n原因：" + reason
	}
	return summary
}

func (d *Deps) hostOpTools(admin bool) []ai.LocalTool {
	if !d.definitions && (d.Operations == nil) {
		return nil
	}
	tools := []ai.LocalTool{{
		Name: "host_query", ReadOnly: true,
		Description: "读取主机上面板管理的各项功能（与网站、计划任务、防火墙、进程、端口、网络、日志页面相同的数据）。各区域可用的 action：" + actionList(hostQueryActions) +
			"。network 的 ping/traceroute/lookup/tcp_check/http_check 需要 domain（目标），tcp_check/http_check 还要 port；website 的 config/status/日志需要 domain；services status/logs 需要 name。",
		Parameters: hostOpParameters(hostQueryActions),
		Run:        d.hostQuery,
	}}
	if admin {
		tools = append(tools, ai.LocalTool{
			Name: "host_change", ReadOnly: false, Risk: "L2",
			Description: "在主机上做面板页面里的修改：网站（create 需要 domain、root，可选 proxy、port；update/delete/enable/disable 需要 domain；install 安装 nginx）、计划任务（create/update 需要 name、schedule、command；delete/enable/disable 需要 name；run 立即执行）、防火墙（open/close，name 为端口如 443/tcp）、结束进程（processes terminate，需要 pid）。可用 action：" + actionList(hostChangeActions) +
				"。服务启停用 host_service_action。每次都需要用户确认；删除、结束进程、关闭端口为 L3 高危。",
			Parameters: hostOpParameters(hostChangeActions),
			RiskFor:    hostOpRisk,
			Summary:    hostOpSummary,
			Run:        d.hostChange,
		})
	}
	return tools
}

func (d *Deps) hostQuery(ctx context.Context, call ai.LocalCall) (any, error) {
	request := hostOpRequest(call.Arguments)
	if !allowedAction(hostQueryActions, request.Area, request.Action) {
		return nil, fmt.Errorf("%s 不支持 %q；可用：%s", request.Area, request.Action, actionList(hostQueryActions))
	}
	return d.runHostOp(ctx, call, request)
}

func (d *Deps) hostChange(ctx context.Context, call ai.LocalCall) (any, error) {
	request := hostOpRequest(call.Arguments)
	if !allowedAction(hostChangeActions, request.Area, request.Action) {
		return nil, fmt.Errorf("%s 不支持 %q；可用：%s", request.Area, request.Action, actionList(hostChangeActions))
	}
	request.Confirm = true
	return d.runHostOp(ctx, call, request)
}

func (d *Deps) runHostOp(ctx context.Context, call ai.LocalCall, request protocol.OperationRequest) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	if err := operations.ValidateRequest(request); err != nil && err != operations.ErrConfirmation {
		return nil, fmt.Errorf("参数不完整或格式不对（%s %s）：%w", request.Area, request.Action, err)
	}
	result, err := d.Operations.Run(ctx, d.user(call), hostID, request)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"hostId": hostID, "area": result.Area, "action": result.Action, "source": result.Source}
	if text := strings.TrimSpace(result.Output); text != "" {
		out["output"] = truncate(maskSecrets(text), 16000)
	}
	if len(result.Processes) > 0 {
		processes := result.Processes
		if len(processes) > 80 {
			processes = processes[:80]
			out["note"] = "只显示前 80 个进程"
		}
		out["processes"] = processes
	}
	if len(result.Ports) > 0 {
		out["ports"] = result.Ports
	}
	if result.ExitCode != 0 {
		out["exitCode"] = result.ExitCode
	}
	return out, nil
}
