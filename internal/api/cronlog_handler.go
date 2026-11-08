package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/cronlog"
	"github.com/dapenginfo/server-panel-v4/internal/dockerstats"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// CronLogHandler serves the run logs of panel-created cron tasks (admin).
type CronLogHandler struct {
	service *cronlog.Service
	audit   *audit.Service
	// docker samples live container resource use on the same channel.
	docker *dockerstats.Service
}

func NewCronLogHandler(service *cronlog.Service, auditService *audit.Service, docker *dockerstats.Service) *CronLogHandler {
	return &CronLogHandler{service: service, audit: auditService, docker: docker}
}

func RegisterCronLogRoutes(group *gin.RouterGroup, handler *CronLogHandler) {
	group.POST(generated.GinPath("cron.status"), handler.Status)
	group.POST(generated.GinPath("cron.log"), handler.Log)
	group.POST(generated.GinPath("cron.logClear"), handler.Clear)
	group.POST(generated.GinPath("cron.history"), handler.History)
	group.POST(generated.GinPath("docker.stats"), handler.DockerStats)
}

func (h *CronLogHandler) ready(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, false
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "cron logs are unavailable"})
		return server.Principal{}, false
	}
	return principal, true
}

type cronLogInput struct {
	HostID string `json:"hostId"`
	Scope  string `json:"scope"`
	Name   string `json:"name"`
	Lines  int    `json:"lines"`
}

func writeCronLogError(c *gin.Context, err error) {
	if errors.Is(err, cronlog.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
}

func (h *CronLogHandler) Status(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	var input cronLogInput
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	runs, err := h.service.Status(c.Request.Context(), input.HostID)
	if err != nil {
		writeCronLogError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "runs": runs})
}

func (h *CronLogHandler) Log(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	var input cronLogInput
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	text, err := h.service.Log(c.Request.Context(), input.HostID, input.Scope, input.Name, input.Lines)
	if err != nil {
		writeCronLogError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "log": text})
}

func (h *CronLogHandler) History(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	var input cronLogInput
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	runs, err := h.service.History(c.Request.Context(), input.HostID, input.Scope, input.Name)
	if err != nil {
		writeCronLogError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "runs": runs})
}

func (h *CronLogHandler) Clear(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input cronLogInput
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	if err := h.service.Clear(c.Request.Context(), input.HostID, input.Scope, input.Name); err != nil {
		writeCronLogError(c, err)
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "cron.log.clear", HostID: input.HostID, Target: input.Scope + ":" + input.Name, Outcome: "success"})
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *CronLogHandler) DockerStats(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	var input cronLogInput
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	stats, err := h.docker.Sample(c.Request.Context(), input.HostID)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "stats": stats})
}
