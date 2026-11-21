package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aitools"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gin-gonic/gin"
)

// AIWorkspaceFiles reads a workspace on its host for the person (the AI's
// code_tree and code_read, with the same checks).
type AIWorkspaceFiles interface {
	WorkspaceTree(ctx context.Context, userID, role, workspaceID, dir string, depth int) (any, error)
	WorkspaceRead(ctx context.Context, userID, role, workspaceID, file string, start, lines int) (any, error)
}

// AIWorkspaceHandler serves the AI workspaces (AG3): the list, forgetting
// one, and reading its tree and files.
type AIWorkspaceHandler struct {
	Core  *core.Service
	Files AIWorkspaceFiles
}

func RegisterAIWorkspaceRoutes(group *gin.RouterGroup, h *AIWorkspaceHandler) {
	group.GET(generated.GinPath("ai.workspaces"), h.List)
	group.DELETE(generated.GinPath("ai.workspace.delete"), h.Forget)
	group.GET(generated.GinPath("ai.workspace.tree"), h.Tree)
	group.GET(generated.GinPath("ai.workspace.file"), h.Read)
}

func (h *AIWorkspaceHandler) List(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.Core.Workspaces(c.Request.Context(), actor.ID)
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "workspaces": items})
}

func (h *AIWorkspaceHandler) Forget(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if err := h.Core.ForgetWorkspace(c.Request.Context(), actor.ID, c.Param("workspaceId")); err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIWorkspaceHandler) Tree(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.Files == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "workspaces are unavailable"})
		return
	}
	depth, _ := strconv.Atoi(c.Query("depth"))
	if depth <= 0 {
		depth = 2
	}
	result, err := h.Files.WorkspaceTree(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), c.Query("path"), depth)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tree": result})
}

func (h *AIWorkspaceHandler) Read(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.Files == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "workspaces are unavailable"})
		return
	}
	start, _ := strconv.Atoi(c.Query("start"))
	lines, _ := strconv.Atoi(c.Query("lines"))
	if lines <= 0 {
		lines = 2000
	}
	result, err := h.Files.WorkspaceRead(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), c.Query("path"), max(start, 1), lines)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "file": result})
}

func (h *AIWorkspaceHandler) fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, core.ErrWorkspaceNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "workspace not found"})
	case errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
	default:
		// Refusals are written for people (path outside the workspace,
		// binary file, not a git repository); host failures stay generic.
		var refusal aitools.UserFacingError
		if errors.As(err, &refusal) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": refusal.Error()})
			return
		}
		writeServiceError(c, err)
	}
}
