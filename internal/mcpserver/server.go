// Package mcpserver makes the panel a real Model Context Protocol peer:
// Server answers MCP clients over Streamable HTTP (JSON-RPC 2.0 on one POST
// endpoint, bearer-token authenticated), and Client calls tools on external
// MCP servers so the panel's AI can use them.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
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
	secret := strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
	token, err := s.AI.MCPTokenUser(request.Context(), secret)
	if err != nil {
		writer.Header().Set("WWW-Authenticate", `Bearer realm="server-panel-mcp"`)
		http.Error(writer, "invalid or expired MCP access token", http.StatusUnauthorized)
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
	caller := caller{server: s, token: token, username: username, role: role, remote: request.RemoteAddr}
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

// handle answers one request; notifications (no id) get no response.
func (c caller) handle(ctx context.Context, request rpcRequest) (rpcResponse, bool) {
	notification := len(request.ID) == 0 || string(request.ID) == "null"
	response := rpcResponse{JSONRPC: "2.0", ID: request.ID}
	if request.JSONRPC != "2.0" || request.Method == "" {
		response.Error = &rpcError{Code: -32600, Message: "invalid request"}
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
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "server-panel", "title": "服务器运维面板", "version": firstNonEmpty(c.server.Version, "v1")},
			"instructions":    "Tools of a self-hosted server management panel: fleet overview, host metrics and diagnostics, logs, services, Docker, alerts, security center, synthetic monitoring, backups and the operations knowledge base. Read-only tools run directly. Tools that change a host need a token with the operate scope; destructive (L3) actions are refused and must be done in the panel.",
		}
	case "ping":
		response.Result = map[string]any{}
	case "tools/list":
		tools := c.server.AI.ServerTools(ctx, c.token.UserID, c.role, c.token.Scope == "operate")
		list := make([]map[string]any, 0, len(tools))
		for _, tool := range tools {
			schema := tool.Parameters
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			list = append(list, map[string]any{
				"name":        tool.Name,
				"description": tool.Description,
				"inputSchema": schema,
				"annotations": map[string]any{"readOnlyHint": tool.ReadOnly, "destructiveHint": tool.Risk == "L3", "openWorldHint": false},
			})
		}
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
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		started := time.Now()
		value, err := c.server.AI.CallServerTool(callCtx, c.token.UserID, c.role, params.Name, params.Arguments, c.token.Scope == "operate")
		cancel()
		outcome := "success"
		if err != nil {
			outcome = "failed"
		}
		completed := time.Now()
		audit.RecordBestEffort(ctx, c.server.Audit, audit.Event{UserID: c.token.UserID, Username: c.username, Role: c.role, Action: "mcp.server.call", Target: params.Name, HostID: stringValue(params.Arguments["hostId"]), Outcome: outcome, StartedAt: &started, CompletedAt: &completed, Message: "MCP token " + c.token.Name + " from " + c.remote})
		if errors.Is(err, ai.ErrToolNotExposed) {
			response.Error = &rpcError{Code: -32602, Message: "unknown tool: " + params.Name}
			break
		}
		if err != nil {
			response.Result = map[string]any{"content": []any{map[string]any{"type": "text", "text": err.Error()}}, "isError": true}
			break
		}
		encoded, _ := json.MarshalIndent(value, "", "  ")
		text := string(encoded)
		if len(text) > 200000 {
			text = text[:200000] + "\n…(truncated)"
		}
		response.Result = map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": false}
	default:
		if strings.HasPrefix(request.Method, "notifications/") {
			return response, false
		}
		response.Error = &rpcError{Code: -32601, Message: "method not found: " + request.Method}
	}
	return response, !notification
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
