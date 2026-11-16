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
