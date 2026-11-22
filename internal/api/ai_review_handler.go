package api

import (
	"errors"
	"net/http"
	"sort"

	"github.com/gin-gonic/gin"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
)

// Review mode and going back to a message (DA7): the staged edits of a
// workspace and the person's decisions on them, and rewinding a conversation
// to one of its user messages (files, the transcript, or both).

func registerAIReviewRoutes(group *gin.RouterGroup, h *AIWorkspaceHandler) {
	group.GET(generated.GinPath("ai.workspace.staged"), h.Staged)
	group.POST(generated.GinPath("ai.workspace.staged.decide"), h.DecideStaged)
	group.POST(generated.GinPath("ai.conversation.rewind"), h.Rewind)
}

func (h *AIWorkspaceHandler) Staged(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.Files == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "workspaces are unavailable"})
		return
	}
	result, err := h.Files.WorkspaceStaged(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"))
	if err != nil {
		h.reviewFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *AIWorkspaceHandler) DecideStaged(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.Files == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "workspaces are unavailable"})
		return
	}
	var request generated.V8AIStagedDecision
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	blocks := make([]int, 0, len(request.Hunks))
	for _, block := range request.Hunks {
		blocks = append(blocks, int(block))
	}
	result, err := h.Files.WorkspaceStagedDecide(c.Request.Context(), actor.ID, actor.Role, c.Param("workspaceId"), c.Param("stagedId"), request.Accept, blocks, request.Reason)
	if err != nil {
		h.reviewFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

// Rewind goes back to one of the conversation's user messages: files puts
// the workspaces back as they were before it (the conversation's changes
// since then are undone and its staged edits dropped), conversation cuts
// the transcript from that message on. The message's text comes back so the
// page can put it in the message box.
func (h *AIWorkspaceHandler) Rewind(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var request generated.V8AIRewindRequest
	if err := c.ShouldBindJSON(&request); err != nil || (!request.Files && !request.Conversation) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	ctx := c.Request.Context()
	conversationID := c.Param("conversationId")
	if h.Core.ConversationBusy(actor.ID, conversationID) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这个会话正在处理中，等它结束或先停止"})
		return
	}
	point, err := h.Core.ConversationCheckpoint(ctx, actor.ID, conversationID, request.MessageId, request.RequestId)
	if err != nil {
		h.reviewFail(c, err)
		return
	}
	response := gin.H{"success": true, "content": point.Message.Content, "images": point.Message.Images}
	if request.Files {
		if h.Files == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "workspaces are unavailable"})
			return
		}
		changes, err := h.Core.ChangesSince(ctx, actor.ID, conversationID, point)
		if err != nil {
			h.reviewFail(c, err)
			return
		}
		workspaces := make([]string, 0, len(changes))
		for id := range changes {
			workspaces = append(workspaces, id)
		}
		sort.Strings(workspaces)
		results := []gin.H{}
		for _, workspaceID := range workspaces {
			result, err := h.Files.WorkspaceRevert(ctx, actor.ID, actor.Role, workspaceID, changes[workspaceID], nil, "", request.Force)
			item := gin.H{"workspaceId": workspaceID, "result": result}
			if err != nil {
				item["error"] = err.Error()
			}
			results = append(results, item)
		}
		discarded, _ := h.Core.DiscardStagedSince(ctx, actor.ID, conversationID, point)
		response["files"], response["stagedDropped"] = results, discarded
	}
	if request.Conversation {
		removed, err := h.Core.CutConversation(ctx, actor.ID, conversationID, point)
		if err != nil {
			h.reviewFail(c, err)
			return
		}
		response["removedMessages"] = removed
	}
	c.JSON(http.StatusOK, response)
}

func (h *AIWorkspaceHandler) reviewFail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, core.ErrStagedNotFound), errors.Is(err, core.ErrCheckpointNotFound), errors.Is(err, core.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, core.ErrStagedResolved):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, core.ErrNotUserMessage), errors.Is(err, core.ErrInvalid), errors.Is(err, core.ErrStagedLimit):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	default:
		h.fail(c, err)
	}
}
