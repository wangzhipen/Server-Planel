package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

// DA11: a workspace's command sandbox, a conversation's own budget and
// headless runs started from the browser's session (scripts and CI use an
// access token on the same path, answered by the MCP server).

func registerAIDA11Routes(group *gin.RouterGroup, h *AIWorkspaceHandler) {
	group.PUT(generated.GinPath("ai.workspace.sandbox"), h.SetSandbox)
	group.GET(generated.GinPath("ai.conversation.budget"), h.ConversationBudget)
	group.PUT(generated.GinPath("ai.conversation.budget.save"), h.SaveConversationBudget)
	group.POST(generated.GinPath("ai.runs.create"), h.CreateRun)
}

func (h *AIWorkspaceHandler) core(c *gin.Context) bool {
	if h == nil || h.Core == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
		return false
	}
	return true
}

func (h *AIWorkspaceHandler) da11Fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, core.ErrNotFound), errors.Is(err, core.ErrWorkspaceNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "not found"})
	case errors.Is(err, core.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
	case errors.Is(err, core.ErrSandboxClient), errors.Is(err, core.ErrTaskBudgetInvalid), errors.Is(err, core.ErrHeadlessPrompt), errors.Is(err, core.ErrHeadlessMode):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	default:
		writeAIServiceError(c, err)
	}
}

func (h *AIWorkspaceHandler) SetSandbox(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.core(c) {
		return
	}
	var request generated.V8AIWorkspaceSandboxRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	ws, err := h.Core.SetWorkspaceSandbox(c.Request.Context(), actor.ID, c.Param("workspaceId"), request.Mode)
	if err != nil {
		h.da11Fail(c, err)
		return
	}
	h.audit(c, actor.ID, actor.Role, "ai.workspace.sandbox", ws.ID, ws.Root+" → "+map[string]string{core.SandboxOff: "off", core.SandboxOn: "on", core.SandboxNoNet: "on, no network"}[ws.Sandbox])
	c.JSON(http.StatusOK, gin.H{"success": true, "result": ws})
}

func (h *AIWorkspaceHandler) ConversationBudget(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.core(c) {
		return
	}
	spend, err := h.Core.ConversationSpend(c.Request.Context(), actor.ID, c.Param("conversationId"))
	if err != nil {
		h.da11Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "budget": spend})
}

func (h *AIWorkspaceHandler) SaveConversationBudget(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.core(c) {
		return
	}
	var request generated.V8AIConversationBudgetRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	if _, err := h.Core.SetConversationBudget(c.Request.Context(), actor.ID, c.Param("conversationId"), core.TaskBudget{MaxTokens: int64(request.MaxTokens), MaxCost: request.MaxCost}); err != nil {
		h.da11Fail(c, err)
		return
	}
	spend, err := h.Core.ConversationSpend(c.Request.Context(), actor.ID, c.Param("conversationId"))
	if err != nil {
		h.da11Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "budget": spend})
}

// CreateRun runs one task without a conversation and streams it (DA11).
func (h *AIWorkspaceHandler) CreateRun(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.core(c) {
		return
	}
	var request generated.V8AIRunCreateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	run := core.HeadlessRun{UserID: actor.ID, Role: actor.Role, Prompt: request.Prompt, Workspace: request.Workspace, PermissionMode: request.PermissionMode, MaxTokens: int64(request.MaxTokens), ProviderID: request.ProviderID, Model: request.Model, ReadOnly: actor.Role == "readonly"}
	if strings.TrimSpace(run.Workspace) != "" {
		if _, err := h.Core.ResolveWorkspace(c.Request.Context(), actor.ID, run.Workspace); err != nil {
			h.da11Fail(c, err)
			return
		}
	}
	if strings.TrimSpace(run.Prompt) == "" {
		h.da11Fail(c, core.ErrHeadlessPrompt)
		return
	}
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	output := &sseFlusher{writer: c.Writer}
	output.Flush()
	result, err := h.Core.RunHeadless(c.Request.Context(), run, output)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	if h.Audit != nil {
		_ = h.Audit.Record(c.Request.Context(), audit.Event{UserID: actor.ID, Role: actor.Role, Action: "ai.run.headless", Target: result.WorkspaceID, Outcome: outcome, Message: "headless AI run from the panel, mode " + result.PermissionMode})
	}
}

type sseFlusher struct{ writer gin.ResponseWriter }

func (f *sseFlusher) Write(p []byte) (int, error) { return f.writer.Write(p) }
func (f *sseFlusher) Flush()                      { f.writer.Flush() }
