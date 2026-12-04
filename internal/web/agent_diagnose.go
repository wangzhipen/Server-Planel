package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// agentCheck is one line of an Agent diagnosis.
type agentCheck struct {
	Key    string `json:"key"`
	Status string `json:"status"` // ok, warn, fail, info
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
}

// agentCommand is something to run on the host itself.
type agentCommand struct {
	Title   string `json:"title"`
	Command string `json:"command"`
}

// reachResult is what dialling the host's management port from the panel found.
type reachResult struct {
	Port      int
	Open      bool
	Refused   bool
	TimedOut  bool
	Err       string
	Resolved  []string
	DNSFailed bool
}

type agentDiagnosis struct {
	Verdict  string         `json:"verdict"`
	Checks   []agentCheck   `json:"checks"`
	Commands []agentCommand `json:"commands"`
	PanelURL string         `json:"panelUrl"`
}

// agentTunnelReports keeps what each Agent last said about its own tunnel
// (protocol.TunnelReport), by host ID, so a diagnosis can name why the
// tunnel last dropped after the Agent has gone quiet.
var agentTunnelReports sync.Map // host ID -> tunnelReportSeen

type tunnelReportSeen struct {
	Status, LastError string
	At                time.Time
}

func rememberTunnelReport(hostID, status, lastError string, at time.Time) {
	if hostID == "" || status == "" {
		return
	}
	agentTunnelReports.Store(hostID, tunnelReportSeen{Status: status, LastError: lastError, At: at})
}

func lastTunnelReport(hostID string) (tunnelReportSeen, bool) {
	value, ok := agentTunnelReports.Load(hostID)
	if !ok {
		return tunnelReportSeen{}, false
	}
	return value.(tunnelReportSeen), true
}

// agentStaleAfter is when a missing heartbeat starts to matter; Agents
// report every few seconds.
const agentStaleAfter = 90 * time.Second

func isWindowsHost(host hosts.Host) bool {
	return strings.Contains(strings.ToLower(host.OS), "windows")
}

// diagnoseAgent explains, from what the panel can see, why an Agent is not
// connected and what to check on the host. The verdict names the most
// likely cause.
func diagnoseAgent(host hosts.Host, record agent.Record, found bool, reach reachResult, panelURL string, now time.Time) agentDiagnosis {
	result := agentDiagnosis{PanelURL: panelURL, Checks: []agentCheck{}}
	add := func(key, status, title, detail string) {
		result.Checks = append(result.Checks, agentCheck{Key: key, Status: status, Title: title, Detail: detail})
	}
	online := found && strings.EqualFold(record.Status, "online") && !record.LastHeartbeat.IsZero() && now.Sub(record.LastHeartbeat) < agentStaleAfter

	switch {
	case !found:
		add("registered", "fail", "Agent 未注册 / Agent never registered", "面板没有这台主机的 Agent 记录：Agent 还没安装，或安装时注册失败（令牌过期、无法访问面板）。 / The panel has no Agent for this host: it was not installed, or registration failed (expired token, panel unreachable).")
	case online:
		add("heartbeat", "ok", "Agent 在线 / Agent is online", fmt.Sprintf("最近心跳 %s 前 · 版本 %s / last heartbeat %s ago · version %s", ago(now.Sub(record.LastHeartbeat)), record.Version, ago(now.Sub(record.LastHeartbeat)), record.Version))
	case record.LastHeartbeat.IsZero():
		add("heartbeat", "fail", "从未收到心跳 / No heartbeat ever", "Agent 已注册但从没连上来：多半是服务没有启动，或主机无法访问面板地址。 / Registered but never connected: the service is not running or cannot reach the panel.")
	default:
		add("heartbeat", "fail", "Agent 失联 / Agent stopped reporting", fmt.Sprintf("最近一次心跳在 %s（%s 前），版本 %s。 / Last heartbeat at %s (%s ago), version %s.", record.LastHeartbeat.Local().Format("2006-01-02 15:04:05"), ago(now.Sub(record.LastHeartbeat)), record.Version, record.LastHeartbeat.Local().Format("2006-01-02 15:04:05"), ago(now.Sub(record.LastHeartbeat)), record.Version))
	}

	address := strings.TrimSpace(host.Address)
	switch {
	case reach.DNSFailed:
		add("dns", "fail", "主机地址无法解析 / Host address does not resolve", fmt.Sprintf("面板解析不了 %s：检查主机地址是否填写正确。 / The panel cannot resolve %s; check the address.", address, address))
	case len(reach.Resolved) > 0 && net.ParseIP(address) == nil:
		add("dns", "ok", "主机地址可解析 / Address resolves", address+" → "+strings.Join(reach.Resolved, ", "))
	}
	portName := "SSH"
	if isWindowsHost(host) {
		portName = "RDP"
	}
	switch {
	case reach.Port == 0:
	case reach.Open:
		add("reach", "ok", "主机在线 / Host is up", fmt.Sprintf("面板能连上 %s:%d（%s）：机器开着，问题在 Agent 服务本身或它到面板的出站连接。 / The panel reaches %s:%d (%s): the machine is up, so look at the Agent service or its outbound connection.", address, reach.Port, portName, address, reach.Port, portName))
	case reach.Refused:
		add("reach", "ok", "主机在线 / Host is up", fmt.Sprintf("%s:%d 拒绝连接，但这说明机器是开着的。 / %s:%d refused the connection, which still means the machine is up.", address, reach.Port, address, reach.Port))
	case reach.TimedOut:
		add("reach", "warn", "主机无响应 / Host does not answer", fmt.Sprintf("连接 %s:%d 超时：主机可能已关机、断网，或防火墙/安全组拦截了这个端口（这不影响 Agent，Agent 是主动连面板的）。 / %s:%d timed out: the host may be off or disconnected, or a firewall drops this port (which does not affect the Agent; it connects out to the panel).", address, reach.Port, address, reach.Port))
	default:
		add("reach", "warn", "无法检测主机 / Could not check the host", reach.Err)
	}
	if seen, ok := lastTunnelReport(host.ID); ok && seen.LastError != "" && !online {
		add("tunnel", "warn", "Agent 上报的最后一次连接错误 / The last connection error the Agent reported", fmt.Sprintf("%s（%s 前上报，当时状态 %s） / %s (reported %s ago, tunnel %s)", seen.LastError, ago(now.Sub(seen.At)), seen.Status, seen.LastError, ago(now.Sub(seen.At)), seen.Status))
	}
	if panelURL != "" {
		add("panel", "info", "Agent 需要能访问面板 / The Agent must reach the panel", fmt.Sprintf("Agent 主动连接 %s。如果面板换过地址或域名，主机上 Agent 配置里的 panelUrl 要同步修改。 / The Agent connects out to %s. If the panel moved, update panelUrl in the Agent's config on the host.", panelURL, panelURL))
	}

	switch {
	case online:
		result.Verdict = "Agent 工作正常。 / The Agent is working."
	case !found:
		result.Verdict = "Agent 还没装好：在主机详情获取安装命令，到主机上执行。 / The Agent is not installed yet: copy the install command from the host page and run it on the host."
	case reach.TimedOut || reach.DNSFailed:
		result.Verdict = "主机本身可能离线（关机、断网或地址错误）。先确认机器在运行、网络正常。 / The host itself may be offline (powered off, disconnected or a wrong address). Check that the machine is running."
	default:
		result.Verdict = "机器在线但 Agent 没连上：多半是 Agent 服务停了，或主机访问不到面板地址。按下面的命令在主机上检查。 / The machine is up but the Agent is not connected: the service probably stopped, or the host cannot reach the panel. Run the commands below on the host."
	}

	if isWindowsHost(host) {
		result.Commands = []agentCommand{
			{Title: "查看服务状态 / Service status", Command: "Get-Service ServerPanelAgent"},
			{Title: "重启服务 / Restart the service", Command: "Restart-Service ServerPanelAgent"},
			{Title: "查看配置中的面板地址 / Panel address in the config", Command: `Get-Content "$env:ProgramData\ServerPanel\Agent\config.json"`},
		}
		if panelURL != "" {
			result.Commands = append(result.Commands, agentCommand{Title: "测试能否访问面板 / Can the host reach the panel", Command: "curl.exe -k -sS -o NUL -w '%{http_code}' " + powerShellSingleQuote(panelURL+"/health")})
		}
	} else {
		result.Commands = []agentCommand{
			{Title: "查看服务状态 / Service status", Command: "sudo systemctl status server-panel-agent-v8 --no-pager"},
			{Title: "查看最近日志 / Recent logs", Command: "sudo journalctl -u server-panel-agent-v8 -n 80 --no-pager"},
			{Title: "重启服务 / Restart the service", Command: "sudo systemctl restart server-panel-agent-v8"},
			{Title: "查看配置中的面板地址 / Panel address in the config", Command: "sudo grep -o '\"panelUrl\"[^,]*' /etc/server-panel-agent-v8/config.json"},
		}
		if panelURL != "" {
			result.Commands = append(result.Commands, agentCommand{Title: "测试能否访问面板 / Can the host reach the panel", Command: "curl -k -sS -o /dev/null -w '%{http_code}\\n' " + shellSingleQuote(panelURL+"/health")})
		}
	}
	return result
}

func ago(duration time.Duration) string {
	switch {
	case duration < time.Minute:
		return strconv.Itoa(int(duration.Seconds())) + "s"
	case duration < time.Hour:
		return strconv.Itoa(int(duration.Minutes())) + "m"
	case duration < 48*time.Hour:
		return strconv.Itoa(int(duration.Hours())) + "h"
	}
	return strconv.Itoa(int(duration.Hours()/24)) + "d"
}

// probeHostPort resolves the host's address and dials its management port.
func probeHostPort(ctx context.Context, host hosts.Host) reachResult {
	port := host.SSHPort
	if isWindowsHost(host) {
		port = host.RDPPort
		if port == 0 {
			port = 3389
		}
	}
	if port <= 0 || port > 65535 {
		port = 22
	}
	result := reachResult{Port: port}
	address := strings.Trim(strings.TrimSpace(host.Address), "[]")
	if address == "" {
		result.Port = 0
		return result
	}
	if net.ParseIP(address) == nil {
		lookup, cancel := context.WithTimeout(ctx, 4*time.Second)
		addresses, err := net.DefaultResolver.LookupHost(lookup, address)
		cancel()
		if err != nil || len(addresses) == 0 {
			result.DNSFailed = true
			return result
		}
		if len(addresses) > 4 {
			addresses = addresses[:4]
		}
		result.Resolved = addresses
	}
	dialer := net.Dialer{Timeout: 4 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(address, strconv.Itoa(port)))
	if err == nil {
		_ = conn.Close()
		result.Open = true
		return result
	}
	var netErr net.Error
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		result.Refused = true
	case errors.As(err, &netErr) && netErr.Timeout(), errors.Is(err, context.DeadlineExceeded):
		result.TimedOut = true
	default:
		result.Err = err.Error()
		if strings.Contains(strings.ToLower(err.Error()), "refused") {
			result.Refused, result.Err = true, ""
		}
	}
	return result
}

// diagnoseAgentRoute answers POST /api/v8/hosts/{hostId}/agent/diagnose.
func (s *Server) diagnoseAgentRoute(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok || s.services.Hosts == nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: principal.ID, Role: principal.Role}, c.Param("hostId"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return
	}
	var record agent.Record
	found := false
	if s.services.Agents != nil {
		if current, lookupErr := s.services.Agents.ByHost(c.Request.Context(), host.ID); lookupErr == nil && current.AgentID != "" {
			record, found = current, true
		}
	}
	reach := reachResult{}
	if host.Enabled {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		reach = probeHostPort(ctx, host)
		cancel()
	}
	panelURL := strings.TrimRight(s.runtimeMetadataForRequest(c.Request).PanelBaseURL, "/")
	result := diagnoseAgent(host, record, found, reach, panelURL, time.Now())
	c.JSON(http.StatusOK, gin.H{"success": true, "verdict": result.Verdict, "checks": result.Checks, "commands": result.Commands, "panelUrl": result.PanelURL})
}

func registerAgentDiagnoseRoute(group *gin.RouterGroup, s *Server) {
	group.POST(generated.GinPath("hosts.agent.diagnose"), s.diagnoseAgentRoute)
}
