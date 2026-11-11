package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/gin-gonic/gin"
)

// acmeState is the panel certificate's Let's Encrypt run, shown on the page.
type acmeState struct {
	mu          sync.Mutex
	issuing     bool
	lastError   string
	lastAttempt time.Time
	warned      int // the last expiry threshold (days) warned about
}

func (h *PanelHTTPSHandler) acmeView() gin.H {
	h.acme.mu.Lock()
	defer h.acme.mu.Unlock()
	settings := h.TLS.Settings()
	view := gin.H{"available": h.Issue != nil, "domain": settings.ACMEDomain, "dnsAccount": settings.ACMEAccount, "issuing": h.acme.issuing, "lastError": h.acme.lastError}
	if !h.acme.lastAttempt.IsZero() {
		view["lastAttempt"] = h.acme.lastAttempt.UTC().Format(time.RFC3339)
	}
	return view
}

// RequestACME starts a Let's Encrypt order for the panel's own domain, proved
// through a DNS account, and keeps it renewed.
func (h *PanelHTTPSHandler) RequestACME(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	if h.Issue == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "证书申请不可用 / certificate issuance is unavailable"})
		return
	}
	var input struct {
		Domain     string `json:"domain"`
		DNSAccount string `json:"dnsAccount"`
	}
	if c.ShouldBindJSON(&input) != nil || strings.TrimSpace(input.Domain) == "" || strings.TrimSpace(input.DNSAccount) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "填写面板域名并选择 DNS 账号 / enter the panel's domain and choose a DNS account"})
		return
	}
	domain := strings.ToLower(strings.TrimSpace(input.Domain))
	if !h.startACME(domain, strings.TrimSpace(input.DNSAccount), true) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "正在申请证书，请稍候 / a certificate request is already running"})
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.https.acme", Target: domain, Outcome: "started"})
	c.JSON(http.StatusAccepted, gin.H{"success": true, "https": h.state(c)})
}

// StopACME turns automatic renewal off; the certificate in use stays.
func (h *PanelHTTPSHandler) StopACME(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	settings := h.TLS.Settings()
	settings.ACMEDomain, settings.ACMEAccount = "", ""
	if err := h.TLS.SaveSettings(settings); err != nil {
		writeServiceError(c, err)
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.https.acme.stop", Target: "panel", Outcome: "success"})
	c.JSON(http.StatusOK, gin.H{"success": true, "https": h.state(c)})
}

// startACME runs one order in the background. save records the domain and
// account for renewal once the certificate is in place.
func (h *PanelHTTPSHandler) startACME(domain, account string, save bool) bool {
	h.acme.mu.Lock()
	if h.acme.issuing {
		h.acme.mu.Unlock()
		return false
	}
	h.acme.issuing, h.acme.lastError, h.acme.lastAttempt = true, "", time.Now()
	h.acme.mu.Unlock()
	go func() {
		err := h.issueACME(domain, account, save)
		h.acme.mu.Lock()
		h.acme.issuing = false
		if err != nil {
			h.acme.lastError = err.Error()
		}
		h.acme.mu.Unlock()
		if err != nil {
			log.Printf("panel https: Let's Encrypt for %s failed: %v", domain, err)
			h.notify("warning", "面板证书申请失败 / Panel certificate request failed", fmt.Sprintf("%s：%v", domain, err))
		}
	}()
	return true
}

func (h *PanelHTTPSHandler) issueACME(domain, account string, save bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	certPEM, keyPEM, err := h.Issue(ctx, domain, account)
	if err != nil {
		return err
	}
	if _, err := h.TLS.SetCustom(certPEM, keyPEM); err != nil {
		return err
	}
	if save {
		settings := h.TLS.Settings()
		settings.ACMEDomain, settings.ACMEAccount = domain, account
		if err := h.TLS.SaveSettings(settings); err != nil {
			return err
		}
	}
	h.acme.mu.Lock()
	h.acme.warned = 0
	h.acme.mu.Unlock()
	return nil
}

func (h *PanelHTTPSHandler) notify(level, title, text string) {
	if h.Notify != nil {
		h.Notify(level, title, text)
	}
}

// expiryThresholds are the days before expiry a warning goes out.
var expiryThresholds = []int{30, 14, 7, 3, 1}

// CheckCertificate renews a Let's Encrypt certificate 30 days before it
// expires and warns about any other trusted certificate close to expiry.
// Self-signed certificates are made for ten years and pinned, so they are
// left alone.
func (h *PanelHTTPSHandler) CheckCertificate(now time.Time) {
	if h == nil || h.TLS == nil {
		return
	}
	info, settings := h.TLS.Info(), h.TLS.Settings()
	if info.SelfSigned || info.NotAfter.IsZero() {
		return
	}
	left := int(info.NotAfter.Sub(now).Hours() / 24)
	if left > 30 {
		return
	}
	if settings.ACMEDomain != "" && settings.ACMEAccount != "" && h.Issue != nil {
		h.startACME(settings.ACMEDomain, settings.ACMEAccount, false)
	}
	threshold := 0
	for _, days := range expiryThresholds {
		if left <= days {
			threshold = days
		}
	}
	h.acme.mu.Lock()
	already := h.acme.warned != 0 && h.acme.warned <= threshold
	if !already {
		h.acme.warned = threshold
	}
	h.acme.mu.Unlock()
	if already {
		return
	}
	text := fmt.Sprintf("面板证书 %s 将在 %d 天后（%s）到期。/ The panel certificate expires in %d days.", info.Subject, left, info.NotAfter.Format("2006-01-02"), left)
	if settings.ACMEDomain != "" {
		text += " 正在自动续期。/ Renewal is running."
	} else {
		text += " 请在 设置 → 系统 → 面板访问与 HTTPS 中更换证书。/ Replace it under Settings → System → Panel access and HTTPS."
	}
	h.notify("warning", "面板证书即将到期 / Panel certificate expires soon", text)
}

// StartCertificateCheck checks the certificate now and then every 12 hours.
func (h *PanelHTTPSHandler) StartCertificateCheck(ctx context.Context) {
	if h == nil || h.TLS == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(12 * time.Hour)
		defer ticker.Stop()
		h.CheckCertificate(time.Now())
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				h.CheckCertificate(time.Now())
			}
		}
	}()
}
