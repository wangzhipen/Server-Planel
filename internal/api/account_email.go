package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
	"github.com/gin-gonic/gin"
)

// System mail (account plan A1) and email verification (A2).

// MailChannelLister lists the notification channels (the e-mail ones can
// carry system mail).
type MailChannelLister interface {
	List(ctx context.Context) ([]notification.PublicChannel, error)
}

// Messages the browser translates (frontend/src/errors/server-messages.ts).
const (
	msgEmailNeedsVerify = "修改邮箱需要先验证新地址，请使用「更换邮箱」"
	msgMailFailed       = "邮件发送失败，请稍后再试或联系管理员"
	msgMailChannel      = "系统邮件只能使用已启用的邮件渠道"
	msgMailNoRecipient  = "请填写收件邮箱"
	msgMailFailedDetail = "邮件发送失败：%s"
)

// VerifyEmailPath is the page the verification link opens (internal/web).
const VerifyEmailPath = "/verify-email"

func registerMailRoutes(group *gin.RouterGroup, h *AccountHandler) {
	group.POST(generated.GinPath("account.email.change"), h.RequestEmailChange)
	group.DELETE(generated.GinPath("account.email.cancel"), h.CancelEmailChange)
	group.PUT(generated.GinPath("account.language"), h.SetLanguage)
	group.GET(generated.GinPath("settings.mail"), h.SystemMail)
	group.PUT(generated.GinPath("settings.mail.update"), h.SaveSystemMail)
	group.POST(generated.GinPath("settings.mail.test"), h.TestSystemMail)
}

func writeMailError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, sysmail.ErrNotConfigured):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": sysmail.ErrNotConfigured.Error()})
	case errors.Is(err, sysmail.ErrRateLimited):
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "message": sysmail.ErrRateLimited.Error()})
	case errors.Is(err, sysmail.ErrInvalid), errors.Is(err, notification.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": msgMailFailed})
	}
}

func writeEmailError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, auth.ErrEmailTaken):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": auth.ErrEmailTaken.Error()})
	case errors.Is(err, auth.ErrEmailUnchanged):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": auth.ErrEmailUnchanged.Error()})
	default:
		writeAccountError(c, err)
	}
}

// RecordMail writes one system mail attempt to the audit log.
func RecordMail(service *audit.Service) func(context.Context, sysmail.Outcome) {
	return func(ctx context.Context, outcome sysmail.Outcome) {
		event := audit.Event{Action: "mail.send", Target: outcome.To, Outcome: "success", Message: outcome.Template + " sent"}
		if outcome.Err != nil {
			event.Outcome, event.Message = "failed", outcome.Template+": "+outcome.Err.Error()
		}
		audit.RecordBestEffort(ctx, service, event)
	}
}

func (h *AccountHandler) mailLink(c *gin.Context, token string) string {
	base := ""
	if h.BaseURL != nil {
		base = strings.TrimRight(h.BaseURL(c.Request), "/")
	}
	return base + VerifyEmailPath + "?t=" + url.QueryEscape(token)
}

// RequestEmailChange sends a verification link to the new address; the
// account keeps its old address until the link is opened. The gateway asks
// for the password first (a changed address later receives reset links).
func (h *AccountHandler) RequestEmailChange(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8AccountEmailChange
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid email request"})
		return
	}
	if !h.Mail.Configured(c.Request.Context()) {
		writeMailError(c, sysmail.ErrNotConfigured)
		return
	}
	ctx := c.Request.Context()
	token, err := h.auth.RequestEmailChange(ctx, p.ID, input.Email, input.Language)
	if err != nil {
		writeEmailError(c, err)
		return
	}
	state, err := h.auth.EmailState(ctx, p.ID)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	err = h.Mail.Send(ctx, sysmail.Mail{To: state.Pending, Language: input.Language, Template: sysmail.TemplateEmailVerify, Data: sysmail.Data{Username: p.Username, Link: h.mailLink(c, token)}})
	if err != nil {
		// No link reached the address, so nothing should wait for one.
		_ = h.auth.CancelEmailChange(ctx, p.ID)
		h.record(c, p, "account.email.request", p.ID, "failed", "verification mail to "+sysmail.Mask(state.Pending)+" not sent")
		writeMailError(c, err)
		return
	}
	h.record(c, p, "account.email.request", p.ID, "success", "verification link sent to "+sysmail.Mask(state.Pending))
	c.JSON(http.StatusOK, gin.H{"success": true, "pendingEmail": state.Pending, "expiresAt": state.PendingExpires.UTC().Format(time.RFC3339)})
}

// CancelEmailChange drops a waiting address; its link stops working.
func (h *AccountHandler) CancelEmailChange(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	if err := h.auth.CancelEmailChange(c.Request.Context(), p.ID); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "account.email.cancel", p.ID, "success", "pending email change cancelled")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// SetLanguage remembers the interface language for the caller's mail.
func (h *AccountHandler) SetLanguage(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8AccountLanguage
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid language"})
		return
	}
	if err := h.auth.SetMailLanguage(c.Request.Context(), p.ID, input.Language); err != nil {
		writeAccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AccountHandler) systemMailResponse(c *gin.Context, value sysmail.Settings) {
	c.JSON(http.StatusOK, gin.H{"success": true, "channelId": value.ChannelID, "configured": value.ChannelID != ""})
}

// SystemMail returns the channel system mail goes out through.
func (h *AccountHandler) SystemMail(c *gin.Context) {
	if _, ok := h.principal(c); !ok {
		return
	}
	value, err := h.Mail.Load(c.Request.Context())
	if err != nil {
		writeMailError(c, err)
		return
	}
	h.systemMailResponse(c, value)
}

// SaveSystemMail chooses the channel (empty turns system mail off). Only an
// enabled e-mail channel qualifies.
func (h *AccountHandler) SaveSystemMail(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8SystemMailInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid mail settings"})
		return
	}
	id := strings.TrimSpace(input.ChannelId)
	if id != "" {
		if h.MailChannels == nil {
			writeMailError(c, sysmail.ErrNotConfigured)
			return
		}
		channels, err := h.MailChannels.List(c.Request.Context())
		if err != nil {
			writeMailError(c, err)
			return
		}
		found := false
		for _, channel := range channels {
			if channel.ID == id && channel.Type == "email" && channel.Enabled {
				found = true
			}
		}
		if !found {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": msgMailChannel})
			return
		}
	}
	value, err := h.Mail.Save(c.Request.Context(), sysmail.Settings{ChannelID: id})
	if err != nil {
		writeMailError(c, err)
		return
	}
	message := "system mail turned off"
	if id != "" {
		message = "system mail channel set to " + id
	}
	h.record(c, p, "settings.mail.update", "system-mail", "success", message)
	h.systemMailResponse(c, value)
}

// TestSystemMail sends the test template to an address, or to the
// administrator's own address.
func (h *AccountHandler) TestSystemMail(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8SystemMailTest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid test request"})
		return
	}
	ctx := c.Request.Context()
	to, language := strings.TrimSpace(input.To), "zh"
	if state, err := h.auth.EmailState(ctx, p.ID); err == nil {
		language = state.Language
		if to == "" {
			to = state.Email
		}
	}
	if to == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": msgMailNoRecipient})
		return
	}
	if err := h.Mail.Send(ctx, sysmail.Mail{To: to, Language: language, Template: sysmail.TemplateTest}); err != nil {
		h.record(c, p, "settings.mail.test", "system-mail", "failed", "test mail to "+sysmail.Mask(to)+": "+err.Error())
		if !errors.Is(err, sysmail.ErrNotConfigured) && !errors.Is(err, sysmail.ErrRateLimited) && !errors.Is(err, sysmail.ErrInvalid) {
			// The administrator chose the server; its answer helps them fix it.
			c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": fmt.Sprintf(msgMailFailedDetail, err.Error())})
			return
		}
		writeMailError(c, err)
		return
	}
	h.record(c, p, "settings.mail.test", "system-mail", "success", "test mail sent to "+sysmail.Mask(to))
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// profileJSON turns the profile into fields the response can extend.
func profileJSON(profile auth.Profile) map[string]any {
	out := map[string]any{}
	raw, err := json.Marshal(profile)
	if err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}
