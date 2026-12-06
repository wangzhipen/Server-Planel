package api

import (
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/aitools"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/gin-gonic/gin"
)

// The editor's language features (DA8): problems, hover and go to
// definition from the workspace's running language server, and starting
// one when the person asks; in the code editor also completion, formatting,
// references, the outline, the project's problems and rename.

func registerAIWorkspaceLSPRoutes(group *gin.RouterGroup, h *AIWorkspaceHandler) {
	group.POST(generated.GinPath("ai.workspace.lsp"), h.LSP)
}

func (h *AIWorkspaceHandler) LSP(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.Files == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "workspaces are unavailable"})
		return
	}
	var request generated.V8AIWorkspaceLSPRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	// The editor's unsaved document, for completion and formatting.
	var text *string
	if request.Text != "" {
		text = &request.Text
	}
	result, err := h.Files.WorkspaceLSP(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), aitools.EditorLSPInput{Op: request.Op, Path: request.Path, Line: request.Line, Column: request.Column, Text: text, NewName: request.NewName, TabSize: request.TabSize, InsertSpaces: request.InsertSpaces})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}
