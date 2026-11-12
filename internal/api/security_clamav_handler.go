package api

import (
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/security"
	"github.com/gin-gonic/gin"
)

// ClamAV shows a host's ClamAV version, signature databases and update source.
func (h *SecurityHandler) ClamAV(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	state, err := h.service.ClamAVStatus(c.Request.Context(), c.Param("hostId"))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "clamav": state})
}

// ClamAVAction updates the signatures: now (update), through a private
// mirror (mirror) or from files on the host (import).
func (h *SecurityHandler) ClamAVAction(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Action string `json:"action"`
		Mirror string `json:"mirror"`
		Dir    string `json:"dir"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	ctx, hostID := c.Request.Context(), c.Param("hostId")
	var outcome security.ClamAVOutcome
	var err error
	target := ""
	switch input.Action {
	case "update":
		outcome, err = h.service.UpdateClamAV(ctx, hostID)
	case "mirror":
		target = input.Mirror
		outcome, err = h.service.SetClamAVMirror(ctx, hostID, input.Mirror)
	case "import":
		target = input.Dir
		outcome, err = h.service.ImportClamAV(ctx, hostID, input.Dir)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "action must be update, mirror or import"})
		return
	}
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.clamav."+input.Action, hostID, target, outcome.Message)
	c.JSON(http.StatusOK, gin.H{"success": true, "result": outcome})
}
