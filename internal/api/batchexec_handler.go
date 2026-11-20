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

// BatchExecHandler runs one command on several hosts (administrators), and
// keeps the script library those commands can come from.
type BatchExecHandler struct {
	Batches *batchexec.Service
	Scripts *batchexec.ScriptStore
}

func RegisterBatchExecRoutes(group *gin.RouterGroup, handler *BatchExecHandler) {
	group.POST(generated.GinPath("terminal.batch.start"), handler.Start)
	group.GET(generated.GinPath("terminal.batch.detail"), handler.Get)
	group.POST(generated.GinPath("terminal.batch.resume"), handler.Resume)
	group.GET(generated.GinPath("terminal.scripts"), handler.ListScripts)
	group.PUT(generated.GinPath("terminal.script.save"), handler.SaveScript)
	group.DELETE(generated.GinPath("terminal.script.delete"), handler.DeleteScript)
}

func (h *BatchExecHandler) principal(c *gin.Context) (hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return hosts.User{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return hosts.User{}, false
	}
	return hosts.User{ID: principal.ID, Role: principal.Role}, true
}

func (h *BatchExecHandler) admin(c *gin.Context) (hosts.User, bool) {
	user, ok := h.principal(c)
	if !ok {
		return user, false
	}
	if h == nil || h.Batches == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "batch commands are unavailable"})
		return hosts.User{}, false
	}
	return user, true
}

func (h *BatchExecHandler) library(c *gin.Context) bool {
	if _, ok := h.principal(c); !ok {
		return false
	}
	if h == nil || h.Scripts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "the script library is unavailable"})
		return false
	}
	return true
}

func (h *BatchExecHandler) Start(c *gin.Context) {
	user, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		HostIDs        []string          `json:"hostIds"`
		Command        string            `json:"command"`
		TimeoutSeconds int               `json:"timeoutSeconds"`
		AsRoot         bool              `json:"asRoot"`
		Confirm        bool              `json:"confirm"`
		Params         map[string]string `json:"params"`
		Script         string            `json:"script"`
		WaveSize       int               `json:"waveSize"`
		FailurePercent int               `json:"failurePercent"`
		Canary         bool              `json:"canary"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "pick hosts, a command and confirm"})
		return
	}
	batch, err := h.Batches.StartJob(user, batchexec.Job{HostIDs: input.HostIDs, Command: input.Command, TimeoutSeconds: input.TimeoutSeconds, Root: input.AsRoot, Params: input.Params, Script: input.Script, WaveSize: input.WaveSize, FailurePercent: input.FailurePercent, Canary: input.Canary})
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

func (h *BatchExecHandler) Resume(c *gin.Context) {
	user, ok := h.admin(c)
	if !ok {
		return
	}
	batch, err := h.Batches.Resume(user, c.Param("batchId"))
	switch {
	case errors.Is(err, batchexec.ErrNotPaused):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "the run is not paused"})
	case err != nil:
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "batch not found"})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true, "batch": batch})
	}
}

func (h *BatchExecHandler) ListScripts(c *gin.Context) {
	if !h.library(c) {
		return
	}
	scripts, err := h.Scripts.List(c.Request.Context())
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not read the script library"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "scripts": scripts})
}

func (h *BatchExecHandler) SaveScript(c *gin.Context) {
	if !h.library(c) {
		return
	}
	var input batchexec.Script
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid script"})
		return
	}
	script, err := h.Scripts.Save(c.Request.Context(), input)
	switch {
	case errors.Is(err, batchexec.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, batchexec.ErrScriptNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "script not found"})
	case err != nil:
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not save the script"})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true, "script": script})
	}
}

func (h *BatchExecHandler) DeleteScript(c *gin.Context) {
	if !h.library(c) {
		return
	}
	err := h.Scripts.Delete(c.Request.Context(), c.Param("scriptId"))
	switch {
	case errors.Is(err, batchexec.ErrScriptNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "script not found"})
	case err != nil:
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not delete the script"})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true})
	}
}
