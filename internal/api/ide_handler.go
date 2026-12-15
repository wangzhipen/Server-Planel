package api

import (
	"context"
	"net/http"
	"strings"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aitools"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/gin-gonic/gin"
)

// IDEFiles is what the code editor (IDE) adds to the workspace files: opening
// a host folder, file operations, search, run configurations and terminals.
type IDEFiles interface {
	IDEOpen(ctx context.Context, userID, role, hostID, root string) (any, error)
	IDEBrowse(ctx context.Context, userID, role, hostID, dir string) (any, error)
	IDESearch(ctx context.Context, userID, role, workspaceID, pattern, glob, dir string, regex, ignoreCase bool) (any, error)
	IDEFileOp(ctx context.Context, userID, role, workspaceID, op, file, to string) (any, error)
	IDEFileTransfer(ctx context.Context, userID, role, workspaceID, op, file, content string, overwrite bool) (any, error)
	IDESettings(ctx context.Context, userID, role, workspaceID string) (any, error)
	IDESaveSettings(ctx context.Context, userID, role, workspaceID string, input core.IDESettings) (any, error)
	IDETerminalOpen(ctx context.Context, userID, role, workspaceID, cwd, name, command string) (any, error)
	IDEGit(ctx context.Context, userID, role, workspaceID string, input aitools.EditorGitInput) (any, error)
	IDEDebug(ctx context.Context, userID, role, workspaceID string, input aitools.EditorDebugInput) (any, error)
}

// IDEHandler serves the code editor. Reads, saves, language servers and
// terminals are the workspace window's own handlers, run as the person's
// editor work (the per-host AI access setting does not apply to it).
type IDEHandler struct {
	Workspace *AIWorkspaceHandler
	IDE       IDEFiles
	Audit     *audit.Service
}

func RegisterIDERoutes(group *gin.RouterGroup, h *IDEHandler) {
	ws := func(handle func(*gin.Context)) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Request = c.Request.WithContext(aitools.WithIDE(c.Request.Context()))
			handle(c)
		}
	}
	group.POST(generated.GinPath("ide.workspace.open"), h.Open)
	group.GET(generated.GinPath("ide.host.dirs"), h.Browse)
	group.GET(generated.GinPath("ide.workspace.tree"), ws(h.Workspace.Tree))
	group.GET(generated.GinPath("ide.workspace.file"), ws(h.Workspace.Raw))
	group.PUT(generated.GinPath("ide.workspace.save"), ws(h.Workspace.Save))
	group.POST(generated.GinPath("ide.workspace.fs"), h.FileOp)
	group.GET(generated.GinPath("ide.workspace.search"), h.Search)
	group.GET(generated.GinPath("ide.workspace.settings"), h.Settings)
	group.PUT(generated.GinPath("ide.workspace.settings.save"), h.SaveSettings)
	group.POST(generated.GinPath("ide.workspace.lsp"), ws(h.Workspace.LSP))
	group.POST(generated.GinPath("ide.workspace.git"), h.Git)
	group.POST(generated.GinPath("ide.workspace.debug"), h.Debug)
	group.GET(generated.GinPath("ide.workspace.terminals"), ws(h.Workspace.Terminals))
	group.POST(generated.GinPath("ide.workspace.terminal.open"), h.OpenTerminal)
	group.GET(generated.GinPath("ide.workspace.terminal.read"), ws(h.Workspace.TerminalRead))
	group.POST(generated.GinPath("ide.workspace.terminal.input"), ws(h.Workspace.TerminalInput))
	group.DELETE(generated.GinPath("ide.workspace.terminal.close"), ws(h.Workspace.TerminalClose))
}

func (h *IDEHandler) ready(c *gin.Context) bool {
	if h.IDE == nil || h.Workspace == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "the code editor is unavailable"})
		return false
	}
	return true
}

func (h *IDEHandler) record(c *gin.Context, userID, role, action, target, message string) {
	if h.Audit == nil {
		return
	}
	_ = h.Audit.Record(c.Request.Context(), audit.Event{UserID: userID, Role: role, Action: action, Target: target, Outcome: "success", Message: message})
}

// Browse lists a folder on a Linux host to pick a project from; with no
// path it suggests where projects and websites are.
func (h *IDEHandler) Browse(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	result, err := h.IDE.IDEBrowse(c.Request.Context(), actor.ID, actor.Role, c.Param("hostId"), c.Query("path"))
	if err != nil {
		h.Workspace.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

// Open opens a folder on a Linux host as a workspace.
func (h *IDEHandler) Open(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	var request generated.V8IDEOpenRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	result, err := h.IDE.IDEOpen(c.Request.Context(), actor.ID, actor.Role, request.HostID, request.Root)
	if err != nil {
		h.Workspace.fail(c, err)
		return
	}
	out, _ := result.(map[string]any)
	c.JSON(http.StatusOK, gin.H{"success": true, "workspace": out["workspace"]})
}

// FileOp creates, moves or deletes a file or folder.
func (h *IDEHandler) FileOp(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	var request generated.V8IDEFileOpRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	var result any
	var err error
	if request.Op == "upload" || request.Op == "download" {
		result, err = h.IDE.IDEFileTransfer(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), request.Op, request.Path, request.Content, request.Overwrite)
	} else {
		result, err = h.IDE.IDEFileOp(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), request.Op, request.Path, request.To)
	}
	if err != nil {
		h.Workspace.fail(c, err)
		return
	}
	if request.Op == "delete" || request.Op == "move" || request.Op == "upload" || request.Op == "download" {
		target := request.Path
		if request.Op == "move" {
			target += " -> " + request.To
		}
		h.record(c, actor.ID, actor.Role, "ide.file."+request.Op, target, "workspace "+c.Param("workspaceId"))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

// Search finds text in the workspace's files.
func (h *IDEHandler) Search(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	result, err := h.IDE.IDESearch(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), c.Query("q"), c.Query("glob"), c.Query("path"), c.Query("regex") == "1", c.Query("case") != "1")
	if err != nil {
		h.Workspace.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

// Settings are the workspace's run configurations and environment.
func (h *IDEHandler) Settings(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	result, err := h.IDE.IDESettings(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"))
	if err != nil {
		h.Workspace.fail(c, err)
		return
	}
	out, _ := result.(map[string]any)
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": out["settings"], "suggested": out["suggested"], "workspace": out["workspace"]})
}

// SaveSettings stores them.
func (h *IDEHandler) SaveSettings(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	var request core.IDESettings
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	result, err := h.IDE.IDESaveSettings(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), request)
	if err != nil {
		h.Workspace.fail(c, err)
		return
	}
	h.record(c, actor.ID, actor.Role, "ide.settings.save", c.Param("workspaceId"), "")
	out, _ := result.(map[string]any)
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": out["settings"]})
}

// OpenTerminal opens a terminal in the workspace; with a command it is a run.
func (h *IDEHandler) OpenTerminal(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	var request generated.V8IDETerminalOpenRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	result, err := h.IDE.IDETerminalOpen(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), request.Cwd, request.Name, request.Command)
	if err != nil {
		h.Workspace.fail(c, err)
		return
	}
	action, target := "ide.terminal.open", "/"+request.Cwd
	if request.Command != "" {
		action, target = "ide.run", request.Command
	}
	if len(target) > 500 {
		target = target[:500]
	}
	h.record(c, actor.ID, actor.Role, action, target, "workspace "+c.Param("workspaceId"))
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

// Git is source control for the person: status, a file in HEAD, branches,
// and commit, pull, push, switching branches and discarding changes.
func (h *IDEHandler) Git(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	var request generated.V8IDEGitRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	result, err := h.IDE.IDEGit(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), aitools.EditorGitInput{Op: request.Op, Path: request.Path, Paths: request.Paths, Message: request.Message, Branch: request.Branch, Ref: request.Ref})
	if err != nil {
		h.Workspace.fail(c, err)
		return
	}
	switch request.Op {
	case "commit", "pull", "push", "checkout", "create", "discard", "init", "abort", "continue", "resolve", "take", "stash-save", "stash-apply", "stash-pop", "stash-drop":
		target := request.Branch
		switch request.Op {
		case "discard", "resolve", "take":
			target = strings.Join(request.Paths, ", ")
		case "pull", "stash-apply", "stash-pop", "stash-drop":
			target = request.Ref
		}
		h.record(c, actor.ID, actor.Role, "ide.git."+request.Op, target, "workspace "+c.Param("workspaceId"))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

// Debug drives the person's debugging session: start the program under the
// debugger, wait for it, step, read the stack and variables, evaluate, set
// breakpoints and stop.
func (h *IDEHandler) Debug(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	var request generated.V8IDEDebugRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	input := aitools.EditorDebugInput{Op: request.Op, Language: request.Language, Program: request.Program, Args: request.Args, Cwd: request.Cwd, Path: request.Path, Lines: request.Lines, ThreadID: request.ThreadId, FrameID: request.FrameId, Ref: request.Ref, Expression: request.Expression, Wait: request.Wait}
	if len(request.Breakpoints) > 0 {
		input.Breakpoints = map[string][]int{}
		for file, raw := range request.Breakpoints {
			list, _ := raw.([]any)
			lines := []int{}
			for _, value := range list {
				if number, ok := value.(float64); ok && number > 0 && number < 1e7 {
					lines = append(lines, int(number))
				}
			}
			input.Breakpoints[file] = lines
		}
	}
	result, err := h.IDE.IDEDebug(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), input)
	if err != nil {
		h.Workspace.fail(c, err)
		return
	}
	if request.Op == "start" {
		h.record(c, actor.ID, actor.Role, "ide.debug.start", request.Program, "workspace "+c.Param("workspaceId"))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}
