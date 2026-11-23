package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/gin-gonic/gin"
)

// Skills, slash commands and MCP servers from files (DA9): what the input
// box's "/" menu and the extensions dialog list for a conversation or a
// workspace, and turning an MCP server on or off. Any signed-in user, for
// their own conversations and workspaces only; the client device (the
// Windows client the page runs in) adds the person's own files.

func registerAIExtensionRoutes(group *gin.RouterGroup, h *AIExtraHandler) {
	group.GET(generated.GinPath("ai.extensions"), h.Extensions)
	group.POST(generated.GinPath("ai.extensions.mcp.approve"), h.ApproveExtensionMCP)
	group.POST(generated.GinPath("ai.extensions.mcp.revoke"), h.RevokeExtensionMCP)
}

// extensionScope is the user, their workspaces for the request and a
// context that names their computer.
func (h *AIExtraHandler) extensionScope(c *gin.Context, conversationID, workspaceID, device string) (context.Context, string, string, []core.Workspace, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return nil, "", "", nil, false
	}
	if h == nil || h.Core == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
		return nil, "", "", nil, false
	}
	ctx := c.Request.Context()
	if device = strings.TrimSpace(device); device != "" && len(device) <= 80 {
		ctx = core.WithClientDevice(ctx, device)
	}
	var workspaces []core.Workspace
	if id := strings.TrimSpace(workspaceID); id != "" {
		ws, err := h.Core.Workspace(ctx, actor.ID, id)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "workspace not found"})
			return nil, "", "", nil, false
		}
		workspaces = []core.Workspace{ws}
	} else if id := strings.TrimSpace(conversationID); id != "" {
		list, err := h.Core.ConversationWorkspaces(ctx, actor.ID, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "workspaces could not be read"})
			return nil, "", "", nil, false
		}
		workspaces = list
	}
	return ctx, actor.ID, actor.Role, workspaces, true
}

func (h *AIExtraHandler) Extensions(c *gin.Context) {
	ctx, userID, role, workspaces, ok := h.extensionScope(c, c.Query("conversationId"), c.Query("workspaceId"), c.Query("device"))
	if !ok {
		return
	}
	if c.Query("refresh") == "1" {
		core.ForgetExtensionFilesForUser(userID)
	}
	var servers any = []any{}
	if h.MCPClient != nil && !strings.EqualFold(role, "readonly") {
		servers = h.MCPClient.PersonalServers(ctx, userID, role, workspaces)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "skills": h.Core.SkillCatalog(ctx, userID, role, workspaces), "commands": h.Core.CommandCatalog(ctx, userID, role, workspaces), "mcp": servers})
}

func (h *AIExtraHandler) extensionMCPRequest(c *gin.Context) (generated.V8AIExtensionMCPRequest, bool) {
	var request generated.V8AIExtensionMCPRequest
	if err := c.ShouldBindJSON(&request); err != nil || strings.TrimSpace(request.Key) == "" || len(request.Key) > 300 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return request, false
	}
	if h.MCPClient == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "MCP client unavailable"})
		return request, false
	}
	return request, true
}

func (h *AIExtraHandler) ApproveExtensionMCP(c *gin.Context) {
	request, ok := h.extensionMCPRequest(c)
	if !ok {
		return
	}
	ctx, userID, role, workspaces, ok := h.extensionScope(c, request.ConversationID, request.WorkspaceId, request.Device)
	if !ok {
		return
	}
	if strings.EqualFold(role, "readonly") {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "只读账号不能启用 MCP 服务器"})
		return
	}
	server, err := h.Core.ApproveMCP(ctx, userID, role, workspaces, request.Key, request.Fingerprint)
	if err != nil {
		switch {
		case errors.Is(err, core.ErrMCPServerNotFound):
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "MCP server not found"})
		case errors.Is(err, core.ErrMCPChanged):
			c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
		default:
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		}
		return
	}
	h.MCPClient.ForgetPersonal(server.Key)
	if h.Audit != nil {
		_ = h.Audit.Record(ctx, audit.Event{UserID: userID, Role: role, Action: "ai.mcp.approve", Target: server.Key, Outcome: "success", Message: server.Transport + " " + server.RunsOn + " " + server.Fingerprint})
	}
	for _, status := range h.MCPClient.PersonalServers(ctx, userID, role, workspaces) {
		if status.Key == server.Key {
			c.JSON(http.StatusOK, gin.H{"success": true, "server": status})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "server": server})
}

func (h *AIExtraHandler) RevokeExtensionMCP(c *gin.Context) {
	request, ok := h.extensionMCPRequest(c)
	if !ok {
		return
	}
	ctx, userID, role, workspaces, ok := h.extensionScope(c, request.ConversationID, request.WorkspaceId, request.Device)
	if !ok {
		return
	}
	if err := h.Core.RevokeMCP(ctx, userID, request.Key); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "MCP server could not be turned off"})
		return
	}
	for _, server := range h.Core.PersonalMCPServers(ctx, userID, role, workspaces) {
		if server.Key == request.Key {
			h.MCPClient.StopPersonal(ctx, userID, server)
		}
	}
	h.MCPClient.ForgetPersonal(request.Key)
	if h.Audit != nil {
		_ = h.Audit.Record(ctx, audit.Event{UserID: userID, Role: role, Action: "ai.mcp.revoke", Target: request.Key, Outcome: "success"})
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
