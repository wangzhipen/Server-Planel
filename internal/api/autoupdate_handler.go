package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/autoupdate"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// AutoUpdateHandler serves a host's scheduled system updates, for admins.
type AutoUpdateHandler struct {
	Engine *autoupdate.Engine
	Hosts  interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	Audit *audit.Service
	// Zone names the time zone schedules are in.
	Zone func() string
}

func RegisterAutoUpdateRoutes(group *gin.RouterGroup, h *AutoUpdateHandler) {
	group.GET(generated.GinPath("software.host.autoUpdate"), h.Get)
	group.PUT(generated.GinPath("software.host.autoUpdate.save"), h.Save)
	group.POST(generated.GinPath("software.host.autoUpdate.run"), h.RunNow)
}

func (h *AutoUpdateHandler) ready(c *gin.Context) (server.Principal, hosts.Host, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return principal, hosts.Host{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return principal, hosts.Host{}, false
	}
	if h == nil || h.Engine == nil || h.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "software management is unavailable"})
		return principal, hosts.Host{}, false
	}
	host, err := h.Hosts.AuthorizeHost(hosts.User{ID: principal.ID, Role: principal.Role}, c.Param("hostId"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return principal, host, false
	}
	return principal, host, true
}

func (h *AutoUpdateHandler) answer(c *gin.Context, hostID string) {
	policy, err := h.Engine.Store.Policy(c.Request.Context(), hostID)
	if err == nil {
		var runs []autoupdate.Run
		if runs, err = h.Engine.Store.Runs(c.Request.Context(), hostID); err == nil {
			c.JSON(http.StatusOK, gin.H{"success": true, "policy": policy, "runs": runs, "zone": h.Zone()})
			return
		}
	}
	c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "the update schedule could not be read"})
}

func (h *AutoUpdateHandler) Get(c *gin.Context) {
	if _, host, ok := h.ready(c); ok {
		h.answer(c, host.ID)
	}
}

func (h *AutoUpdateHandler) Save(c *gin.Context) {
	principal, host, ok := h.ready(c)
	if !ok {
		return
	}
	var input autoupdate.Policy
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	input.HostID = host.ID
	policy, err := h.Engine.Store.SavePolicy(c.Request.Context(), input)
	if errors.Is(err, autoupdate.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "定时更新的设置不正确，请检查时间和排除的软件包"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "the update schedule could not be saved"})
		return
	}
	message := "off"
	if policy.Enabled {
		message = "on at " + policy.At
	}
	h.record(c, principal, "software.host.auto_update.save", host.ID, "success", message)
	h.answer(c, host.ID)
}

func (h *AutoUpdateHandler) RunNow(c *gin.Context) {
	principal, host, ok := h.ready(c)
	if !ok {
		return
	}
	_, err := h.Engine.RunNow(c.Request.Context(), host.ID)
	switch {
	case errors.Is(err, autoupdate.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这台主机上已有更新在进行"})
		return
	case err != nil:
		h.record(c, principal, "software.host.auto_update.run", host.ID, "failure", err.Error())
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	h.record(c, principal, "software.host.auto_update.run", host.ID, "success", "")
	h.answer(c, host.ID)
}

func (h *AutoUpdateHandler) record(c *gin.Context, principal server.Principal, action, hostID, outcome, message string) {
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, HostID: hostID, Target: "system updates", Outcome: outcome, Message: message})
}
