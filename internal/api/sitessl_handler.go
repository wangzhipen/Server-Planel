package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/dnsprovider"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/sitessl"
	"github.com/gin-gonic/gin"
)

// SiteSSLHandler serves website HTTPS certificates. Every route is admin-only.
type SiteSSLHandler struct {
	service *sitessl.Service
	audit   *audit.Service
}

func NewSiteSSLHandler(service *sitessl.Service, auditService *audit.Service) *SiteSSLHandler {
	return &SiteSSLHandler{service: service, audit: auditService}
}

func RegisterSiteSSLRoutes(group *gin.RouterGroup, handler *SiteSSLHandler) {
	group.GET(generated.GinPath("siteSsl.certs"), handler.Certs)
	group.POST(generated.GinPath("siteSsl.inspect"), handler.Inspect)
	group.POST(generated.GinPath("siteSsl.request"), handler.Request)
	group.POST(generated.GinPath("siteSsl.upload"), handler.Upload)
	group.POST(generated.GinPath("siteSsl.options"), handler.Options)
	group.POST(generated.GinPath("siteSsl.renew"), handler.Renew)
	group.POST(generated.GinPath("siteSsl.remove"), handler.Remove)
	group.POST(generated.GinPath("siteSsl.settings"), handler.Settings)
	group.POST(generated.GinPath("siteSsl.settingsSave"), handler.SaveSettings)
	group.POST(generated.GinPath("siteSsl.upstreamCheck"), handler.CheckUpstreams)
	group.POST(generated.GinPath("siteSsl.wafReport"), handler.WafReport)
	group.GET(generated.GinPath("siteSsl.dnsAccounts"), handler.DNSAccounts)
	group.POST(generated.GinPath("siteSsl.dnsAccountAdd"), handler.AddDNSAccount)
	group.DELETE(generated.GinPath("siteSsl.dnsAccountRemove"), handler.RemoveDNSAccount)
	group.GET(generated.GinPath("siteSsl.dnsZones"), handler.DNSZones)
	group.POST(generated.GinPath("siteSsl.copy"), handler.Copy)
}

func (h *SiteSSLHandler) ready(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, false
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "site certificates are unavailable"})
		return server.Principal{}, false
	}
	return principal, true
}

func writeSiteSSLError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, sitessl.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "证书记录不存在"})
	case errors.Is(err, sitessl.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这个网站正在处理证书，请稍候"})
	case errors.Is(err, sitessl.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, sitessl.ErrUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "网站证书功能暂不可用"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	}
}

func (h *SiteSSLHandler) record(c *gin.Context, principal server.Principal, action, hostID, target string) {
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, HostID: hostID, Target: target, Outcome: "success"})
}

func (h *SiteSSLHandler) Certs(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	certs, err := h.service.List(c.Request.Context(), c.Query("hostId"))
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "certs": certs})
}

func (h *SiteSSLHandler) Inspect(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	var input struct {
		HostID string `json:"hostId"`
		Domain string `json:"domain"`
	}
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	site, err := h.service.Inspect(c.Request.Context(), input.HostID, input.Domain)
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	response := gin.H{"success": true, "site": site}
	if certs, err := h.service.List(c.Request.Context(), input.HostID); err == nil {
		for _, cert := range certs {
			if cert.Domain == input.Domain {
				response["cert"] = cert
			}
		}
	}
	c.JSON(http.StatusOK, response)
}

type siteSSLOptionsInput struct {
	ForceHTTPS bool   `json:"forceHttps"`
	HSTS       bool   `json:"hsts"`
	AutoRenew  bool   `json:"autoRenew"`
	DNSAccount string `json:"dnsAccount"`
	Wildcard   bool   `json:"wildcard"`
}

func (o siteSSLOptionsInput) options() sitessl.Options {
	return sitessl.Options{ForceHTTPS: o.ForceHTTPS, HSTS: o.HSTS, AutoRenew: o.AutoRenew, DNSAccount: o.DNSAccount, Wildcard: o.Wildcard}
}

func (h *SiteSSLHandler) DNSAccounts(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	accounts, err := h.service.DNSAccounts(c.Request.Context())
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "accounts": accounts})
}

func (h *SiteSSLHandler) AddDNSAccount(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Name   string `json:"name"`
		Kind   string `json:"kind"`
		ID     string `json:"id"`
		Secret string `json:"secret"`
		Token  string `json:"token"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	account, zones, err := h.service.AddDNSAccount(c.Request.Context(), input.Name, dnsprovider.Credentials{Kind: input.Kind, ID: input.ID, Secret: input.Secret, Token: input.Token})
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	h.record(c, principal, "website.ssl.dnsAccount.add", "", account.Name+" ("+account.Kind+")")
	c.JSON(http.StatusOK, gin.H{"success": true, "account": account, "zones": zones})
}

func (h *SiteSSLHandler) RemoveDNSAccount(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	if err := h.service.RemoveDNSAccount(c.Request.Context(), c.Param("accountId")); err != nil {
		writeSiteSSLError(c, err)
		return
	}
	h.record(c, principal, "website.ssl.dnsAccount.remove", "", c.Param("accountId"))
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *SiteSSLHandler) DNSZones(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	zones, err := h.service.DNSZones(c.Request.Context(), c.Param("accountId"))
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "zones": zones})
}

func (h *SiteSSLHandler) Copy(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		ID      string           `json:"id"`
		Targets []sitessl.Target `json:"targets"`
	}
	if c.ShouldBindJSON(&input) != nil || input.ID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	results, err := h.service.Copy(c.Request.Context(), input.ID, input.Targets)
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	for _, result := range results {
		if result.Error == "" {
			h.record(c, principal, "website.ssl.copy", result.HostID, input.ID+" -> "+result.Domain)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

func (h *SiteSSLHandler) Request(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		HostID string `json:"hostId"`
		Domain string `json:"domain"`
		siteSSLOptionsInput
	}
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	cert, err := h.service.Request(c.Request.Context(), input.HostID, input.Domain, input.options())
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	h.record(c, principal, "website.ssl.request", input.HostID, cert.Domain)
	c.JSON(http.StatusOK, gin.H{"success": true, "cert": cert})
}

func (h *SiteSSLHandler) Upload(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		HostID string `json:"hostId"`
		Domain string `json:"domain"`
		Cert   string `json:"cert"`
		Key    string `json:"key"`
		siteSSLOptionsInput
	}
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	cert, err := h.service.Upload(c.Request.Context(), input.HostID, input.Domain, input.Cert, input.Key, input.options())
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	h.record(c, principal, "website.ssl.upload", input.HostID, cert.Domain)
	c.JSON(http.StatusOK, gin.H{"success": true, "cert": cert})
}

func (h *SiteSSLHandler) Options(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		ID string `json:"id"`
		siteSSLOptionsInput
	}
	if c.ShouldBindJSON(&input) != nil || input.ID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	cert, err := h.service.SetOptions(c.Request.Context(), input.ID, input.options())
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	h.record(c, principal, "website.ssl.options", cert.HostID, cert.Domain)
	c.JSON(http.StatusOK, gin.H{"success": true, "cert": cert})
}

func (h *SiteSSLHandler) Renew(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		ID string `json:"id"`
	}
	if c.ShouldBindJSON(&input) != nil || input.ID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	cert, err := h.service.Renew(c.Request.Context(), input.ID)
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	h.record(c, principal, "website.ssl.renew", cert.HostID, cert.Domain)
	c.JSON(http.StatusOK, gin.H{"success": true, "cert": cert})
}

func (h *SiteSSLHandler) Remove(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		ID string `json:"id"`
	}
	if c.ShouldBindJSON(&input) != nil || input.ID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	// Read first so the audit names the host and domain, which the
	// certificate's change history searches by.
	hostID, target := "", input.ID
	if cert, err := h.service.Store.Get(c.Request.Context(), input.ID); err == nil {
		hostID, target = cert.HostID, cert.Domain
	}
	if err := h.service.Remove(c.Request.Context(), input.ID); err != nil {
		writeSiteSSLError(c, err)
		return
	}
	h.record(c, principal, "website.ssl.remove", hostID, target)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *SiteSSLHandler) Settings(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	var input struct {
		HostID string `json:"hostId"`
		Domain string `json:"domain"`
	}
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	settings, err := h.service.SiteSettings(c.Request.Context(), input.HostID, input.Domain)
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": settings})
}

// WafReport sums up what the site's filters and rate limit hit lately.
func (h *SiteSSLHandler) WafReport(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	var input struct {
		HostID string `json:"hostId"`
		Domain string `json:"domain"`
	}
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	report, err := h.service.SiteWafReport(c.Request.Context(), input.HostID, input.Domain)
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

// CheckUpstreams asks each backend of a balanced site whether it answers.
func (h *SiteSSLHandler) CheckUpstreams(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	var input struct {
		HostID string `json:"hostId"`
		Domain string `json:"domain"`
	}
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	items, err := h.service.CheckUpstreams(c.Request.Context(), input.HostID, input.Domain)
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items})
}

func (h *SiteSSLHandler) SaveSettings(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		HostID   string                 `json:"hostId"`
		Domain   string                 `json:"domain"`
		Aliases  []string               `json:"aliases"`
		Redirect *sitessl.Redirect      `json:"redirect"`
		Allow    []string               `json:"allow"`
		Deny     []string               `json:"deny"`
		Auth     []sitessl.AuthUser     `json:"auth"`
		Waf      []string               `json:"waf"`
		WafMode  string                 `json:"wafMode"`
		CC       *sitessl.CCLimit       `json:"cc"`
		Upstream *sitessl.Upstream      `json:"upstream"`
		Rewrite  *sitessl.Rewrite       `json:"rewrite"`
		Paths    []sitessl.PathRedirect `json:"paths"`
		Tuning   *sitessl.Tuning        `json:"tuning"`
		PHP      string                 `json:"php"`
	}
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	settings, err := h.service.SaveSiteSettings(c.Request.Context(), input.HostID, input.Domain, sitessl.Settings{Aliases: input.Aliases, Redirect: input.Redirect, Allow: input.Allow, Deny: input.Deny, Waf: input.Waf, WafMode: input.WafMode, CC: input.CC, Upstream: input.Upstream, Rewrite: input.Rewrite, Paths: input.Paths, Tuning: input.Tuning, PHP: input.PHP}, input.Auth)
	if err != nil {
		writeSiteSSLError(c, err)
		return
	}
	h.record(c, principal, "website.settings.save", input.HostID, input.Domain)
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": settings})
}
