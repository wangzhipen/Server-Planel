package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
)

// The assistant's permission rules and hooks (DA6): the user's own, a
// workspace's, and the workspace settings files' with their approval.

func registerAIPermissionRoutes(group *gin.RouterGroup, h *AIWorkspaceHandler) {
	group.GET(generated.GinPath("ai.permissions"), h.Permissions)
	group.POST(generated.GinPath("ai.permission.rule.add"), h.AddPermissionRule)
	group.DELETE(generated.GinPath("ai.permission.rule.delete"), h.DeletePermissionRule)
	group.POST(generated.GinPath("ai.permission.hook.add"), h.AddHook)
	group.DELETE(generated.GinPath("ai.permission.hook.delete"), h.DeleteHook)
	group.POST(generated.GinPath("ai.workspace.settings.approve"), h.ApproveSettings)
}

// Permissions lists the rules and hooks that apply to the caller; with
// ?workspaceId= also that workspace's and its settings files'.
func (h *AIWorkspaceHandler) Permissions(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	workspaceID := strings.TrimSpace(c.Query("workspaceId"))
	rules, err := h.Core.PermissionRules(ctx, actor.ID, actor.Role, workspaceID)
	if err != nil {
		h.permissionFail(c, err)
		return
	}
	hooks, err := h.Core.UserHooks(ctx, actor.ID)
	if err != nil {
		h.permissionFail(c, err)
		return
	}
	response := gin.H{"success": true, "rules": rules, "hooks": hooks, "autoModeDisabled": core.AutoModeDisabled(), "hooksAllowed": hooksAllowed(actor.Role)}
	if workspaceID != "" {
		settings, err := h.Core.WorkspaceSettings(ctx, actor.ID, actor.Role, workspaceID)
		if err != nil {
			h.permissionFail(c, err)
			return
		}
		response["workspace"] = settings
	}
	c.JSON(http.StatusOK, response)
}

// hooksAllowed: a read-only account never runs commands, hooks included;
// on a host a hook also needs the manage level there (checked when it runs).
func hooksAllowed(role string) bool { return !strings.EqualFold(role, "readonly") }

func (h *AIWorkspaceHandler) AddPermissionRule(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var request generated.V8AIPermissionRuleRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	rule, err := h.Core.AddPermissionRule(c.Request.Context(), actor.ID, request.WorkspaceId, request.Rule, request.Action)
	if err != nil {
		h.permissionFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "rule": rule})
}

func (h *AIWorkspaceHandler) DeletePermissionRule(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if err := h.Core.DeletePermissionRule(c.Request.Context(), actor.ID, c.Param("ruleId")); err != nil {
		h.permissionFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIWorkspaceHandler) AddHook(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if !hooksAllowed(actor.Role) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "read-only accounts cannot add hooks"})
		return
	}
	var request generated.V8AIPermissionHookRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	hook := core.Hook{Event: request.Event, Tools: request.Tools, Command: request.Command}
	saved, err := h.Core.AddUserHook(c.Request.Context(), actor.ID, hook)
	if err != nil {
		h.permissionFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hook": saved})
}

func (h *AIWorkspaceHandler) DeleteHook(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if err := h.Core.DeleteUserHook(c.Request.Context(), actor.ID, c.Param("hookId")); err != nil {
		h.permissionFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// ApproveSettings lets the workspace settings files' hooks run and their
// allow rules count, for the content the caller saw (hash); "" revokes.
func (h *AIWorkspaceHandler) ApproveSettings(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var request generated.V8AIWorkspaceApproveRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	if request.Hash != "" && !hooksAllowed(actor.Role) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "read-only accounts cannot approve workspace hooks"})
		return
	}
	if err := h.Core.ApproveWorkspaceConfig(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), request.Hash); err != nil {
		h.permissionFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIWorkspaceHandler) permissionFail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, core.ErrRuleInvalid), errors.Is(err, core.ErrHookInvalid), errors.Is(err, core.ErrRuleLimit), errors.Is(err, core.ErrHookLimit):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, core.ErrRuleNotFound), errors.Is(err, core.ErrHookNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, core.ErrWorkspaceConfigChanged):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, core.ErrUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
	default:
		h.fail(c, err)
	}
}
