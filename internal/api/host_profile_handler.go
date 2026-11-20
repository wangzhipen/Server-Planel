package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hostprofile"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// HostProfileHandler serves what the operator records about hosts: expiry,
// provider, renewal link, owner and a note.
type HostProfileHandler struct {
	Store *hostprofile.Store
	Hosts interface {
		AccessibleHosts(hosts.User) ([]hosts.Host, error)
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	// Changed is told after a save, so expiry alerts follow at once.
	Changed func()
}

func RegisterHostProfileRoutes(group *gin.RouterGroup, handler *HostProfileHandler) {
	group.GET(generated.GinPath("hosts.profiles"), handler.List)
	group.PUT(generated.GinPath("hosts.profile.save"), handler.Save)
}

func (h *HostProfileHandler) user(c *gin.Context) (hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return hosts.User{}, false
	}
	if h == nil || h.Store == nil || h.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host profiles are unavailable"})
		return hosts.User{}, false
	}
	return hosts.User{ID: principal.ID, Role: principal.Role}, true
}

// List returns the profiles of the hosts the caller can see.
func (h *HostProfileHandler) List(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	visible, err := h.Hosts.AccessibleHosts(user)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not list hosts"})
		return
	}
	allowed := make(map[string]bool, len(visible))
	for _, host := range visible {
		allowed[host.ID] = true
	}
	items, err := h.Store.List(c.Request.Context())
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not read host profiles"})
		return
	}
	profiles := []hostprofile.Profile{}
	for _, item := range items {
		if allowed[item.HostID] {
			profiles = append(profiles, item)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "profiles": profiles})
}

func (h *HostProfileHandler) Save(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	if user.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	hostID := c.Param("hostId")
	if _, err := h.Hosts.AuthorizeHost(user, hostID); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return
	}
	var input generated.V8HostProfileInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host profile"})
		return
	}
	saved, err := h.Store.Save(c.Request.Context(), hostprofile.Profile{HostID: hostID, ExpiresOn: input.ExpiresOn, Provider: input.Provider, RenewURL: input.RenewUrl, Owner: input.Owner, Note: input.Note})
	if errors.Is(err, hostprofile.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not save the host profile"})
		return
	}
	if h.Changed != nil {
		go h.Changed()
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "profile": saved})
}
