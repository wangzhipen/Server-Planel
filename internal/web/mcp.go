package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/mcp"
)

type mcpInvokeRequest struct {
	HostID    string         `json:"hostId"`
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
}

func (s *Server) mcpAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.MCPRegistry == nil || s.services.MCP == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "mcp gateway unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v7/mcp"), "/")
	parts := strings.Split(path, "/")
	if path == "" || path == "contract" {
		if request.Method != http.MethodGet {
			writeAPIError(writer, http.StatusMethodNotAllowed, "mcp contract is read-only")
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "contractHash": s.currentMCPContractHash(), "connectors": s.services.MCPRegistry.List(request.Context()), "tools": s.services.MCPRegistry.Tools(request.Context())})
		return
	}
	if path == "tools" {
		if request.Method != http.MethodGet {
			writeAPIError(writer, http.StatusMethodNotAllowed, "mcp tools are read-only")
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "contractHash": s.currentMCPContractHash(), "tools": s.services.MCPRegistry.Tools(request.Context())})
		return
	}
	if parts[0] == "invoke" {
		if request.Method != http.MethodPost || len(parts) != 1 {
			writeAPIError(writer, http.StatusMethodNotAllowed, "mcp invoke requires POST")
			return
		}
		var input mcpInvokeRequest
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		value, err := s.services.MCP.Invoke(request.Context(), mcp.User{ID: user.ID, Username: user.Username, Role: user.Role}, input.HostID, input.Tool, input.Arguments)
		if err != nil {
			writeMCPError(writer, err)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "tool": input.Tool, "hostId": input.HostID, "result": value})
		return
	}
	if parts[0] != "connectors" {
		writeAPIError(writer, http.StatusNotFound, "mcp endpoint not found")
		return
	}
	if len(parts) == 1 {
		switch request.Method {
		case http.MethodGet:
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "connectors": s.services.MCPRegistry.List(request.Context())})
			return
		case http.MethodPost:
			if user.Role != "admin" {
				writeAPIError(writer, http.StatusForbidden, "admin access required")
				return
			}
			var manifest mcp.Manifest
			if !decodeAgentRequest(writer, request, &manifest) {
				return
			}
			view, err := s.services.MCPRegistry.Install(request.Context(), manifest)
			if err != nil {
				writeMCPError(writer, err)
				return
			}
			s.recordAudit(request.Context(), user, "mcp.connector.install", "", manifest.ID, "success", "MCP connector installed")
			s.PublishRuntimeEvent("contract.changed")
			writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "connector": view})
			return
		default:
			writeAPIError(writer, http.StatusMethodNotAllowed, "mcp connector method not allowed")
			return
		}
	}
	if len(parts) != 2 || strings.TrimSpace(parts[1]) == "" || user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	id := parts[1]
	switch request.Method {
	case http.MethodDelete:
		if err := s.services.MCPRegistry.Remove(request.Context(), id); err != nil {
			writeMCPError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "mcp.connector.remove", "", id, "success", "MCP connector removed")
		s.PublishRuntimeEvent("contract.changed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
	case http.MethodPatch:
		var input struct {
			Enabled *bool  `json:"enabled"`
			Version string `json:"version"`
		}
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		if input.Enabled != nil {
			view, err := s.services.MCPRegistry.SetEnabled(request.Context(), id, *input.Enabled)
			if err != nil {
				writeMCPError(writer, err)
				return
			}
			s.recordAudit(request.Context(), user, "mcp.connector.toggle", "", id, "success", "MCP connector status changed")
			s.PublishRuntimeEvent("contract.changed")
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "connector": view})
			return
		}
		if strings.TrimSpace(input.Version) == "" {
			writeAPIError(writer, http.StatusBadRequest, "version or enabled is required")
			return
		}
		view, err := s.services.MCPRegistry.Update(request.Context(), id, input.Version)
		if err != nil {
			writeMCPError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "mcp.connector.update", "", id, "success", "MCP connector updated")
		s.PublishRuntimeEvent("contract.changed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "connector": view})
	default:
		writeAPIError(writer, http.StatusMethodNotAllowed, "mcp connector method not allowed")
	}
}

func writeMCPError(writer http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, mcp.ErrDenied):
		status = http.StatusForbidden
	case errors.Is(err, mcp.ErrConnectorMissing), errors.Is(err, mcp.ErrToolMissing):
		status = http.StatusNotFound
	case errors.Is(err, mcp.ErrDisabled):
		status = http.StatusConflict
	case strings.Contains(strings.ToLower(err.Error()), "unavailable"):
		status = http.StatusServiceUnavailable
	}
	writeAPIError(writer, status, err.Error())
}
