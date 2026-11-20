package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// Desktop client settings sync (plan C9): a client may keep its workspaces,
// shortcuts, snippets and appearance with the account, so signing in on
// another computer brings them back. The panel stores them sealed with its
// secret key, one versioned copy per user; a save based on an older version
// is refused, so two computers never overwrite each other unseen.

const (
	clientSettingsLimit  = 256 << 10
	clientSettingsPrefix = "client-sync:"
)

type clientSettingsRecord struct {
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
	Device    string    `json:"device"`
	Sealed    string    `json:"sealed"`
}

// clientSettingsLock serialises read-modify-write of the per-user copies.
var clientSettingsLock sync.Mutex

// SetClientSettingsSealer gives the handler the panel's secret sealing; without
// it, settings sync answers that it is unavailable rather than store plain text.
func (h *AccountHandler) SetClientSettingsSealer(seal, open func(string) (string, error)) {
	h.sealSettings, h.openSettings = seal, open
}

func (h *AccountHandler) clientSettingsReady(c *gin.Context) bool {
	if h.settings == nil || h.sealSettings == nil || h.openSettings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "settings sync is unavailable on this panel"})
		return false
	}
	return true
}

func (h *AccountHandler) loadClientSettings(c *gin.Context, userID string) (clientSettingsRecord, bool) {
	var record clientSettingsRecord
	if _, err := h.settings.GetJSON(c.Request.Context(), clientSettingsPrefix+userID, &record); err != nil {
		writeAccountError(c, err)
		return record, false
	}
	return record, true
}

func (h *AccountHandler) clientSettingsResponse(c *gin.Context, status int, record clientSettingsRecord) {
	body := gin.H{"success": status == http.StatusOK, "stored": record.Sealed != "", "version": record.Version}
	if status == http.StatusConflict {
		body["message"] = "the settings were changed on another computer"
	}
	if record.Sealed != "" {
		plain, err := h.openSettings(record.Sealed)
		var data map[string]any
		if err != nil || json.Unmarshal([]byte(plain), &data) != nil {
			attachCause(c, err)
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "the stored settings cannot be read; save them again from a client"})
			return
		}
		body["data"], body["device"], body["updatedAt"] = data, record.Device, record.UpdatedAt.UTC().Format(time.RFC3339)
	}
	c.JSON(status, body)
}

func (h *AccountHandler) ClientSettings(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.clientSettingsReady(c) {
		return
	}
	if record, ok := h.loadClientSettings(c, p.ID); ok {
		h.clientSettingsResponse(c, http.StatusOK, record)
	}
}

type clientSettingsInput struct {
	BaseVersion int             `json:"baseVersion"`
	Device      string          `json:"device"`
	Data        json.RawMessage `json:"data"`
}

func (h *AccountHandler) SaveClientSettings(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.clientSettingsReady(c) {
		return
	}
	var input clientSettingsInput
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, clientSettingsLimit+4096)
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid settings, or larger than 256 KB"})
		return
	}
	var data map[string]any
	if len(input.Data) > clientSettingsLimit || json.Unmarshal(input.Data, &data) != nil || data == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "settings must be an object of at most 256 KB"})
		return
	}
	clientSettingsLock.Lock()
	defer clientSettingsLock.Unlock()
	record, ok := h.loadClientSettings(c, p.ID)
	if !ok {
		return
	}
	if input.BaseVersion != record.Version {
		h.clientSettingsResponse(c, http.StatusConflict, record)
		return
	}
	sealed, err := h.sealSettings(string(input.Data))
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "settings sync is unavailable on this panel"})
		return
	}
	device := strings.TrimSpace(input.Device)
	if len(device) > 80 {
		device = device[:80]
	}
	record = clientSettingsRecord{Version: record.Version + 1, UpdatedAt: time.Now(), Device: device, Sealed: sealed}
	if err := h.settings.SetJSON(c.Request.Context(), clientSettingsPrefix+p.ID, record); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "account.client-settings.save", p.ID, "success", "client settings saved from "+device)
	h.clientSettingsResponse(c, http.StatusOK, record)
}

func (h *AccountHandler) DeleteClientSettings(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.clientSettingsReady(c) {
		return
	}
	clientSettingsLock.Lock()
	defer clientSettingsLock.Unlock()
	record, ok := h.loadClientSettings(c, p.ID)
	if !ok {
		return
	}
	// The version carries on, so a client holding the old copy cannot save over the removal unseen.
	record = clientSettingsRecord{Version: record.Version + 1, UpdatedAt: time.Now()}
	if err := h.settings.SetJSON(c.Request.Context(), clientSettingsPrefix+p.ID, record); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "account.client-settings.delete", p.ID, "success", "client settings removed from the panel")
	c.JSON(http.StatusOK, gin.H{"success": true})
}
