package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/aiprompts"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// AIPromptsHandler serves the assistant's saved prompts: each user's own and
// the shared ones administrators keep.
type AIPromptsHandler struct {
	service *aiprompts.Service
	audit   *audit.Service
}

func NewAIPromptsHandler(service *aiprompts.Service, auditService *audit.Service) *AIPromptsHandler {
	return &AIPromptsHandler{service: service, audit: auditService}
}

func RegisterAIPromptRoutes(group *gin.RouterGroup, handler *AIPromptsHandler) {
	group.GET(generated.GinPath("ai.prompts"), handler.List)
	group.POST(generated.GinPath("ai.prompt.save"), handler.Save)
	group.DELETE(generated.GinPath("ai.prompt.delete"), handler.Delete)
	group.POST(generated.GinPath("ai.prompt.used"), handler.Used)
}

func (h *AIPromptsHandler) actor(c *gin.Context) (aiprompts.Actor, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return aiprompts.Actor{}, false
	}
	if h == nil || h.service == nil || h.service.Store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "saved prompts are unavailable"})
		return aiprompts.Actor{}, false
	}
	return aiprompts.Actor{ID: principal.ID, Name: principal.Username, Admin: principal.Role == "admin"}, true
}

func writePromptError(c *gin.Context, err error) {
	attachCause(c, err)
	switch {
	case errors.Is(err, aiprompts.ErrInvalid), errors.Is(err, aiprompts.ErrFull):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, aiprompts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, aiprompts.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	default:
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "提示词读写失败"})
	}
}

func (h *AIPromptsHandler) List(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	items, err := h.service.List(c.Request.Context(), actor)
	if err != nil {
		writePromptError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "prompts": items})
}

func (h *AIPromptsHandler) Save(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8AIPromptInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": aiprompts.ErrInvalid.Error()})
		return
	}
	prompt, err := h.service.Save(c.Request.Context(), actor, aiprompts.Prompt{ID: input.ID, Title: input.Title, Body: input.Body, Shared: input.Shared})
	if err != nil {
		writePromptError(c, err)
		return
	}
	if prompt.Shared {
		audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: actor.ID, Username: actor.Name, Role: "admin", Action: "ai.prompt.save", Target: prompt.Title, Outcome: "success"})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "prompt": prompt})
}

func (h *AIPromptsHandler) Delete(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if err := h.service.Delete(c.Request.Context(), actor, c.Param("promptId")); err != nil {
		writePromptError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AIPromptsHandler) Used(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if err := h.service.Used(c.Request.Context(), actor, c.Param("promptId")); err != nil {
		writePromptError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
