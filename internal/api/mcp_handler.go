package api

import (
	"errors"
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	core "github.com/dapenginfo/server-panel-v4/internal/mcp"
	aicore "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	mcpservice "github.com/dapenginfo/server-panel-v4/internal/service/mcp"
	"github.com/gin-gonic/gin"
)

type MCPHandler struct {
	service *mcpservice.Service
}

func NewMCPHandler(service *mcpservice.Service) *MCPHandler {
	return &MCPHandler{service: service}
}

func RegisterMCPRoutes(group *gin.RouterGroup, handler *MCPHandler) {
	group.GET(generated.GinPath("mcp.contract"), handler.Contract)
	group.GET(generated.GinPath("mcp.tools"), handler.Tools)
	group.GET(generated.GinPath("mcp.connectors"), handler.Connectors)
	group.POST(generated.GinPath("mcp.connectors.install"), handler.Install)
	group.PATCH(generated.GinPath("mcp.connector.update"), handler.Update)
	group.DELETE(generated.GinPath("mcp.connector.remove"), handler.Remove)
	group.POST(generated.GinPath("mcp.invoke"), handler.Invoke)
}

type mcpInvokeInput struct {
	HostID    string         `json:"hostId"`
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
}

func (h *MCPHandler) Contract(c *gin.Context) {
	hash, connectors, tools, err := h.service.Contract(c.Request.Context())
	if err != nil {
		writeMCPServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "contractHash": hash, "connectors": connectors, "tools": tools})
}

func (h *MCPHandler) Tools(c *gin.Context) {
	hash, tools, err := h.service.ToolList(c.Request.Context())
	if err != nil {
		writeMCPServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "contractHash": hash, "tools": tools})
}

func (h *MCPHandler) Connectors(c *gin.Context) {
	connectors, err := h.service.Connectors(c.Request.Context())
	if err != nil {
		writeMCPServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "connectors": connectors})
}

func (h *MCPHandler) Invoke(c *gin.Context) {
	actor, ok := mcpActorFromContext(c)
	if !ok {
		return
	}
	var input mcpInvokeInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid MCP request"})
		return
	}
	result, err := h.service.Invoke(c.Request.Context(), actor, input.HostID, input.Tool, input.Arguments)
	if err != nil {
		writeMCPServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tool": input.Tool, "hostId": input.HostID, "result": result})
}

func (h *MCPHandler) Install(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	actor, ok := mcpActorFromContext(c)
	if !ok {
		return
	}
	var manifest core.Manifest
	if err := c.ShouldBindJSON(&manifest); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid MCP manifest"})
		return
	}
	connector, err := h.service.Install(c.Request.Context(), actor, manifest)
	if err != nil {
		writeMCPServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "connector": connector})
}

func (h *MCPHandler) Update(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	actor, ok := mcpActorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		Enabled *bool  `json:"enabled"`
		Version string `json:"version"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid MCP connector update"})
		return
	}
	if input.Enabled != nil {
		connector, err := h.service.SetEnabled(c.Request.Context(), actor, c.Param("connectorId"), *input.Enabled)
		if err != nil {
			writeMCPServiceError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "connector": connector})
		return
	}
	connector, err := h.service.Update(c.Request.Context(), actor, c.Param("connectorId"), input.Version)
	if err != nil {
		writeMCPServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "connector": connector})
}

func (h *MCPHandler) Remove(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	actor, ok := mcpActorFromContext(c)
	if !ok {
		return
	}
	if err := h.service.Remove(c.Request.Context(), actor, c.Param("connectorId")); err != nil {
		writeMCPServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func mcpActorFromContext(c *gin.Context) (core.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return core.User{}, false
	}
	return core.User{ID: principal.ID, Username: principal.Username, Role: principal.Role}, true
}

func requireAdmin(c *gin.Context) bool {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return false
	}
	if principal.Role != "admin" {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return false
	}
	return true
}

func writeMCPServiceError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	message := "MCP request failed"
	errorCode := "MCP_REQUEST_FAILED"
	switch {
	case errors.Is(err, aicore.ErrHostAIOff), errors.Is(err, aicore.ErrHostAIReadOnly):
		status = http.StatusForbidden
		message = "AI access to this host is limited"
		errorCode = "AI_HOST_LIMITED"
	case errors.Is(err, core.ErrDenied):
		status = http.StatusForbidden
		message = "MCP tool access denied"
		errorCode = "MCP_PERMISSION_DENIED"
	case errors.Is(err, core.ErrConnectorMissing), errors.Is(err, core.ErrToolMissing):
		status = http.StatusNotFound
		message = "MCP resource not found"
		errorCode = "MCP_RESOURCE_NOT_FOUND"
	case errors.Is(err, core.ErrDisabled):
		status = http.StatusConflict
		message = "MCP connector is disabled"
		errorCode = "MCP_CONNECTOR_DISABLED"
	case errors.Is(err, core.ErrConnectorDegraded):
		status = http.StatusServiceUnavailable
		message = "MCP connector is degraded"
		errorCode = "MCP_CONNECTOR_DEGRADED"
	case errors.Is(err, core.ErrToolTimeout):
		status = http.StatusGatewayTimeout
		message = "MCP tool timed out"
		errorCode = "MCP_TOOL_TIMEOUT"
	case errors.Is(err, core.ErrAuditUnavailable), strings.Contains(strings.ToLower(err.Error()), "unavailable"):
		status = http.StatusServiceUnavailable
		message = "MCP service unavailable"
		errorCode = "MCP_UNAVAILABLE"
	case errors.Is(err, core.ErrInvalidArguments):
		status = http.StatusBadRequest
		message = "MCP tool arguments are invalid"
		errorCode = "MCP_INVALID_INPUT"
	case errors.Is(err, core.ErrInvalidManifest):
		status = http.StatusBadRequest
		message = "MCP connector manifest is invalid"
		errorCode = "MCP_INVALID_MANIFEST"
	case errors.Is(err, core.ErrConfirmation):
		status = http.StatusBadRequest
		message = "MCP mutation requires confirmation"
		errorCode = "MCP_CONFIRMATION_REQUIRED"
	case errors.Is(err, core.ErrStrongConfirmation):
		status = http.StatusBadRequest
		message = "MCP destructive mutation requires strong confirmation"
		errorCode = "MCP_STRONG_CONFIRMATION_REQUIRED"
	case errors.Is(err, core.ErrOutputTooLarge):
		status = http.StatusUnprocessableEntity
		message = "MCP tool output is too large"
		errorCode = "MCP_OUTPUT_TOO_LARGE"
	case errors.Is(err, core.ErrMutationVerification):
		status = http.StatusConflict
		message = "MCP tool verification failed"
		errorCode = "MCP_VERIFY_FAILED"
	default:
		status = http.StatusBadGateway
		message = "MCP tool execution failed"
		errorCode = "MCP_TOOL_FAILED"
	}
	// The reason is shown to the operator who triggered the call; generic
	// codes alone left "MCP tool execution failed" unexplained.
	if reason := mcpErrorReason(err, message); reason != "" {
		message += ": " + reason
	}
	c.JSON(status, gin.H{"success": false, "message": message, "errorCode": errorCode})
}

func mcpErrorReason(err error, message string) string {
	reason := strings.TrimSpace(err.Error())
	if reason == "" || strings.EqualFold(reason, message) {
		return ""
	}
	if runes := []rune(reason); len(runes) > 300 {
		reason = string(runes[:300]) + "…"
	}
	return reason
}
