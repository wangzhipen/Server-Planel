package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
)

// Speaking up while the assistant works (DA7.5): messages sent into the
// person's own running turn, read at its next safe point.

func registerAIInterjectRoutes(group *gin.RouterGroup, handler *AIHandler) {
	group.GET(generated.GinPath("ai.run.interjections"), handler.Interjections)
	group.POST(generated.GinPath("ai.run.interject"), handler.Interject)
	group.DELETE(generated.GinPath("ai.run.interject.withdraw"), handler.WithdrawInterjection)
}

func (h *AIHandler) Interjections(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.Interjections(actor, c.Param("runId"))
	if err != nil {
		interjectFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "interjections": items})
}

func (h *AIHandler) Interject(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var request generated.V8AIInterjectRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	item, err := h.service.Interject(actor, c.Param("runId"), request.Content, request.Urgent, request.PermissionMode)
	if err != nil {
		interjectFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "interjection": item})
}

func (h *AIHandler) WithdrawInterjection(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if err := h.service.WithdrawInterjection(actor, c.Param("runId"), c.Param("interjectionId")); err != nil {
		interjectFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// interjectFail: a run that ended answers 410, so the page sends the text as
// a new turn instead; a message the run already read answers 409.
func interjectFail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, core.ErrRunEnded):
		c.JSON(http.StatusGone, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, core.ErrInterjectionRead):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, core.ErrRunNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "这次处理已结束"})
	case errors.Is(err, core.ErrInterjectionLimit), errors.Is(err, core.ErrInterjectionEmpty), errors.Is(err, core.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI is unavailable"})
	}
}
