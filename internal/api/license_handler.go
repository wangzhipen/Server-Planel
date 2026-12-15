package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/license"
	"github.com/gin-gonic/gin"
)

// The panel's licence (internal/license): shown in Settings → System, where
// an administrator installs or removes the licence file. Without one the
// panel is the free edition with nothing locked.

func (h *SystemHandler) files() *license.Files {
	return &license.Files{Store: h.settings, Keys: h.LicenseKeys}
}

// License answers what the panel is licensed as.
func (h *SystemHandler) License(c *gin.Context) {
	if _, ok := h.principal(c); !ok {
		return
	}
	status, err := h.files().Status(c.Request.Context())
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "license": status})
}

// SaveLicense installs a licence file.
func (h *SystemHandler) SaveLicense(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input struct {
		Text string `json:"text"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.Text) == "" || len(input.Text) > license.MaxFileSize {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": license.ErrFormat.Error()})
		return
	}
	status, err := h.files().Install(c.Request.Context(), input.Text)
	if err != nil {
		if errors.Is(err, license.ErrFormat) || errors.Is(err, license.ErrSignature) || strings.Contains(err.Error(), "expired") {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
		writeSettingsError(c, err)
		return
	}
	h.record(c, p, "settings.license.install", status.ID+" · "+status.Licensee+" · "+status.Edition)
	c.JSON(http.StatusOK, gin.H{"success": true, "license": status})
}

// DeleteLicense removes the licence; the panel becomes the free edition.
func (h *SystemHandler) DeleteLicense(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	before, _ := h.files().Status(c.Request.Context())
	if err := h.files().Remove(c.Request.Context()); err != nil {
		writeSettingsError(c, err)
		return
	}
	h.record(c, p, "settings.license.remove", before.ID)
	status, _ := h.files().Status(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{"success": true, "license": status})
}
