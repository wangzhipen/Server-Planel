package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/sso"
)

// Single sign-on settings (Settings → Security). Administrators only; the
// update and the connection test need a recent identity check (the LDAP
// test signs a person in, and a changed provider decides who gets in).

func registerSSORoutes(group *gin.RouterGroup, h *AccountHandler) {
	group.GET(generated.GinPath("settings.sso"), h.SSOSettings)
	group.PUT(generated.GinPath("settings.sso.update"), h.SaveSSOSettings)
	group.POST(generated.GinPath("settings.sso.test"), h.TestSSOSettings)
}

func writeSSOError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, sso.ErrInvalid):
		attachCause(c, err)
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, sso.ErrUnavailable):
		attachCause(c, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "single sign-on settings are unavailable (the credential key or the database is missing)"})
	default:
		writeAccountError(c, err)
	}
}

func (h *AccountHandler) ssoResponse(c *gin.Context, config sso.Config) {
	callback := ""
	if h.SSOCallbackURL != nil {
		callback = h.SSOCallbackURL(c.Request)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "supported": h.SSO != nil && h.auth.SSOSupported(), "config": config, "callbackUrl": callback})
}

func (h *AccountHandler) ssoReady(c *gin.Context) bool {
	if h.SSO == nil || !h.auth.SSOSupported() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "single sign-on needs the PostgreSQL database and the credential key"})
		return false
	}
	return true
}

func (h *AccountHandler) SSOSettings(c *gin.Context) {
	if _, ok := h.principal(c); !ok {
		return
	}
	if h.SSO == nil || !h.auth.SSOSupported() {
		config, _ := sso.Normalize(sso.Config{})
		h.ssoResponse(c, config)
		return
	}
	config, err := h.SSO.Config(c.Request.Context())
	if err != nil {
		writeSSOError(c, err)
		return
	}
	h.ssoResponse(c, config)
}

type ssoSettingsInput struct {
	Config sso.Config `json:"config"`
}

func (h *AccountHandler) SaveSSOSettings(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.ssoReady(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10)
	var input ssoSettingsInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid single sign-on settings"})
		return
	}
	before, _ := h.SSO.Config(c.Request.Context())
	config, err := h.SSO.Save(c.Request.Context(), input.Config)
	if err != nil {
		writeSSOError(c, err)
		return
	}
	h.record(c, p, "settings.sso.update", "sso", "success", ssoAuditSummary(before, config))
	h.ssoResponse(c, config)
}

// ssoAuditSummary says what an update changed, without secrets.
func ssoAuditSummary(before, after sso.Config) string {
	state := func(on bool) string {
		if on {
			return "on"
		}
		return "off"
	}
	parts := []string{"OIDC " + state(after.OIDC.Enabled), "LDAP " + state(after.LDAP.Enabled)}
	if after.OIDC.Issuer != "" {
		parts = append(parts, "issuer "+after.OIDC.Issuer)
	}
	if after.LDAP.URL != "" {
		parts = append(parts, "directory "+after.LDAP.URL)
	}
	if before.OIDC.Issuer != after.OIDC.Issuer || before.OIDC.ClientID != after.OIDC.ClientID {
		parts = append(parts, "OIDC provider changed")
	}
	if before.LDAP.URL != after.LDAP.URL || before.LDAP.BaseDN != after.LDAP.BaseDN || before.LDAP.BindDN != after.LDAP.BindDN {
		parts = append(parts, "directory changed")
	}
	if len(before.Mapping.GroupRoles) != len(after.Mapping.GroupRoles) || before.Mapping.DefaultRole != after.Mapping.DefaultRole || before.Mapping.AutoCreate != after.Mapping.AutoCreate || before.Mapping.SyncRole != after.Mapping.SyncRole || before.Mapping.LinkExisting != after.Mapping.LinkExisting {
		parts = append(parts, "account mapping changed")
	} else {
		for index := range after.Mapping.GroupRoles {
			if before.Mapping.GroupRoles[index] != after.Mapping.GroupRoles[index] {
				parts = append(parts, "account mapping changed")
				break
			}
		}
	}
	return "single sign-on saved: " + strings.Join(parts, ", ")
}

type ssoTestInput struct {
	// Kind is "oidc" (discovery) or "ldap" (connect, and sign in when a
	// user name and password are given).
	Kind     string     `json:"kind"`
	Config   sso.Config `json:"config"`
	Username string     `json:"username"`
	Password string     `json:"password"`
}

func (h *AccountHandler) TestSSOSettings(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.ssoReady(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10)
	var input ssoTestInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid test request"})
		return
	}
	var (
		result sso.TestResult
		err    error
	)
	switch input.Kind {
	case "oidc":
		result, err = h.SSO.TestOIDC(c.Request.Context(), input.Config)
	case "ldap":
		result, err = h.SSO.TestLDAP(c.Request.Context(), input.Config, input.Username, input.Password)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "kind must be oidc or ldap"})
		return
	}
	if err != nil {
		writeSSOError(c, err)
		return
	}
	outcome := "failed"
	if result.OK {
		outcome = "success"
	}
	target := input.Kind
	if input.Kind == "ldap" && strings.TrimSpace(input.Username) != "" {
		target = "ldap:" + strings.TrimSpace(input.Username)
	}
	h.record(c, p, "settings.sso.test", target, outcome, "single sign-on test: "+result.Message)
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}
