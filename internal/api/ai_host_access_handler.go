package api

import (
	"net/http"
	"strings"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// Host AI access as one user sees it (plan I12): the page shows its AI
// entries as unavailable, with the reason, instead of letting the user click
// and be refused. "denied" means the user cannot reach the host at all.
const hostAIDenied = "denied"

// HostAIAccess answers whether the assistant may read and change one host for
// the signed-in user: the host's AI access level combined with the user's
// own permission on the host.
func (h *AIExtraHandler) HostAIAccess(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if h == nil || h.Core == nil || h.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
		return
	}
	hostID := strings.TrimSpace(c.Param("hostId"))
	user := hosts.User{ID: principal.ID, Role: principal.Role}
	if _, err := h.Hosts.AuthorizeHost(user, hostID); hostID == "" || err != nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "access": hostAIDenied, "canChange": false, "reason": "you do not have access to this host"})
		return
	}
	access := h.Core.HostAIAccess(c.Request.Context(), hostID)
	result := gin.H{"success": true, "access": access, "canChange": false, "reason": ""}
	switch access {
	case core.HostAIOff:
		result["reason"] = core.ErrHostAIOff.Error()
	case core.HostAIReadOnly:
		result["reason"] = core.ErrHostAIReadOnly.Error()
	default:
		if hosts.RequireLevel(h.Hosts, user, hostID, hosts.LevelOperate) == nil {
			result["canChange"] = true
		} else {
			result["reason"] = "your permission on this host allows reading only, so the assistant can look but not change anything"
		}
	}
	c.JSON(http.StatusOK, result)
}

// Draft fills one form field from a description (plan I4). It only returns
// text for the page to show; the user's own save does the rest.
func (h *AIExtraHandler) Draft(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if h == nil || h.Core == nil || h.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
		return
	}
	var input core.DraftRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid draft request"})
		return
	}
	input.HostID = strings.TrimSpace(input.HostID)
	if input.HostID != "" {
		if _, err := h.Hosts.AuthorizeHost(hosts.User{ID: principal.ID, Role: principal.Role}, input.HostID); err != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
			return
		}
	}
	input.UserID = principal.ID
	result, err := h.Core.Draft(c.Request.Context(), input)
	if core.IsDraftInputError(err) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		writeAIServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "value": result.Value, "note": result.Note})
}
