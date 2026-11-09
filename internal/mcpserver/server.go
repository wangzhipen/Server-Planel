// Package mcpserver makes the panel a real Model Context Protocol peer:
// Server answers MCP clients over Streamable HTTP (JSON-RPC 2.0 on one POST
// endpoint, bearer-token authenticated), and Client calls tools on external
// MCP servers so the panel's AI can use them.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

const (
	ServerPath      = "/mcp"
	protocolVersion = "2025-03-26"
	maxRequestBytes = 1 << 20
)

var supportedVersions = map[string]bool{"2024-11-05": true, "2025-03-26": true, "2025-06-18": true}

// Server is the panel's MCP endpoint.
type Server struct {
	AI      *ai.Service
	Audit   audit.Recorder
	Version string
	// User re-reads the token owner on every request, so a disabled user's
	// or a demoted administrator's token stops working at once.
	User func(ctx context.Context, id string) (username, role string, err error)
	// Knowledge, when set, is offered as a resource.
	Knowledge interface {
		List(limit int) []aiops.KnowledgeEntry
	}

	once  sync.Once
	rate  *rateLimiter
	tasks *taskStore
}

func (s *Server) init() {
	s.once.Do(func() {
		s.rate = &rateLimiter{windows: map[string][]time.Time{}}
		s.tasks = &taskStore{items: map[string]*task{}}
	})
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// clientIP is the caller's address. Behind the panel's own nginx the
// connection comes from loopback and the real address is in X-Real-IP (or
// the first X-Forwarded-For hop); those headers are trusted from loopback
// only, so a remote caller cannot claim another address.
func clientIP(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		host = request.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if real := strings.TrimSpace(request.Header.Get("X-Real-IP")); real != "" {
			return real
		}
		if forwarded := strings.TrimSpace(strings.Split(request.Header.Get("X-Forwarded-For"), ",")[0]); forwarded != "" {
			return forwarded
		}
	}
	return host
}

func (s *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	switch request.Method {
	case http.MethodPost:
	case http.MethodDelete:
		// Sessions are stateless; ending one needs no work.
		writer.WriteHeader(http.StatusNoContent)
		return
	default:
		// No server-initiated stream: this server never pushes messages.
		writer.Header().Set("Allow", "POST, DELETE")
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s == nil || s.AI == nil {
		http.Error(writer, "MCP server unavailable", http.StatusServiceUnavailable)
		return
	}
	s.init()
	secret := strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
	token, err := s.AI.MCPTokenUser(request.Context(), secret)
	if err != nil {
		writer.Header().Set("WWW-Authenticate", `Bearer realm="server-panel-mcp"`)
		http.Error(writer, "invalid or expired MCP access token", http.StatusUnauthorized)
		return
	}
	remote := clientIP(request)
	if !token.AllowsIP(remote) {
		audit.RecordBestEffort(request.Context(), s.Audit, audit.Event{UserID: token.UserID, Action: "mcp.server.denied", Target: token.Name, Outcome: "failed", Message: "MCP token " + token.Name + " [" + token.ID + "] used from " + remote + ", outside its allowed addresses"})
		http.Error(writer, "this token may not be used from your address", http.StatusForbidden)
		return
	}
	username, role := token.Username, "readonly"
	if s.User != nil {
		username, role, err = s.User(request.Context(), token.UserID)
		if err != nil {
			http.Error(writer, "the token owner is disabled", http.StatusUnauthorized)
			return
		}
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, maxRequestBytes+1))
	if err != nil || len(body) > maxRequestBytes {
		http.Error(writer, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	trimmed := strings.TrimSpace(string(body))
	caller := caller{server: s, token: token, username: username, role: role, remote: remote}
	var responses []rpcResponse
	if strings.HasPrefix(trimmed, "[") {
		var batch []rpcRequest
		if json.Unmarshal(body, &batch) != nil {
			writeJSON(writer, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}})
			return
		}
		for _, item := range batch {
			if response, ok := caller.handle(request.Context(), item); ok {
				responses = append(responses, response)
			}
		}
		if len(responses) == 0 {
			writer.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(writer, responses)
		return
	}
	var single rpcRequest
	if json.Unmarshal(body, &single) != nil {
		writeJSON(writer, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}})
		return
	}
	response, ok := caller.handle(request.Context(), single)
	if !ok {
		writer.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(writer, response)
}

func writeJSON(writer http.ResponseWriter, value any) {
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(value)
}

type caller struct {
	server   *Server
	token    ai.MCPToken
	username string
	role     string
	remote   string
}

const instructions = `Tools of a self-hosted server management panel: fleet overview, host metrics and diagnostics, logs, services, Docker, alerts, security center, synthetic monitoring, backups and the operations knowledge base.
- Read-only tools run directly. Tools that change anything need a token with the operate scope. Destructive (L3) actions always wait for an administrator's approval in the panel; tokens with an approval policy hold every change.
- The panel is fully reachable: dedicated tools cover hosts, files, websites, cron, firewall, processes, services, Docker, databases, backups, security, monitoring, apps and Kubernetes; panel_api_catalog / panel_api_read / panel_api_call reach every other page (users, host groups, settings, certificates, deployments, workflows, remote desktop, VMs).
- Results are JSON {ok, summary, data}; read summary first.
- Any tool takes "async": true to run in the background; then poll mcp_task_status with the returned taskId (mcp_task_cancel stops it). Use it for long commands.
- Under a token that needs approval, a change returns status pending_approval and an approvalId; an administrator approves it in the panel, then mcp_approval_status returns the result.
- Resources: host list, panel overview, alerts, reports, knowledge, runbooks. Prompts: ready-made troubleshooting flows.`

// helperTools are answered by this server itself, not by a panel tool.
var helperTools = []map[string]any{
	{"name": "mcp_task_status", "title": "任务 · 查询后台任务", "description": "Status and, when finished, the result of a tool started with async=true.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"taskId": map[string]any{"type": "string"}}, "required": []any{"taskId"}}, "annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false}},
	{"name": "mcp_task_cancel", "title": "任务 · 取消后台任务", "description": "Cancel a tool started with async=true.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"taskId": map[string]any{"type": "string"}}, "required": []any{"taskId"}}, "annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false}},
	{"name": "mcp_approval_status", "title": "审批 · 查询待批准的修改", "description": "Whether a change held for approval was approved, rejected or has expired, and its result once it ran.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"approvalId": map[string]any{"type": "string"}}, "required": []any{"approvalId"}}, "annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false}},
}

// toolGroup labels a tool for clients that show titles, so 40-odd tools
// read as a handful of groups.
func toolGroup(name string) string {
	for _, rule := range [][2]string{
		{"host_job", "主机 · 后台作业"}, {"host_service", "主机 · 服务"}, {"host_docker", "主机 · Docker"}, {"host_metrics", "主机 · 监控"},
		{"host_query", "主机 · 网站/计划任务/防火墙/进程"}, {"host_change", "主机 · 网站/计划任务/防火墙/进程"}, {"file_", "主机 · 文件"}, {"k8s_", "Kubernetes"},
		{"host_", "主机"}, {"config_", "主机 · 配置文件"}, {"security", "安全中心"}, {"probe", "拨测"}, {"backup", "备份"},
		{"market", "应用市场"}, {"port_mapping", "端口映射"}, {"knowledge", "知识库"}, {"runbook", "预案"}, {"panel_api", "面板接口"},
		{"alert", "告警"}, {"list_alerts", "告警"}, {"agent_", "Agent"}, {"schedule", "定时任务"}, {"list_", "面板"}, {"panel_", "面板"},
	} {
		if strings.HasPrefix(name, rule[0]) {
			return rule[1]
		}
	}
	return "面板"
}

// withAsync adds the async switch to a tool's input schema.
func withAsync(schema any) map[string]any {
	source, _ := schema.(map[string]any)
	out := map[string]any{"type": "object"}
	for key, value := range source {
		out[key] = value
	}
	properties := map[string]any{}
	if existing, ok := out["properties"].(map[string]any); ok {
		for key, value := range existing {
			properties[key] = value
		}
	}
	properties["async"] = map[string]any{"type": "boolean", "description": "Run in the background and return a taskId to poll with mcp_task_status."}
	out["properties"] = properties
	return out
}

// envelope is the one result shape every tool returns to MCP clients.
func envelope(value any) map[string]any {
	summary := ""
	if object, ok := value.(map[string]any); ok {
		for _, key := range []string{"summary", "message", "status"} {
			if text, ok := object[key].(string); ok && strings.TrimSpace(text) != "" {
				summary = text
				break
			}
		}
		if summary == "" {
			summary = fmt.Sprintf("返回 %d 个字段", len(object))
		}
	} else if list, ok := value.([]any); ok {
		summary = fmt.Sprintf("返回 %d 项", len(list))
	} else if text, ok := value.(string); ok {
		summary = text
		if len([]rune(summary)) > 200 {
			summary = string([]rune(summary)[:200]) + "…"
		}
	}
	return map[string]any{"ok": true, "summary": summary, "data": value}
}

func toolResult(value map[string]any, isError bool) map[string]any {
	encoded, _ := json.MarshalIndent(value, "", "  ")
	text := string(encoded)
	if len(text) > 200000 {
		text = text[:200000] + "\n…(truncated)"
	}
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "structuredContent": value, "isError": isError}
}

func errorResult(err error) map[string]any {
	code := "EXECUTION_FAILED"
	switch {
	case errors.Is(err, ai.ErrToolNeedsScope):
		code = "SCOPE_REQUIRED"
	case errors.Is(err, ai.ErrToolTooRisky):
		code = "RISK_REFUSED"
	case errors.Is(err, ai.ErrHostNotAllowed):
		code = "HOST_NOT_ALLOWED"
	case errors.Is(err, ai.ErrNotFound):
		code = "NOT_FOUND"
	}
	return toolResult(map[string]any{"ok": false, "error": map[string]any{"code": code, "message": err.Error()}}, true)
}

// handle answers one request; notifications (no id) get no response.
func (c caller) handle(ctx context.Context, request rpcRequest) (rpcResponse, bool) {
	notification := len(request.ID) == 0 || string(request.ID) == "null"
	response := rpcResponse{JSONRPC: "2.0", ID: request.ID}
	if request.JSONRPC != "2.0" || request.Method == "" {
		response.Error = &rpcError{Code: -32600, Message: "invalid request"}
		return response, !notification
	}
	// Every request counts towards the token's rate, so a runaway client
	// is held back before it reaches a host.
	if request.Method != "initialize" && !strings.HasPrefix(request.Method, "notifications/") && !c.server.rate.allow(c.token.ID, c.token.Rate()) {
		response.Error = &rpcError{Code: -32000, Message: fmt.Sprintf("rate limit: at most %d requests a minute for this token", c.token.Rate())}
		if c.server.rate.note(c.token.ID) {
			audit.RecordBestEffort(ctx, c.server.Audit, audit.Event{UserID: c.token.UserID, Username: c.username, Role: c.role, Action: "mcp.server.limited", Target: c.token.Name, Outcome: "failed", Message: fmt.Sprintf("MCP token %s [%s] from %s held back at %d requests a minute", c.token.Name, c.token.ID, c.remote, c.token.Rate())})
		}
		return response, !notification
	}
	switch request.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(request.Params, &params)
		version := protocolVersion
		if supportedVersions[params.ProtocolVersion] {
			version = params.ProtocolVersion
		}
		response.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}, "resources": map[string]any{"listChanged": false, "subscribe": false}, "prompts": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "server-panel", "title": "服务器运维面板", "version": firstNonEmpty(c.server.Version, "v1")},
			"instructions":    instructions,
		}
	case "ping":
		response.Result = map[string]any{}
	case "tools/list":
		tools := c.server.AI.ServerToolsFor(ctx, c.token, c.role)
		list := make([]map[string]any, 0, len(tools)+len(helperTools))
		for _, tool := range tools {
			list = append(list, map[string]any{
				"name":        tool.Name,
				"title":       toolGroup(tool.Name) + " · " + tool.Name,
				"description": tool.Description,
				"inputSchema": withAsync(tool.Parameters),
				"annotations": map[string]any{"readOnlyHint": tool.ReadOnly, "destructiveHint": tool.Risk == "L3", "openWorldHint": false},
			})
		}
		list = append(list, helperTools...)
		response.Result = map[string]any{"tools": list}
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if json.Unmarshal(request.Params, &params) != nil || params.Name == "" {
			response.Error = &rpcError{Code: -32602, Message: "invalid params"}
			break
		}
		result, rpcErr := c.call(ctx, params.Name, params.Arguments)
		response.Result, response.Error = result, rpcErr
	case "resources/list":
		response.Result = map[string]any{"resources": c.resources()}
	case "resources/templates/list":
		response.Result = map[string]any{"resourceTemplates": []any{
			map[string]any{"uriTemplate": "panel://hosts/{hostId}", "name": "主机指标", "description": "One host's current metrics.", "mimeType": "application/json"},
			map[string]any{"uriTemplate": "panel://reports/{reportId}", "name": "报告", "description": "One report or process record, as Markdown.", "mimeType": "text/markdown"},
		}}
	case "resources/read":
		var params struct {
			URI string `json:"uri"`
		}
		if json.Unmarshal(request.Params, &params) != nil || params.URI == "" {
			response.Error = &rpcError{Code: -32602, Message: "invalid params"}
			break
		}
		contents, err := c.readResource(ctx, params.URI)
		if err != nil {
			response.Error = &rpcError{Code: -32002, Message: err.Error()}
			break
		}
		response.Result = map[string]any{"contents": []any{contents}}
	case "prompts/list":
		response.Result = map[string]any{"prompts": c.prompts(ctx)}
	case "prompts/get":
		var params struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		if json.Unmarshal(request.Params, &params) != nil || params.Name == "" {
			response.Error = &rpcError{Code: -32602, Message: "invalid params"}
			break
		}
		prompt, ok := c.prompt(ctx, params.Name, params.Arguments)
		if !ok {
			response.Error = &rpcError{Code: -32602, Message: "unknown prompt: " + params.Name}
			break
		}
		response.Result = prompt
	default:
		if strings.HasPrefix(request.Method, "notifications/") {
			return response, false
		}
		response.Error = &rpcError{Code: -32601, Message: "method not found: " + request.Method}
	}
	return response, !notification
}

// call runs one tool: a helper of this server, a background start, or a
// panel tool; every panel tool call is audited with the token it used.
func (c caller) call(ctx context.Context, name string, arguments map[string]any) (map[string]any, *rpcError) {
	switch name {
	case "mcp_task_status", "mcp_task_cancel":
		item, ok := c.server.tasks.get(c.token.ID, stringValue(arguments["taskId"]))
		if !ok {
			return errorResult(fmt.Errorf("%w: no such task for this token", ai.ErrNotFound)), nil
		}
		if name == "mcp_task_cancel" {
			item.cancel()
		}
		return toolResult(map[string]any{"ok": true, "summary": "任务状态：" + item.state(), "data": item.view()}, false), nil
	case "mcp_approval_status":
		approval, err := c.server.AI.MCPApprovalFor(ctx, c.token.ID, stringValue(arguments["approvalId"]))
		if err != nil {
			return errorResult(err), nil
		}
		return toolResult(map[string]any{"ok": true, "summary": "审批状态：" + approval.Status, "data": map[string]any{"status": approval.Status, "tool": approval.Tool, "result": approval.Result, "error": approval.Error, "decidedBy": approval.DecidedBy}}, false), nil
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	async, _ := arguments["async"].(bool)
	delete(arguments, "async")
	run := func(runCtx context.Context) (any, error) {
		started := time.Now()
		value, err := c.server.AI.CallServerToolFor(runCtx, c.token, c.username, c.role, name, arguments)
		outcome, message := "success", "MCP token "+c.token.Name+" ["+c.token.ID+"] from "+c.remote
		if err != nil {
			outcome = "failed"
			message += " — error: " + failureNote(err)
		}
		completed := time.Now()
		audit.RecordBestEffort(context.WithoutCancel(runCtx), c.server.Audit, audit.Event{UserID: c.token.UserID, Username: c.username, Role: c.role, Action: "mcp.server.call", Target: name, HostID: stringValue(arguments["hostId"]), Outcome: outcome, StartedAt: &started, CompletedAt: &completed, Message: message})
		return value, err
	}
	if async {
		item := c.server.tasks.start(c.token.ID, name, run)
		if item == nil {
			return errorResult(errors.New("MCP task capacity reached; wait for an active task to finish")), nil
		}
		return toolResult(map[string]any{"ok": true, "summary": "已在后台开始，用 mcp_task_status 查询", "data": item.view()}, false), nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	value, err := run(callCtx)
	cancel()
	if errors.Is(err, ai.ErrToolNotExposed) {
		return nil, &rpcError{Code: -32602, Message: "unknown tool: " + name}
	}
	if err != nil {
		return errorResult(err), nil
	}
	return toolResult(envelope(value), false), nil
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
