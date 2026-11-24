package api

import (
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/gin-gonic/gin"
)

func (h *AlertCenterHandler) Policies(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	policies := h.Hub.GetPolicies(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{"success": true, "policies": policies})
}

func (h *AlertCenterHandler) SavePolicies(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	var input alerthub.PolicySet
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "告警规则参数无效"})
		return
	}
	saved, err := h.Hub.SavePolicies(c.Request.Context(), input)
	if err != nil {
		writeAlertHubError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "policies": saved})
}

func (h *AlertCenterHandler) RotateInboundToken(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	current := h.Hub.GetPolicies(c.Request.Context())
	current.Inbound.Token = alerthub.GenerateToken()
	saved, err := h.Hub.SavePolicies(c.Request.Context(), current)
	if err != nil {
		writeAlertHubError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "policies": saved})
}
