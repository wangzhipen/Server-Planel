package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/sitestage"
	"github.com/gin-gonic/gin"
)

// SiteStageHandler serves the staging copies of static websites, for admins.
type SiteStageHandler struct {
	Service *sitestage.Service
	Hosts   interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	Audit *audit.Service
}

func RegisterSiteStageRoutes(group *gin.RouterGroup, h *SiteStageHandler) {
	group.POST(generated.GinPath("siteStage.status"), h.Status)
	group.POST(generated.GinPath("siteStage.action"), h.Action)
}

type siteStageRequest struct {
	HostID string `json:"hostId"`
	Domain string `json:"domain"`
	sitestage.Request
}

func (h *SiteStageHandler) ready(c *gin.Context) (server.Principal, siteStageRequest, bool) {
	var input siteStageRequest
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return principal, input, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return principal, input, false
	}
	if h == nil || h.Service == nil || h.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "website staging is unavailable"})
		return principal, input, false
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return principal, input, false
	}
	host, err := h.Hosts.AuthorizeHost(hosts.User{ID: principal.ID, Role: principal.Role}, input.HostID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return principal, input, false
	}
	input.HostID = host.ID
	return principal, input, true
}

func (h *SiteStageHandler) answer(c *gin.Context, status sitestage.Status, err error) {
	switch {
	case errors.Is(err, sitestage.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "预发布的设置不正确，请检查端口（1024 以上）和允许的 IP"})
	case errors.Is(err, sitestage.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, sitestage.ErrDrift):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error(), "code": "site_drift"})
	case err != nil:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true, "status": status})
	}
}

func (h *SiteStageHandler) Status(c *gin.Context) {
	if _, input, ok := h.ready(c); ok {
		status, err := h.Service.Status(c.Request.Context(), input.HostID, input.Domain)
		h.answer(c, status, err)
	}
}

func (h *SiteStageHandler) Action(c *gin.Context) {
	principal, input, ok := h.ready(c)
	if !ok {
		return
	}
	status, err := h.Service.Do(c.Request.Context(), input.HostID, input.Domain, input.Request)
	if !errors.Is(err, sitestage.ErrInvalid) {
		event := audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "site.staging." + input.Action, HostID: input.HostID, Target: input.Domain, Outcome: "success"}
		if err != nil {
			event.Outcome, event.Message = "failure", err.Error()
		}
		audit.RecordBestEffort(c.Request.Context(), h.Audit, event)
	}
	h.answer(c, status, err)
}
