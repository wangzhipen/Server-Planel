package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
	"github.com/gin-gonic/gin"
)

// InvitePath is the public page where an invitation is accepted.
const InvitePath = "/invite"

func registerInviteRoutes(group *gin.RouterGroup, h *AccountHandler) {
	group.GET(generated.GinPath("users.invites"), h.Invites)
	group.POST(generated.GinPath("users.invites.create"), h.CreateInvite)
	group.POST("/users/invites/:inviteId/resend", h.ResendInvite)
	group.DELETE(generated.GinPath("users.invites.revoke"), h.RevokeInvite)
}

func writeInviteError(c *gin.Context, err error) {
	if errors.Is(err, auth.ErrInviteToken) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
		return
	}
	writeEmailError(c, err)
}

func (h *AccountHandler) inviteLink(c *gin.Context, token string) string {
	base := ""
	if h.BaseURL != nil {
		base = strings.TrimRight(h.BaseURL(c.Request), "/")
	}
	return base + InvitePath + "?t=" + url.QueryEscape(token)
}

func (h *AccountHandler) Invites(c *gin.Context) {
	if _, ok := h.principal(c); !ok {
		return
	}
	items, err := h.auth.ListInvites(c.Request.Context())
	if err != nil {
		writeInviteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "invites": items})
}

// CreateInvite records an invitation and returns its link. With send it is
// mailed too; a mail that fails leaves the invitation in place, so the
// administrator can still copy the link.
func (h *AccountHandler) CreateInvite(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8InviteInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid invitation request"})
		return
	}
	ctx := c.Request.Context()
	invite, token, err := h.auth.CreateInvite(ctx, p.ID, auth.InviteInput{Email: input.Email, Role: input.Role, Level: input.Level, HostIDs: input.HostIds, Days: input.Days})
	if err != nil {
		h.record(c, p, "user.invite.create", sysmail.Mask(input.Email), "failed", err.Error())
		writeInviteError(c, err)
		return
	}
	link := h.inviteLink(c, token)
	target := invite.ID
	mailed, mailError := false, ""
	if input.Send {
		err := sysmail.ErrNotConfigured
		if h.Mail != nil {
			err = h.Mail.Send(ctx, sysmail.Mail{To: invite.Email, Language: input.Language, Template: sysmail.TemplateInvite, Data: sysmail.Data{Username: p.Username, Role: invite.Role, Link: link, Expires: invite.ExpiresAt}})
		}
		if err != nil {
			mailError = err.Error()
		} else {
			mailed = true
		}
	}
	message := "invited " + sysmail.Mask(invite.Email) + " as " + invite.Role + ", until " + invite.ExpiresAt.Format("2006-01-02 15:04 UTC")
	if len(invite.HostIDs) > 0 {
		message += ", hosts " + strings.Join(invite.HostIDs, ",") + " (" + invite.Level + ")"
	}
	switch {
	case mailed:
		message += "; link mailed"
	case input.Send:
		message += "; mail not sent, link shown to the administrator"
	default:
		message += "; link shown to the administrator"
	}
	h.record(c, p, "user.invite.create", target, "success", message)
	c.JSON(http.StatusOK, gin.H{"success": true, "invite": invite, "link": link, "mailed": mailed, "mailError": mailError})
}

func (h *AccountHandler) RevokeInvite(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	id := c.Param("inviteId")
	if err := h.auth.RevokeInvite(c.Request.Context(), id); err != nil {
		writeInviteError(c, err)
		return
	}
	h.record(c, p, "user.invite.revoke", id, "success", "invitation revoked")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// ResendInvite revokes a pending invitation and creates a fresh link for the
// same recipient, role and host grants, mailing it if system mail is configured.
func (h *AccountHandler) ResendInvite(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input struct {
		Language string `json:"language"`
		Days     int    `json:"days"`
	}
	_ = c.ShouldBindJSON(&input)
	ctx := c.Request.Context()
	id := c.Param("inviteId")
	items, err := h.auth.ListInvites(ctx)
	if err != nil {
		writeInviteError(c, err)
		return
	}
	var target *auth.Invite
	for i := range items {
		if items[i].ID == id {
			target = &items[i]
			break
		}
	}
	if target == nil || target.Status != "pending" {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "pending invitation not found"})
		return
	}
	if err := h.auth.RevokeInvite(ctx, id); err != nil {
		writeInviteError(c, err)
		return
	}
	days := input.Days
	if days <= 0 || days > 7 {
		days = 2
	}
	invite, token, err := h.auth.CreateInvite(ctx, p.ID, auth.InviteInput{
		Email:   target.Email,
		Role:    target.Role,
		Level:   target.Level,
		HostIDs: target.HostIDs,
		Days:    days,
	})
	if err != nil {
		writeInviteError(c, err)
		return
	}
	link := h.inviteLink(c, token)
	mailed, mailError := false, ""
	if h.Mail != nil && h.Mail.Configured(ctx) {
		if sendErr := h.Mail.Send(ctx, sysmail.Mail{To: invite.Email, Language: input.Language, Template: sysmail.TemplateInvite, Data: sysmail.Data{Username: p.Username, Role: invite.Role, Link: link, Expires: invite.ExpiresAt}}); sendErr != nil {
			mailError = sendErr.Error()
		} else {
			mailed = true
		}
	}
	h.record(c, p, "user.invite.resend", invite.ID, "success", "resent to "+sysmail.Mask(invite.Email))
	c.JSON(http.StatusOK, gin.H{"success": true, "invite": invite, "link": link, "mailed": mailed, "mailError": mailError})
}
