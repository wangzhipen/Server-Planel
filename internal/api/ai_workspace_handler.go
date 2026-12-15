package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aitools"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gin-gonic/gin"
)

// AIWorkspaceFiles reads a workspace on its host for the person (the AI's
// code_tree and code_read, with the same checks).
type AIWorkspaceFiles interface {
	WorkspaceTree(ctx context.Context, userID, role, workspaceID, dir string, depth int) (any, error)
	WorkspaceFiles(ctx context.Context, userID, role, workspaceID string) (any, error)
	WorkspaceRead(ctx context.Context, userID, role, workspaceID, file string, start, lines int) (any, error)
	WorkspaceRevert(ctx context.Context, userID, role, workspaceID string, changeIDs, paths []string, runID string, force bool) (any, error)
	WorkspaceFile(ctx context.Context, userID, role, workspaceID, file, changeID string) (any, error)
	WorkspaceSave(ctx context.Context, userID, role, workspaceID, file, content, expectedHash string) (any, error)
	WorkspaceBuild(ctx context.Context, userID, role, workspaceID string) (any, error)
	StopPreview(ctx context.Context, userID, role, workspaceID, token string) error
	WorkspaceOpenLocal(ctx context.Context, userID, role, deviceID, path string) (any, error)
	WorkspaceTerminals(ctx context.Context, userID, role, workspaceID string) (any, error)
	WorkspaceTerminalRead(ctx context.Context, userID, role, workspaceID, termID string, offset int64) (any, error)
	WorkspaceTerminalInput(ctx context.Context, userID, role, workspaceID, termID, text, key string, enter, secret bool) error
	WorkspaceTerminalClose(ctx context.Context, userID, role, workspaceID, termID string) error
	WorkspaceStaged(ctx context.Context, userID, role, workspaceID string) (any, error)
	WorkspaceStagedDecide(ctx context.Context, userID, role, workspaceID, id string, accept bool, blocks []int, reason string) (any, error)
	WorkspaceLSP(ctx context.Context, userID, role, workspaceID string, input aitools.EditorLSPInput) (any, error)
}

// AIWorkspaceHandler serves the AI workspaces (AG3): the list, forgetting
// one, and reading its tree and files.
type AIWorkspaceHandler struct {
	Core  *core.Service
	Files AIWorkspaceFiles
	// Audit records token and worktree changes (DA10); nil skips it.
	Audit *audit.Service
}

func RegisterAIWorkspaceRoutes(group *gin.RouterGroup, h *AIWorkspaceHandler) {
	group.GET(generated.GinPath("ai.workspaces"), h.List)
	group.DELETE(generated.GinPath("ai.workspace.delete"), h.Forget)
	group.POST(generated.GinPath("ai.workspace.local"), h.OpenLocal)
	group.GET(generated.GinPath("ai.workspace.tree"), h.Tree)
	group.GET(generated.GinPath("ai.workspace.file"), h.Read)
	group.GET(generated.GinPath("ai.workspace.changes"), h.Changes)
	group.GET(generated.GinPath("ai.conversation.panel"), h.Panel)
	group.GET(generated.GinPath("ai.workspace.raw"), h.Raw)
	group.PUT(generated.GinPath("ai.workspace.save"), h.Save)
	group.POST(generated.GinPath("ai.workspace.build"), h.Build)
	group.GET(generated.GinPath("ai.workspace.previews"), h.Previews)
	group.DELETE(generated.GinPath("ai.workspace.preview.stop"), h.StopPreview)
	group.POST(generated.GinPath("ai.workspace.revert"), h.Revert)
	group.GET(generated.GinPath("ai.workspace.terminals"), h.Terminals)
	group.GET(generated.GinPath("ai.workspace.terminal.read"), h.TerminalRead)
	group.POST(generated.GinPath("ai.workspace.terminal.input"), h.TerminalInput)
	group.DELETE(generated.GinPath("ai.workspace.terminal.close"), h.TerminalClose)
	group.GET(generated.GinPath("ai.workspace.memories"), h.Memories)
	group.POST(generated.GinPath("ai.workspace.memory.save"), h.SaveMemory)
	group.DELETE(generated.GinPath("ai.workspace.memory.delete"), h.DeleteMemory)
	group.POST(generated.GinPath("ai.conversation.agent.stop"), h.StopAgent)
	registerAIPermissionRoutes(group, h)
	registerAIReviewRoutes(group, h)
	registerAIWorkspaceLSPRoutes(group, h)
	registerAIGitRoutes(group, h)
	registerAIDA11Routes(group, h)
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
	if c.Query("files") == "1" {
		// Every file path, for quick open (batch 3).
		result, err := h.Files.WorkspaceFiles(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"))
		if err != nil {
			h.fail(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "tree": result})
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

// Changes are the files the assistant changed in the workspace (AG4),
// newest first; runId narrows them to one run.
func (h *AIWorkspaceHandler) Changes(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	ctx := c.Request.Context()
	if _, err := h.Core.Workspace(ctx, actor.ID, c.Param("workspaceId")); err != nil {
		h.fail(c, err)
		return
	}
	items, err := h.Core.WorkspaceChanges(ctx, actor.ID, c.Param("workspaceId"), c.Query("runId"), limit)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "changes": items})
}

// Revert puts changed files back from their snapshots.
func (h *AIWorkspaceHandler) Revert(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.Files == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "workspaces are unavailable"})
		return
	}
	var request generated.V8AIWorkspaceRevertRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	result, err := h.Files.WorkspaceRevert(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), request.ChangeIds, request.Paths, request.RunId, request.Force)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

// Panel is the chat's side panel (AG5): the conversation's latest run and
// the files its runs changed.
func (h *AIWorkspaceHandler) Panel(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	panel, err := h.Core.ConversationPanel(c.Request.Context(), actor.ID, c.Param("conversationId"))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "panel": panel})
}

// StopAgent stops one of the conversation's sub-agents (DA5); the run that
// started it carries on with what the others found.
func (h *AIWorkspaceHandler) StopAgent(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if err := h.Core.StopSubAgent(actor.ID, c.Param("conversationId"), c.Param("agentId")); err != nil {
		if errors.Is(err, core.ErrSubAgentMissing) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "这个子 Agent 不存在或已经结束"})
			return
		}
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIWorkspaceHandler) files(c *gin.Context) bool {
	if h.Files == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "workspaces are unavailable"})
		return false
	}
	return true
}

// Raw is a whole file for the editor, with its hash; with changeId, the
// file as it was before that change's run.
func (h *AIWorkspaceHandler) Raw(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.files(c) {
		return
	}
	result, err := h.Files.WorkspaceFile(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), c.Query("path"), c.Query("changeId"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "file": result})
}

// Save writes a file from the editor; 409 when it changed since it was
// loaded, with the current hash so the editor can offer reload or overwrite.
func (h *AIWorkspaceHandler) Save(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.files(c) {
		return
	}
	var request generated.V8AIWorkspaceSaveRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	result, err := h.Files.WorkspaceSave(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), request.Path, request.Content, request.ExpectedHash)
	var conflict aitools.SaveConflict
	if errors.As(err, &conflict) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "conflict": true, "currentHash": conflict.Current, "message": "the file changed since it was opened"})
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "file": result})
}

// Build runs the project's build command.
func (h *AIWorkspaceHandler) Build(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.files(c) {
		return
	}
	result, err := h.Files.WorkspaceBuild(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

// Previews are the user's live previews of the workspace.
func (h *AIWorkspaceHandler) Previews(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.Core.WorkspacePreviews(c.Request.Context(), actor.ID, c.Param("workspaceId"))
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, item := range items {
		out = append(out, gin.H{"token": item.Token, "url": core.PreviewPrefix(item.Token), "kind": item.Kind, "port": item.Port, "command": item.Command, "expiresAt": item.ExpiresAt, "createdAt": item.CreatedAt})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "previews": out})
}

// StopPreview ends a preview and its dev server.
func (h *AIWorkspaceHandler) StopPreview(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.files(c) {
		return
	}
	err := h.Files.StopPreview(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), c.Param("token"))
	if errors.Is(err, core.ErrPreviewNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "preview not found"})
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// OpenLocal opens a folder the person picked in the Windows client as a
// workspace on that computer (DA1).
func (h *AIWorkspaceHandler) OpenLocal(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.files(c) {
		return
	}
	var request generated.V8AIWorkspaceLocalRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	result, err := h.Files.WorkspaceOpenLocal(c.Request.Context(), actor.ID, actor.Role, request.DeviceId, request.Path)
	if err != nil {
		h.fail(c, err)
		return
	}
	workspace := result
	if value, ok := result.(map[string]any); ok {
		workspace = value["workspace"]
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "workspace": workspace})
}

// Terminals are the workspace's terminals (DA3), the assistant's and the person's.
func (h *AIWorkspaceHandler) Terminals(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.files(c) {
		return
	}
	result, err := h.Files.WorkspaceTerminals(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "terminals": result})
}

// TerminalRead is a terminal's output as text from offset (none: the last
// part), with the offset to ask for next.
func (h *AIWorkspaceHandler) TerminalRead(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.files(c) {
		return
	}
	offset := int64(-1)
	if value := c.Query("offset"); value != "" {
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid offset"})
			return
		}
		offset = parsed
	}
	result, err := h.Files.WorkspaceTerminalRead(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), c.Param("termId"), offset)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "terminal": result})
}

// TerminalInput types into a terminal for the person.
func (h *AIWorkspaceHandler) TerminalInput(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.files(c) {
		return
	}
	var request generated.V8AIWorkspaceTerminalInputRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	if err := h.Files.WorkspaceTerminalInput(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), c.Param("termId"), request.Text, request.Key, request.Enter, request.Secret); err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// TerminalClose ends a terminal.
func (h *AIWorkspaceHandler) TerminalClose(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.files(c) {
		return
	}
	if err := h.Files.WorkspaceTerminalClose(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), c.Param("termId")); err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// Memories are the workspace's remembered facts and the instruction files
// the prompt carries (DA4).
func (h *AIWorkspaceHandler) Memories(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	ws, err := h.Core.Workspace(ctx, actor.ID, c.Param("workspaceId"))
	if err != nil {
		h.fail(c, err)
		return
	}
	items, err := h.Core.WorkspaceMemories(ctx, actor.ID, ws.ID)
	if err != nil {
		h.memoryFail(c, err)
		return
	}
	files := []gin.H{}
	for _, file := range h.Core.WorkspaceProjectFiles(ctx, actor.Role, ws) {
		files = append(files, gin.H{"path": file.Path, "size": len(file.Text), "truncated": file.Truncated})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "memories": items, "files": files, "limit": core.WorkspaceMemoryLimit})
}

// SaveMemory adds a fact the person wrote, or changes one (id).
func (h *AIWorkspaceHandler) SaveMemory(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var request generated.V8AIWorkspaceMemoryRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	saved, duplicate, err := h.Core.SaveWorkspaceMemory(c.Request.Context(), actor.ID, c.Param("workspaceId"), request.ID, request.Content, true)
	if err != nil {
		h.memoryFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "memory": saved, "duplicate": duplicate})
}

// DeleteMemory forgets one of the workspace's facts.
func (h *AIWorkspaceHandler) DeleteMemory(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if err := h.Core.DeleteWorkspaceMemory(c.Request.Context(), actor.ID, c.Param("workspaceId"), c.Param("memoryId")); err != nil {
		h.memoryFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIWorkspaceHandler) memoryFail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, core.ErrWorkspaceMemoryMissing):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, core.ErrWorkspaceMemoryFull):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, core.ErrMemorySensitive):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "不能记住密码、密钥或令牌"})
	case errors.Is(err, core.ErrMemoryInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "记忆内容不能为空，最多 2000 个字符"})
	default:
		h.fail(c, err)
	}
}
