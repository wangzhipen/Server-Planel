package api

import (
	"encoding/json"
	"errors"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
	"github.com/gin-gonic/gin"
)

// Passkeys in account settings (account plan A7). The browser talks to the
// authenticator; these routes hand out the options and check the answer.
// Adding one and removing one need a recent identity check (reauth.go).

func registerPasskeyRoutes(group *gin.RouterGroup, h *AccountHandler) {
	group.GET(generated.GinPath("account.passkeys"), h.Passkeys)
	group.POST(generated.GinPath("account.passkeys.begin"), h.BeginPasskey)
	group.POST(generated.GinPath("account.passkeys.add"), h.AddPasskey)
	group.PUT(generated.GinPath("account.passkey.rename"), h.RenamePasskey)
	group.DELETE(generated.GinPath("account.passkey.delete"), h.DeletePasskey)
}

func writePasskeyError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, auth.ErrPasskeyNeedsDomain), errors.Is(err, auth.ErrPasskeyNeedsHTTPS), errors.Is(err, auth.ErrPasskeyLimit):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, auth.ErrPasskeyFailed):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, auth.ErrPasskeyNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	default:
		writeAccountError(c, err)
	}
}

// passkeyRP is the relying party the request reached, or why passkeys
// cannot work at this address.
func (h *AccountHandler) passkeyRP(c *gin.Context) (auth.PasskeyRP, error) {
	if h.BaseURL == nil {
		return auth.PasskeyRP{}, auth.ErrPasskeyNeedsDomain
	}
	return auth.PasskeyRPFor(h.BaseURL(c.Request))
}

func (h *AccountHandler) Passkeys(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	items, err := h.auth.ListPasskeys(c.Request.Context(), p.ID)
	if err != nil {
		writePasskeyError(c, err)
		return
	}
	body := gin.H{"success": true, "available": true, "passkeys": items, "signInAllowed": !h.auth.Policy(c.Request.Context()).PasskeySignInDisabled}
	if _, err := h.passkeyRP(c); err != nil {
		reason := "domain"
		if errors.Is(err, auth.ErrPasskeyNeedsHTTPS) {
			reason = "https"
		}
		body["available"], body["reason"] = false, reason
	}
	c.JSON(http.StatusOK, body)
}

func (h *AccountHandler) BeginPasskey(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	rp, err := h.passkeyRP(c)
	if err != nil {
		writePasskeyError(c, err)
		return
	}
	options, ceremony, err := h.auth.BeginPasskeyRegistration(c.Request.Context(), rp, p.ID)
	if err != nil {
		writePasskeyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "ceremony": ceremony, "options": options})
}

func (h *AccountHandler) AddPasskey(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input struct {
		Ceremony   string          `json:"ceremony"`
		Name       string          `json:"name"`
		Credential json.RawMessage `json:"credential"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if err := c.ShouldBindJSON(&input); err != nil || input.Ceremony == "" || len(input.Credential) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid passkey request"})
		return
	}
	rp, err := h.passkeyRP(c)
	if err != nil {
		writePasskeyError(c, err)
		return
	}
	passkey, err := h.auth.FinishPasskeyRegistration(c.Request.Context(), rp, p.ID, input.Ceremony, input.Name, input.Credential)
	if err != nil {
		h.record(c, p, "account.passkey.add", p.ID, "failed", err.Error())
		writePasskeyError(c, err)
		return
	}
	h.record(c, p, "account.passkey.add", p.ID, "success", "passkey "+passkey.Name+" added")
	h.Notices.Notify(c.Request.Context(), p.ID, p.Username, sysmail.EventPasskeyAdded, h.address(c), passkey.Name)
	c.JSON(http.StatusOK, gin.H{"success": true, "passkey": passkey})
}

func (h *AccountHandler) RenamePasskey(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8PasskeyRename
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid passkey request"})
		return
	}
	if err := h.auth.RenamePasskey(c.Request.Context(), p.ID, c.Param("passkeyId"), input.Name); err != nil {
		writePasskeyError(c, err)
		return
	}
	h.record(c, p, "account.passkey.rename", p.ID, "success", "passkey renamed")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AccountHandler) DeletePasskey(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	name, err := h.auth.DeletePasskey(c.Request.Context(), p.ID, c.Param("passkeyId"))
	if err != nil {
		writePasskeyError(c, err)
		return
	}
	h.record(c, p, "account.passkey.delete", p.ID, "success", "passkey "+name+" removed")
	c.JSON(http.StatusOK, gin.H{"success": true})
}
