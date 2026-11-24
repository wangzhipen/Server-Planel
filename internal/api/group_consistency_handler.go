package api

import (
	"context"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostcompare"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// GroupConsistencyHandler serves a group's "should look alike" switch and
// its last check (O3): the hosts that differ from the rest of the group.
type GroupConsistencyHandler struct {
	Store hostcompare.Store
	// GroupExists: the group is known.
	GroupExists func(ctx context.Context, groupID string) bool
	// Run checks the group now and stores the result.
	Run     func(ctx context.Context, groupID string) (hostcompare.GroupCheck, error)
	Audit   *audit.Service
	Changed func()
}

func RegisterGroupConsistencyRoutes(group *gin.RouterGroup, handler *GroupConsistencyHandler) {
	group.GET(generated.GinPath("hostgroups.consistency"), handler.Get)
	group.PUT(generated.GinPath("hostgroups.consistency.update"), handler.Update)
	group.POST(generated.GinPath("hostgroups.consistency.check"), handler.Check)
}

func (h *GroupConsistencyHandler) admin(c *gin.Context) (server.Principal, string, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return principal, "", false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin role required"})
		return principal, "", false
	}
	if h == nil || h.Store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "group consistency is unavailable"})
		return principal, "", false
	}
	groupID := c.Param("groupId")
	if h.GroupExists != nil && !h.GroupExists(c.Request.Context(), groupID) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host group not found"})
		return principal, "", false
	}
	return principal, groupID, true
}

func (h *GroupConsistencyHandler) Get(c *gin.Context) {
	_, groupID, ok := h.admin(c)
	if !ok {
		return
	}
	check, err := h.Store.Get(c.Request.Context(), groupID)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not read the group check"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "check": check})
}

type groupConsistencyInput struct {
	Enabled bool `json:"enabled"`
}

// Update turns the daily check on or off; turning it on checks at once.
func (h *GroupConsistencyHandler) Update(c *gin.Context) {
	principal, groupID, ok := h.admin(c)
	if !ok {
		return
	}
	var input groupConsistencyInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid group check"})
		return
	}
	ctx := c.Request.Context()
	check, err := h.Store.SetEnabled(ctx, groupID, input.Enabled)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not save the group check"})
		return
	}
	state := "off"
	if input.Enabled {
		state = "on"
		if h.Run != nil {
			if ran, err := h.Run(ctx, groupID); err == nil {
				check = ran
			}
		}
	}
	audit.RecordBestEffort(ctx, h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "host_group.consistency", Target: groupID, Outcome: "success", Message: "consistency check " + state})
	if h.Changed != nil {
		h.Changed()
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "check": check})
}

// Check runs the check now.
func (h *GroupConsistencyHandler) Check(c *gin.Context) {
	_, groupID, ok := h.admin(c)
	if !ok {
		return
	}
	if h.Run == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "group consistency is unavailable"})
		return
	}
	check, err := h.Run(c.Request.Context(), groupID)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not check the group"})
		return
	}
	if h.Changed != nil {
		h.Changed()
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "check": check})
}
