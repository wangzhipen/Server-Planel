package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// The first-run wizard (delivery plan 2.1) walks a new administrator through
// the password and two-factor sign-in, the panel address and certificate, the
// first host, a notification channel and the panel's own backup. Its state is
// one value for the whole panel: a new panel opens the wizard after the first
// sign-in until an administrator finishes or skips it, and anyone can start it
// again from the settings.

const onboardingKey = "onboarding.state"

var onboardingStates = map[string]bool{"pending": true, "skipped": true, "done": true}

type onboardingRecord struct {
	State     string `json:"state"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	UpdatedBy string `json:"updatedBy,omitempty"`
}

func (h *WorkflowHandler) GetOnboarding(c *gin.Context) {
	_, user, ok := h.actor(c)
	if !ok || !onboardingAdmin(c, user.Role) {
		return
	}
	if h.settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "settings unavailable"})
		return
	}
	var record onboardingRecord
	found, err := h.settings.GetJSON(c.Request.Context(), onboardingKey, &record)
	if err != nil {
		h.settingsError(c, err)
		return
	}
	if !found || !onboardingStates[record.State] {
		// Never recorded: a panel that already manages hosts was set up
		// before the wizard existed, so it must not be pushed into it.
		record = onboardingRecord{State: "pending"}
		if h.hosts != nil {
			if managed, err := h.hosts.AccessibleHosts(user); err == nil && len(managed) > 0 {
				record.State = "done"
			}
		}
	}
	c.JSON(http.StatusOK, onboardingResponse(record))
}

func (h *WorkflowHandler) SaveOnboarding(c *gin.Context) {
	principal, user, ok := h.actor(c)
	if !ok || !onboardingAdmin(c, user.Role) {
		return
	}
	if h.settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "settings unavailable"})
		return
	}
	var input struct {
		State string `json:"state"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || !onboardingStates[input.State] {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "state must be pending, skipped or done"})
		return
	}
	record := onboardingRecord{State: input.State, UpdatedAt: time.Now().UTC().Format(time.RFC3339), UpdatedBy: principal.Username}
	if err := h.settings.SetJSON(c.Request.Context(), onboardingKey, record); err != nil {
		h.settingsError(c, err)
		return
	}
	h.record(c, principal, "onboarding.update", "", input.State, "success")
	c.JSON(http.StatusOK, onboardingResponse(record))
}

func onboardingResponse(record onboardingRecord) gin.H {
	response := gin.H{"success": true, "state": record.State}
	if record.UpdatedAt != "" {
		response["updatedAt"] = record.UpdatedAt
	}
	if record.UpdatedBy != "" {
		response["updatedBy"] = record.UpdatedBy
	}
	return response
}

func onboardingAdmin(c *gin.Context, role string) bool {
	if role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return false
	}
	return true
}
