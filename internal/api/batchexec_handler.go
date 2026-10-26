package api

import (
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/batchexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// BatchExecHandler runs one command on several hosts (administrators).
type BatchExecHandler struct {
	Batches *batchexec.Service
}

func RegisterBatchExecRoutes(group *gin.RouterGroup, handler *BatchExecHandler) {
	group.POST(generated.GinPath("terminal.batch.start"), handler.Start)
	group.GET(generated.GinPath("terminal.batch.detail"), handler.Get)
}

func (h *BatchExecHandler) admin(c *gin.Context) (hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return hosts.User{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return hosts.User{}, false
	}
	if h == nil || h.Batches == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "batch commands are unavailable"})
		return hosts.User{}, false
	}
	return hosts.User{ID: principal.ID, Role: principal.Role}, true
}

func (h *BatchExecHandler) Start(c *gin.Context) {
	user, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		HostIDs        []string `json:"hostIds"`
		Command        string   `json:"command"`
		TimeoutSeconds int      `json:"timeoutSeconds"`
		AsRoot         bool     `json:"asRoot"`
		Confirm        bool     `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "pick hosts, a command and confirm"})
		return
	}
	batch, err := h.Batches.Start(user, input.HostIDs, input.Command, input.TimeoutSeconds, input.AsRoot)
	if errors.Is(err, batchexec.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "batch": batch})
}

func (h *BatchExecHandler) Get(c *gin.Context) {
	user, ok := h.admin(c)
	if !ok {
		return
	}
	batch, err := h.Batches.Get(user, c.Param("batchId"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "batch not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "batch": batch})
}
