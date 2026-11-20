package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

// FailedServicesHandler keeps the per-host list of failed services the
// operator ignores.
type FailedServicesHandler struct {
	Settings *settings.Service
	Hosts    interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	// BuiltIn names the failures ignored on every host.
	BuiltIn []string
	// Changed is told when a host's list changes.
	Changed func()
}

func RegisterFailedServicesRoutes(group *gin.RouterGroup, handler *FailedServicesHandler) {
	group.GET(generated.GinPath("hosts.services.ignored-failures"), handler.List)
	group.PUT(generated.GinPath("hosts.service.ignore-failure"), handler.Set)
}

func (h *FailedServicesHandler) user(c *gin.Context, admin bool) (hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return hosts.User{}, false
	}
	user := hosts.User{ID: principal.ID, Role: principal.Role}
	if admin && principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return user, false
	}
	if h == nil || h.Settings == nil || h.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "settings are unavailable"})
		return user, false
	}
	if _, err := h.Hosts.AuthorizeHost(user, c.Param("hostId")); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return user, false
	}
	return user, true
}

func (h *FailedServicesHandler) List(c *gin.Context) {
	if _, ok := h.user(c, false); !ok {
		return
	}
	all, err := h.Settings.IgnoredFailedServices(c.Request.Context())
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not read the ignored services"})
		return
	}
	h.reply(c, all[c.Param("hostId")])
}

func (h *FailedServicesHandler) Set(c *gin.Context) {
	if _, ok := h.user(c, true); !ok {
		return
	}
	var input generated.V8IgnoreFailureRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	list, err := h.Settings.SetIgnoredFailedService(c.Request.Context(), c.Param("hostId"), c.Param("serviceName"), input.Ignore)
	if errors.Is(err, settings.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not save the ignored services"})
		return
	}
	if h.Changed != nil {
		h.Changed()
	}
	h.reply(c, list)
}

func (h *FailedServicesHandler) reply(c *gin.Context, list []string) {
	if list == nil {
		list = []string{}
	}
	builtIn := h.BuiltIn
	if builtIn == nil {
		builtIn = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": c.Param("hostId"), "services": list, "builtIn": builtIn})
}
