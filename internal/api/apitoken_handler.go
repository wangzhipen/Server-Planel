package api

import (
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/apitoken"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/secnotice"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
	"github.com/gin-gonic/gin"
)

// APITokenHandler lets every user issue and revoke their own API tokens;
// administrators see and can revoke everyone's.
type APITokenHandler struct {
	Tokens *apitoken.Service
	Audit  *audit.Service
	// Notices tells the owner a token was made (account plan A5).
	Notices *secnotice.Notifier
}

func RegisterAPITokenRoutes(group *gin.RouterGroup, handler *APITokenHandler) {
	group.GET(generated.GinPath("account.api.tokens"), handler.List)
	group.POST(generated.GinPath("account.api.token.create"), handler.Create)
	group.DELETE(generated.GinPath("account.api.token.delete"), handler.Delete)
}

func (h *APITokenHandler) principal(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if h == nil || h.Tokens == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "API tokens are unavailable"})
		return server.Principal{}, false
	}
	return principal, true
}

// viaToken: a token cannot be used to manage tokens (a leaked token must not
// be able to mint a longer-lived one).
func viaToken(c *gin.Context) bool {
	if p, ok := server.CurrentPrincipal(c); ok && p.AuthMethod == "apitoken" {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")), apitoken.Prefix)
}

func (h *APITokenHandler) List(c *gin.Context) {
	principal, ok := h.principal(c)
	if !ok {
		return
	}
	all := principal.Role == "admin" && c.Query("all") == "1"
	items, err := h.Tokens.List(c.Request.Context(), principal.ID, all)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tokens": items})
}

func (h *APITokenHandler) Create(c *gin.Context) {
	principal, ok := h.principal(c)
	if !ok {
		return
	}
	if viaToken(c) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "API tokens cannot be managed with an API token"})
		return
	}
	var input struct {
		Name     string   `json:"name"`
		ReadOnly bool     `json:"readOnly"`
		Days     int      `json:"days"`
		Hosts    []string `json:"hosts"`
		Modules  []string `json:"modules"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid token request"})
		return
	}
	token, secret, err := h.Tokens.Create(c.Request.Context(), principal.ID, principal.Username, input.Name, input.ReadOnly, input.Days, apitoken.Scope{Hosts: input.Hosts, Modules: input.Modules})
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "account.api_token.create", Target: input.Name, Outcome: outcome})
	switch {
	case errors.Is(err, apitoken.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
	default:
		h.Notices.Notify(c.Request.Context(), principal.ID, principal.Username, sysmail.EventAPITokenCreated, "", input.Name)
		c.JSON(http.StatusOK, gin.H{"success": true, "token": token, "secret": secret})
	}
}

func (h *APITokenHandler) Delete(c *gin.Context) {
	principal, ok := h.principal(c)
	if !ok {
		return
	}
	if viaToken(c) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "API tokens cannot be managed with an API token"})
		return
	}
	err := h.Tokens.Delete(c.Request.Context(), c.Param("tokenId"), principal.ID, principal.Role == "admin")
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "account.api_token.delete", Target: c.Param("tokenId"), Outcome: outcome})
	switch {
	case errors.Is(err, apitoken.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
	default:
		c.JSON(http.StatusOK, gin.H{"success": true})
	}
}
