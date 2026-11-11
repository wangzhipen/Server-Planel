package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/paneltls"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// PanelHTTPSHandler shows and changes how the panel itself is served over
// HTTPS: certificate, browser redirect and the Agent transport policy.
type PanelHTTPSHandler struct {
	TLS        *paneltls.Manager
	Transports *paneltls.Transports
	Audit      *audit.Service
	// Issue gets a Let's Encrypt certificate for a domain through a DNS
	// account (sitessl.Service.IssueLocal); Notify sends a warning.
	Issue  func(ctx context.Context, domain, dnsAccount string) (string, string, error)
	Notify func(level, title, text string)

	acme acmeState
}

func RegisterPanelHTTPSRoutes(group *gin.RouterGroup, handler *PanelHTTPSHandler) {
	group.GET("/settings/https", handler.Get)
	group.PUT("/settings/https", handler.Save)
	group.POST("/settings/https/certificate", handler.SetCertificate)
	group.DELETE("/settings/https/certificate", handler.ClearCertificate)
	group.POST("/settings/https/acme", handler.RequestACME)
	group.DELETE("/settings/https/acme", handler.StopACME)
}

func (h *PanelHTTPSHandler) ready(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, false
	}
	if h == nil || h.TLS == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "面板 HTTPS 未启用（PANEL_HTTPS=off，由上游代理负责 TLS）。Panel HTTPS is disabled."})
		return server.Principal{}, false
	}
	return principal, true
}

func (h *PanelHTTPSHandler) state(c *gin.Context) gin.H {
	agents := map[string]string{}
	if h.Transports != nil {
		agents = h.Transports.Snapshot()
	}
	plain := 0
	for _, transport := range agents {
		if transport == "http" {
			plain++
		}
	}
	return gin.H{
		"url":          h.TLS.HTTPSURL(c.Request.Host),
		"port":         h.TLS.Port,
		"secure":       c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https",
		"certificate":  h.TLS.Info(),
		"needsPinning": h.TLS.NeedsPinning(h.TLS.HTTPSURL(c.Request.Host)),
		"settings":     h.TLS.Settings(),
		"agents":       agents,
		"plainAgents":  plain,
		"acme":         h.acmeView(),
	}
}

func (h *PanelHTTPSHandler) Get(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "https": h.state(c)})
}

func (h *PanelHTTPSHandler) Save(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		RedirectBrowsers *bool `json:"redirectBrowsers"`
		BlockAgentHTTP   *bool `json:"blockAgentHttp"`
		Force            bool  `json:"force"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	settings := h.TLS.Settings()
	if input.RedirectBrowsers != nil {
		settings.RedirectBrowsers = *input.RedirectBrowsers
	}
	if input.BlockAgentHTTP != nil {
		if *input.BlockAgentHTTP && !input.Force && h.Transports != nil {
			for _, transport := range h.Transports.Snapshot() {
				if transport == "http" {
					c.JSON(http.StatusConflict, gin.H{"success": false, "message": "还有 Agent 在使用明文 HTTP；现在禁止会让它们离线。请先升级这些 Agent（升级后会自动切换到 HTTPS），或确认后强制禁止。"})
					return
				}
			}
		}
		settings.BlockAgentHTTP = *input.BlockAgentHTTP
	}
	if err := h.TLS.SaveSettings(settings); err != nil {
		writeServiceError(c, err)
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.https.update", Target: "panel", Outcome: "success"})
	c.JSON(http.StatusOK, gin.H{"success": true, "https": h.state(c)})
}

func (h *PanelHTTPSHandler) SetCertificate(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Certificate string `json:"certificate"`
		PrivateKey  string `json:"privateKey"`
	}
	if c.ShouldBindJSON(&input) != nil || len(input.Certificate) > 64<<10 || len(input.PrivateKey) > 16<<10 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	if _, err := h.TLS.SetCustom(input.Certificate, input.PrivateKey); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, paneltls.ErrInvalid) {
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.https.certificate", Target: "panel", Outcome: "success"})
	c.JSON(http.StatusOK, gin.H{"success": true, "https": h.state(c)})
}

func (h *PanelHTTPSHandler) ClearCertificate(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	if _, err := h.TLS.ClearCustom(); err != nil {
		writeServiceError(c, err)
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.https.certificate.clear", Target: "panel", Outcome: "success"})
	c.JSON(http.StatusOK, gin.H{"success": true, "https": h.state(c)})
}
