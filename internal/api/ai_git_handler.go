package api

import (
	"context"
	"errors"
	"net/http"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/gin-gonic/gin"
)

// Git collaboration for the person (DA10): their GitHub and Gitee tokens,
// and merging or throwing away a worktree from the work panel. Each person
// sees and uses only their own tokens and worktrees.

// AIGitCollab is what the workspace tools do for these routes.
type AIGitCollab interface {
	WorktreeMerge(ctx context.Context, userID, role, workspaceID, message string, keep bool) (any, error)
	WorktreeDiscard(ctx context.Context, userID, role, workspaceID string) (any, error)
	SaveGitToken(ctx context.Context, userID, platform, token string) (core.GitTokenView, error)
}

func registerAIGitRoutes(group *gin.RouterGroup, h *AIWorkspaceHandler) {
	group.GET(generated.GinPath("ai.git.tokens"), h.GitTokens)
	group.POST(generated.GinPath("ai.git.token.save"), h.SaveGitToken)
	group.DELETE(generated.GinPath("ai.git.token.delete"), h.DeleteGitToken)
	group.POST(generated.GinPath("ai.workspace.worktree.merge"), h.MergeWorktree)
	group.POST(generated.GinPath("ai.workspace.worktree.discard"), h.DiscardWorktree)
}

func (h *AIWorkspaceHandler) gitCollab(c *gin.Context) (AIGitCollab, bool) {
	collab, ok := h.Files.(AIGitCollab)
	if h.Files == nil || !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "workspaces are unavailable"})
		return nil, false
	}
	return collab, true
}

func (h *AIWorkspaceHandler) GitTokens(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	tokens, err := h.Core.GitTokens(c.Request.Context(), actor.ID)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tokens": tokens, "platforms": core.GitPlatforms})
}

func (h *AIWorkspaceHandler) SaveGitToken(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	collab, ok := h.gitCollab(c)
	if !ok {
		return
	}
	var request generated.V8AIGitTokenRequest
	if err := c.ShouldBindJSON(&request); err != nil || request.Token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	view, err := collab.SaveGitToken(c.Request.Context(), actor.ID, request.Platform, request.Token)
	if err != nil {
		if errors.Is(err, core.ErrGitPlatform) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
		h.fail(c, err)
		return
	}
	h.audit(c, actor.ID, actor.Role, "ai.git_token.save", view.Platform, view.Login)
	c.JSON(http.StatusOK, gin.H{"success": true, "token": view})
}

func (h *AIWorkspaceHandler) DeleteGitToken(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	platform := c.Param("platform")
	if err := h.Core.DeleteGitToken(c.Request.Context(), actor.ID, platform); err != nil {
		if errors.Is(err, core.ErrGitTokenMissing) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
			return
		}
		writeAIServiceError(c, err)
		return
	}
	h.audit(c, actor.ID, actor.Role, "ai.git_token.delete", platform, "")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIWorkspaceHandler) MergeWorktree(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	collab, ok := h.gitCollab(c)
	if !ok {
		return
	}
	var request generated.V8AIWorktreeMergeRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
			return
		}
	}
	result, err := collab.WorktreeMerge(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), request.Message, request.Keep)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, actor.ID, actor.Role, "ai.worktree.merge", c.Param("workspaceId"), "")
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *AIWorkspaceHandler) DiscardWorktree(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	collab, ok := h.gitCollab(c)
	if !ok {
		return
	}
	result, err := collab.WorktreeDiscard(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, actor.ID, actor.Role, "ai.worktree.discard", c.Param("workspaceId"), "")
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *AIWorkspaceHandler) audit(c *gin.Context, userID, role, action, target, message string) {
	if h.Audit == nil {
		return
	}
	_ = h.Audit.Record(c.Request.Context(), audit.Event{UserID: userID, Role: role, Action: action, Target: target, Outcome: "success", Message: message})
}
