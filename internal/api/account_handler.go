package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hostmeta"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/secnotice"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/sso"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
	"github.com/gin-gonic/gin"
)

// AccountHandler serves self-service account routes, the extended user
// administration, host groups/tags and the security policy.
type AccountHandler struct {
	auth          *auth.Service
	meta          *hostmeta.Service
	hosts         *hosts.AccessResolver
	settings      *settings.Service
	audit         *audit.Service
	clientAddress func(*http.Request) string
	sessionToken  func(*http.Request) string
	// sealSettings and openSettings protect synced client settings (C9).
	sealSettings, openSettings func(string) (string, error)
	// Mail sends system mail; BaseURL is the panel address its links use;
	// MailChannels lists the channels it may go out through.
	Mail         *sysmail.Mailer
	BaseURL      func(*http.Request) string
	MailChannels MailChannelLister
	// Notices mails owners about security events on their accounts.
	Notices *secnotice.Notifier
	// SSO is the single sign-on configuration; SSOCallbackURL is the
	// redirect URI administrators register at the OIDC provider.
	SSO            *sso.Service
	SSOCallbackURL func(*http.Request) string
}

func NewAccountHandler(authService *auth.Service, meta *hostmeta.Service, access *hosts.AccessResolver, settingsService *settings.Service, auditService *audit.Service, clientAddress func(*http.Request) string, sessionToken func(*http.Request) string) *AccountHandler {
	return &AccountHandler{auth: authService, meta: meta, hosts: access, settings: settingsService, audit: auditService, clientAddress: clientAddress, sessionToken: sessionToken}
}

func RegisterAccountRoutes(group *gin.RouterGroup, h *AccountHandler) {
	group.GET(generated.GinPath("account.profile"), h.Profile)
	group.PUT(generated.GinPath("account.update"), h.UpdateProfile)
	group.PUT(generated.GinPath("account.password"), h.ChangePassword)
	group.POST(generated.GinPath("account.mfa.setup"), h.MFASetup)
	group.POST(generated.GinPath("account.mfa.enable"), h.MFAEnable)
	group.POST(generated.GinPath("account.mfa.recovery"), h.MFARecoveryCodes)
	group.POST(generated.GinPath("account.mfa.disable"), h.MFADisable)
	group.POST(generated.GinPath("account.reauth"), h.Reauth)
	group.GET(generated.GinPath("account.sessions"), h.OwnSessions)
	group.DELETE(generated.GinPath("account.sessions.revoke"), h.RevokeOwnSessions)
	group.DELETE(generated.GinPath("account.session.revoke"), h.RevokeOwnSession)
	group.GET("/account/logins", h.OwnLogins)
	group.GET(generated.GinPath("account.client-settings"), h.ClientSettings)
	group.PUT(generated.GinPath("account.client-settings.save"), h.SaveClientSettings)
	group.DELETE(generated.GinPath("account.client-settings.delete"), h.DeleteClientSettings)
	group.POST(generated.GinPath("users.batch"), h.Batch)
	group.PUT(generated.GinPath("users.profile"), h.AdminProfile)
	group.POST(generated.GinPath("users.unlock"), h.Unlock)
	group.POST(generated.GinPath("users.mfa.reset"), h.ResetMFA)
	group.GET(generated.GinPath("users.sessions"), h.UserSessions)
	group.DELETE(generated.GinPath("users.sessions.revoke"), h.RevokeUserSessions)
	group.DELETE(generated.GinPath("users.session.revoke"), h.RevokeUserSession)
	group.GET(generated.GinPath("users.logins"), h.Logins)
	group.GET(generated.GinPath("users.groups"), h.UserGroups)
	group.PUT(generated.GinPath("users.groups.set"), h.SetUserGroups)
	group.POST("/users/:userId/clone-access", h.CloneUserAccess)
	group.GET(generated.GinPath("hostgroups.list"), h.HostGroups)
	group.POST(generated.GinPath("hostgroups.create"), h.CreateGroup)
	group.PUT(generated.GinPath("hostgroups.update"), h.UpdateGroup)
	group.DELETE(generated.GinPath("hostgroups.delete"), h.DeleteGroup)
	group.POST(generated.GinPath("hosttags.create"), h.CreateTag)
	group.PUT(generated.GinPath("hosttags.update"), h.UpdateTag)
	group.DELETE(generated.GinPath("hosttags.delete"), h.DeleteTag)
	group.PUT(generated.GinPath("hostmeta.set"), h.SetHostMeta)
	group.GET(generated.GinPath("settings.security"), h.Security)
	group.PUT(generated.GinPath("settings.security.update"), h.SaveSecurity)
	registerSSORoutes(group, h)
	registerMailRoutes(group, h)
	registerGuideRoutes(group, h)
	registerInviteRoutes(group, h)
	registerPasskeyRoutes(group, h)
}

func (h *AccountHandler) principal(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if h == nil || h.auth == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "account service unavailable"})
		return server.Principal{}, false
	}
	return principal, true
}

func (h *AccountHandler) record(c *gin.Context, p server.Principal, action, target, outcome, message string) {
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: p.ID, Username: p.Username, Role: p.Role, Action: action, Target: target, Outcome: outcome, Message: message})
}

func (h *AccountHandler) token(c *gin.Context) string {
	if h.sessionToken == nil {
		return ""
	}
	return h.sessionToken(c.Request)
}

func writeAccountError(c *gin.Context, err error) {
	attachCause(c, err)
	status := http.StatusInternalServerError
	message := "account operation failed"
	switch {
	case errors.Is(err, auth.ErrWeakPassword), errors.Is(err, auth.ErrInvalidUserInput), errors.Is(err, hostmeta.ErrInvalid), errors.Is(err, settings.ErrInvalid):
		status, message = http.StatusBadRequest, err.Error()
	case errors.Is(err, auth.ErrPasswordMismatch):
		status, message = http.StatusBadRequest, "current password is incorrect"
	case errors.Is(err, auth.ErrInvalidCode):
		status, message = http.StatusBadRequest, "invalid one-time code"
	case errors.Is(err, auth.ErrUserNotFound), errors.Is(err, hostmeta.ErrMissing):
		status, message = http.StatusNotFound, "not found"
	case errors.Is(err, auth.ErrLastAdmin), errors.Is(err, auth.ErrExternalAccount):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, auth.ErrDirectoryUnavailable):
		status, message = http.StatusServiceUnavailable, "the directory service (LDAP) is unavailable"
	case errors.Is(err, auth.ErrUnavailable), errors.Is(err, settings.ErrUnavailable):
		status, message = http.StatusServiceUnavailable, "account service unavailable"
	case errors.Is(err, hosts.ErrDenied):
		status, message = http.StatusForbidden, "host access denied"
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}

func (h *AccountHandler) profileResponse(c *gin.Context, userID string) {
	profile, err := h.auth.Profile(c.Request.Context(), userID)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	policy := h.auth.Policy(c.Request.Context())
	body := gin.H{}
	for key, value := range profileJSON(profile) {
		body[key] = value
	}
	if state, err := h.auth.EmailState(c.Request.Context(), userID); err == nil {
		body["emailVerified"] = state.Email != "" && !state.VerifiedAt.IsZero()
		if state.Pending != "" && state.PendingExpires.After(time.Now()) {
			body["pendingEmail"], body["pendingEmailExpiresAt"] = state.Pending, state.PendingExpires.UTC().Format(time.RFC3339)
		}
	}
	body["systemMail"] = h.Mail.Configured(c.Request.Context())
	if profile.MFAEnabled {
		if left, err := h.auth.RecoveryCodesLeft(c.Request.Context(), userID); err == nil {
			body["recoveryCodesLeft"] = left
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "profile": body, "policy": gin.H{"passwordMinLength": policy.PasswordMinLength, "passwordRequireMixed": policy.PasswordRequireMixed, "passwordExpiryDays": policy.PasswordExpiryDays, "requireMfaForAdmins": policy.RequireMFAForAdmins}})
}

func (h *AccountHandler) Profile(c *gin.Context) {
	if p, ok := h.principal(c); ok {
		h.profileResponse(c, p.ID)
	}
}

type profileInput struct {
	DisplayName        *string `json:"displayName"`
	Email              *string `json:"email"`
	Note               *string `json:"note"`
	ExpiresAt          *string `json:"expiresAt"`
	MustChangePassword *bool   `json:"mustChangePassword"`
}

func (h *AccountHandler) UpdateProfile(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input profileInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid profile request"})
		return
	}
	if input.Email != nil {
		// A new address takes effect only through its verification link
		// (RequestEmailChange); the same address is simply left alone.
		current, err := h.auth.Profile(c.Request.Context(), p.ID)
		if err != nil {
			writeAccountError(c, err)
			return
		}
		if !strings.EqualFold(strings.TrimSpace(*input.Email), current.Email) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": msgEmailNeedsVerify})
			return
		}
		input.Email = nil
	}
	if err := h.auth.UpdateProfile(c.Request.Context(), p.ID, auth.UserProfileUpdate{DisplayName: input.DisplayName}); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "account.profile.update", p.ID, "success", "profile updated")
	h.profileResponse(c, p.ID)
}

func (h *AccountHandler) ChangePassword(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8AccountPassword
	if err := c.ShouldBindJSON(&input); err != nil || input.NewPassword == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid password request"})
		return
	}
	if err := h.auth.ChangeOwnPassword(c.Request.Context(), p.ID, h.token(c), input.CurrentPassword, input.NewPassword); err != nil {
		h.record(c, p, "account.password.change", p.ID, "failed", "password change rejected")
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "account.password.change", p.ID, "success", "password changed; other sessions signed out")
	h.Notices.Notify(c.Request.Context(), p.ID, p.Username, sysmail.EventPasswordChanged, h.address(c), "")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AccountHandler) MFASetup(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8MFADisable
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid password"})
		return
	}
	// A single sign-on account has no password: the recent sign-in or
	// identity check of this session stands in for it.
	if h.ssoNeedsReauth(c, p.ID) {
		return
	}
	secret, url, err := h.auth.BeginMFASetupForSession(c.Request.Context(), p.ID, h.token(c), input.Password)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "secret": secret, "otpauthUrl": url})
}

func (h *AccountHandler) MFAEnable(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8MFACode
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid code"})
		return
	}
	codes, err := h.auth.EnableMFA(c.Request.Context(), p.ID, input.Code)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "account.mfa.enable", p.ID, "success", "two-factor authentication enabled")
	if codes == nil {
		codes = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "recoveryCodes": codes})
}

// MFARecoveryCodes makes a new set of recovery codes; the old ones stop
// working. The gateway asks for a recent identity check first.
func (h *AccountHandler) MFARecoveryCodes(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	codes, err := h.auth.RegenerateRecoveryCodes(c.Request.Context(), p.ID)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "account.mfa.recovery", p.ID, "success", "new recovery codes made; the old ones no longer work")
	c.JSON(http.StatusOK, gin.H{"success": true, "recoveryCodes": codes})
}

// Reauth confirms the session owner before a sensitive action (the gateway
// answers those with REAUTH_REQUIRED). A wrong answer is 400, never 401,
// so the page does not leave for the sign-in page; after five the session
// ends and the answer is 401.
func (h *AccountHandler) Reauth(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8AccountReauth
	if err := c.ShouldBindJSON(&input); err != nil || input.Password == "" && h.auth.AuthSource(c.Request.Context(), p.ID) != auth.ProviderOIDC {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "password required"})
		return
	}
	token := h.token(c)
	if token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "identity checks are for browser sessions"})
		return
	}
	err := h.auth.Reauthenticate(c.Request.Context(), p.ID, token, input.Password, input.Code)
	switch {
	case err == nil:
		h.record(c, p, "account.reauth", p.ID, "success", "identity confirmed")
		c.JSON(http.StatusOK, gin.H{"success": true})
	case errors.Is(err, auth.ErrReauthLimit):
		h.record(c, p, "account.reauth", p.ID, "failed", "too many failed identity checks; session ended")
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, auth.ErrUnauthorized):
		h.record(c, p, "account.reauth", p.ID, "failed", "wrong password")
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "current password is incorrect"})
	case errors.Is(err, auth.ErrSSOReauth):
		// No password and no panel two-factor: the page sends the browser
		// to the identity provider (/login/sso/oidc?reauth=1).
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "SSO_REAUTH", "message": err.Error()})
	default:
		h.record(c, p, "account.reauth", p.ID, "failed", "identity check failed")
		writeAccountError(c, err)
	}
}

func (h *AccountHandler) MFADisable(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8MFADisable
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "password required"})
		return
	}
	if h.auth.Policy(c.Request.Context()).RequireMFAForAdmins && p.Role == auth.RoleAdmin {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "the security policy requires two-factor authentication for administrators"})
		return
	}
	if h.ssoNeedsReauth(c, p.ID) {
		return
	}
	if err := h.auth.DisableMFAForSession(c.Request.Context(), p.ID, h.token(c), input.Password); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "account.mfa.disable", p.ID, "success", "two-factor authentication disabled")
	h.Notices.Notify(c.Request.Context(), p.ID, p.Username, sysmail.EventMFADisabled, h.address(c), "")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AccountHandler) OwnSessions(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	items, err := h.auth.Sessions(c.Request.Context(), p.ID, h.token(c))
	if err != nil {
		writeAccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "sessions": items})
}

func (h *AccountHandler) RevokeOwnSessions(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	n, err := h.auth.RevokeSession(c.Request.Context(), p.ID, "", h.token(c))
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "account.sessions.revoke", p.ID, "success", "signed out other sessions")
	c.JSON(http.StatusOK, gin.H{"success": true, "revoked": n})
}

func (h *AccountHandler) RevokeOwnSession(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	n, err := h.auth.RevokeSession(c.Request.Context(), p.ID, c.Param("sessionId"), "")
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "account.session.revoke", p.ID, "success", "signed out one session")
	c.JSON(http.StatusOK, gin.H{"success": true, "revoked": n})
}

func (h *AccountHandler) Batch(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8UserBatch
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid batch request"})
		return
	}
	results, err := h.auth.BatchUsers(c.Request.Context(), p.ID, input.Action, input.UserIds)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	for _, result := range results {
		outcome := "success"
		if !result.Success {
			outcome = "failed"
		}
		h.record(c, p, "user.batch."+input.Action, result.ID, outcome, result.Message)
		if result.Success && input.Action == "disable" {
			h.Notices.Notify(c.Request.Context(), result.ID, "", sysmail.EventAccountDisabled, "", p.Username)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

func (h *AccountHandler) AdminProfile(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input profileInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid profile request"})
		return
	}
	userID := c.Param("userId")
	if err := h.auth.UpdateProfile(c.Request.Context(), userID, auth.UserProfileUpdate{DisplayName: input.DisplayName, Email: input.Email, Note: input.Note, ExpiresAt: input.ExpiresAt, MustChangePassword: input.MustChangePassword}); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "user.profile.update", userID, "success", "profile updated")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AccountHandler) Unlock(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	if err := h.auth.Unlock(c.Request.Context(), c.Param("userId")); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "user.unlock", c.Param("userId"), "success", "lockout cleared")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AccountHandler) ResetMFA(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	if err := h.auth.ResetMFA(c.Request.Context(), c.Param("userId")); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "user.mfa.reset", c.Param("userId"), "success", "two-factor authentication reset")
	h.Notices.Notify(c.Request.Context(), c.Param("userId"), "", sysmail.EventMFAReset, "", p.Username)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AccountHandler) UserSessions(c *gin.Context) {
	if _, ok := h.principal(c); !ok {
		return
	}
	items, err := h.auth.Sessions(c.Request.Context(), c.Param("userId"), h.token(c))
	if err != nil {
		writeAccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "sessions": items})
}

func (h *AccountHandler) RevokeUserSessions(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	keep := ""
	if c.Param("userId") == p.ID {
		keep = h.token(c)
	}
	n, err := h.auth.RevokeSession(c.Request.Context(), c.Param("userId"), "", keep)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "user.sessions.revoke", c.Param("userId"), "success", "signed out all sessions")
	c.JSON(http.StatusOK, gin.H{"success": true, "revoked": n})
}

func (h *AccountHandler) RevokeUserSession(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	n, err := h.auth.RevokeSession(c.Request.Context(), c.Param("userId"), c.Param("sessionId"), "")
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "user.session.revoke", c.Param("userId"), "success", "signed out one session")
	c.JSON(http.StatusOK, gin.H{"success": true, "revoked": n})
}

func (h *AccountHandler) Logins(c *gin.Context) {
	if _, ok := h.principal(c); !ok {
		return
	}
	events, err := h.auth.LoginHistory(c.Request.Context(), c.Param("userId"), 50)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "events": events})
}

func (h *AccountHandler) OwnLogins(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	events, err := h.auth.LoginHistory(c.Request.Context(), p.ID, 50)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "events": events})
}

func (h *AccountHandler) CloneUserAccess(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input struct {
		SourceUserID string `json:"sourceUserId"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.SourceUserID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "sourceUserId is required"})
		return
	}
	targetID := c.Param("userId")
	sourceID := strings.TrimSpace(input.SourceUserID)
	if targetID == sourceID {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "cannot clone access from the same user"})
		return
	}
	ctx := c.Request.Context()
	hostGrants, err := h.auth.HostGrants(ctx, sourceID)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	groupGrants, err := h.auth.GroupGrants(ctx, sourceID)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	copiedHosts := 0
	for _, g := range hostGrants {
		if g.Expired {
			continue
		}
		if _, err := h.auth.SetHostGrant(ctx, targetID, g.HostID, g.Level, g.ExpiresAt); err != nil {
			writeAccountError(c, err)
			return
		}
		copiedHosts++
	}
	activeGroups := make([]auth.GroupGrant, 0, len(groupGrants))
	for _, g := range groupGrants {
		if !g.Expired {
			activeGroups = append(activeGroups, g)
		}
	}
	if err := h.auth.SetGroupGrants(ctx, targetID, activeGroups); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "user.access.clone", targetID, "success", "cloned from "+sourceID)
	c.JSON(http.StatusOK, gin.H{"success": true, "copiedHosts": copiedHosts, "copiedGroups": len(activeGroups)})
}

func (h *AccountHandler) UserGroups(c *gin.Context) {
	if _, ok := h.principal(c); !ok {
		return
	}
	grants, err := h.auth.GroupGrants(c.Request.Context(), c.Param("userId"))
	if err != nil {
		writeAccountError(c, err)
		return
	}
	ids := make([]string, 0, len(grants))
	for _, grant := range grants {
		ids = append(ids, grant.GroupID)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "groupIds": ids, "grants": grants})
}

func (h *AccountHandler) SetUserGroups(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input generated.V8UserGroupsInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host group request"})
		return
	}
	// grants carry a level and expiry per group; plain groupIds (older
	// clients) are granted at "operate".
	grants := []auth.GroupGrant{}
	summary := []string{}
	if input.Grants != nil {
		for _, raw := range input.Grants {
			grant := auth.GroupGrant{}
			grant.GroupID, _ = raw["groupId"].(string)
			grant.Level, _ = raw["level"].(string)
			grant.ExpiresAt, _ = raw["expiresAt"].(string)
			grants = append(grants, grant)
			summary = append(summary, grant.GroupID+"="+grant.Level)
		}
	} else {
		for _, id := range input.GroupIds {
			grants = append(grants, auth.GroupGrant{GroupID: id, Level: "operate"})
			summary = append(summary, id)
		}
	}
	if err := h.auth.SetGroupGrants(c.Request.Context(), c.Param("userId"), grants); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "user.hostgroups.set", c.Param("userId"), "success", strings.Join(summary, ","))
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AccountHandler) metaReady(c *gin.Context) bool {
	if h.meta == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host groups unavailable"})
		return false
	}
	return true
}

func (h *AccountHandler) HostGroups(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.metaReady(c) {
		return
	}
	ctx := c.Request.Context()
	groups, err := h.meta.Groups(ctx)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	tags, err := h.meta.Tags(ctx)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	bindings := []hostmeta.Metadata{}
	if h.hosts != nil {
		visible, err := h.hosts.ManagedHosts(hosts.User{ID: p.ID, Role: p.Role})
		if err != nil {
			writeAccountError(c, err)
			return
		}
		for _, host := range visible {
			meta, err := h.meta.Get(ctx, host.ID)
			if err == nil && (meta.Group != nil || len(meta.Tags) > 0) {
				bindings = append(bindings, meta)
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "groups": groups, "tags": tags, "hosts": bindings})
}

func (h *AccountHandler) CreateGroup(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.metaReady(c) {
		return
	}
	var input generated.V8HostGroupInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host group"})
		return
	}
	group, err := h.meta.CreateGroup(c.Request.Context(), strings.TrimSpace(input.Name), strings.TrimSpace(input.Description))
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "hostgroup.create", group.ID, "success", group.Name)
	c.JSON(http.StatusCreated, gin.H{"success": true, "group": group})
}

func (h *AccountHandler) UpdateGroup(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.metaReady(c) {
		return
	}
	var input generated.V8HostGroupInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host group"})
		return
	}
	group, err := h.meta.UpdateGroup(c.Request.Context(), c.Param("groupId"), strings.TrimSpace(input.Name), strings.TrimSpace(input.Description))
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "hostgroup.update", group.ID, "success", group.Name)
	c.JSON(http.StatusOK, gin.H{"success": true, "group": group})
}

func (h *AccountHandler) DeleteGroup(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.metaReady(c) {
		return
	}
	if err := h.meta.DeleteGroup(c.Request.Context(), c.Param("groupId")); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "hostgroup.delete", c.Param("groupId"), "success", "host group deleted")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AccountHandler) CreateTag(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.metaReady(c) {
		return
	}
	var input generated.V8HostTagInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid tag"})
		return
	}
	tag, err := h.meta.CreateTag(c.Request.Context(), strings.TrimSpace(input.Name), strings.TrimSpace(input.Color))
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "hosttag.create", tag.ID, "success", tag.Name)
	c.JSON(http.StatusCreated, gin.H{"success": true, "tag": tag})
}

func (h *AccountHandler) UpdateTag(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.metaReady(c) {
		return
	}
	var input generated.V8HostTagInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid tag"})
		return
	}
	tag, err := h.meta.UpdateTag(c.Request.Context(), c.Param("tagId"), strings.TrimSpace(input.Name), strings.TrimSpace(input.Color))
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "hosttag.update", tag.ID, "success", tag.Name)
	c.JSON(http.StatusOK, gin.H{"success": true, "tag": tag})
}

func (h *AccountHandler) DeleteTag(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.metaReady(c) {
		return
	}
	if err := h.meta.DeleteTag(c.Request.Context(), c.Param("tagId")); err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "hosttag.delete", c.Param("tagId"), "success", "tag deleted")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *AccountHandler) SetHostMeta(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.metaReady(c) {
		return
	}
	hostID := c.Param("hostId")
	if h.hosts != nil {
		if _, err := h.hosts.ManagedHost(hosts.User{ID: p.ID, Role: p.Role}, hostID); err != nil {
			writeAccountError(c, hosts.ErrDenied)
			return
		}
	}
	var input generated.V8HostMetaInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid host metadata"})
		return
	}
	if input.TagIds == nil {
		input.TagIds = []string{}
	}
	meta, err := h.meta.Set(c.Request.Context(), hostID, input.GroupId, input.TagIds)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.record(c, p, "host.meta.update", hostID, "success", "group/tags updated")
	c.JSON(http.StatusOK, gin.H{"success": true, "meta": meta})
}

func (h *AccountHandler) securityResponse(c *gin.Context, policy auth.Policy) {
	address := ""
	if h.clientAddress != nil {
		address = h.clientAddress(c.Request)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "policy": policy, "clientAddress": address})
}

func (h *AccountHandler) Security(c *gin.Context) {
	if _, ok := h.principal(c); !ok {
		return
	}
	if h.settings == nil {
		writeAccountError(c, settings.ErrUnavailable)
		return
	}
	policy, err := h.settings.SecurityPolicy(c.Request.Context())
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.securityResponse(c, policy)
}

type securityInput struct {
	Policy auth.Policy `json:"policy"`
}

func (h *AccountHandler) SaveSecurity(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	if h.settings == nil {
		writeAccountError(c, settings.ErrUnavailable)
		return
	}
	var input securityInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid security policy"})
		return
	}
	if err := auth.ValidateNetworks(input.Policy.AllowedNetworks); err != nil {
		writeAccountError(c, err)
		return
	}
	// Refuse an allowlist that would lock out the administrator saving it.
	normalized := input.Policy.Normalize()
	if h.clientAddress != nil && !normalized.AddressAllowed(h.clientAddress(c.Request)) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "the allowlist does not include your current address; add it first"})
		return
	}
	policy, err := h.settings.SaveSecurityPolicy(c.Request.Context(), input.Policy)
	if err != nil {
		writeAccountError(c, err)
		return
	}
	h.auth.InvalidatePolicy()
	h.record(c, p, "settings.security.update", "security", "success", "security policy saved")
	h.securityResponse(c, policy)
}

// address is the client address of a request, for security notices.
func (h *AccountHandler) address(c *gin.Context) string {
	if h.clientAddress == nil {
		return ""
	}
	return h.clientAddress(c.Request)
}

// ssoNeedsReauth answers REAUTH_REQUIRED for a single sign-on account whose
// session has not confirmed its owner lately: it has no password to type
// in, so the page asks for the identity check (code, or a new sign-in at
// the provider) and sends the request again.
func (h *AccountHandler) ssoNeedsReauth(c *gin.Context, userID string) bool {
	if h.auth.AuthSource(c.Request.Context(), userID) != auth.ProviderOIDC || h.auth.RecentlyVerified(h.token(c)) {
		return false
	}
	c.JSON(http.StatusForbidden, gin.H{"success": false, "code": "REAUTH_REQUIRED", "message": "confirm your identity first"})
	return true
}
