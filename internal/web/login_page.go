package web

import (
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

type loginPageData struct {
	Nonce           string
	Username        string
	CredentialError string
	MFAToken        string
	// Remember carries the "keep me signed in" choice through the MFA step.
	Remember bool

	PanelName  string
	Title      string
	Subtitle   string
	Notice     string
	NoticeWarn bool
	Contact    string
	ICP        string
	ClientIP   string
	Version    string
	Secure     bool
	QRLogin    bool
	RememberOn bool
	// MailReset offers the reset by email (system mail is set up).
	MailReset bool
	// Passkey offers sign-in with a passkey; PasskeyMFA offers one at the
	// two-factor step (account plan A7).
	Passkey    bool
	PasskeyMFA bool
	// SSOName labels the single sign-on button (empty: no button);
	// Directory says directory (LDAP) accounts may use the form.
	SSOName    string
	Directory  bool
	Theme      string
	ServerTime string
	Zone       string
	Year       int
}

func (s *Server) loginSettings(request *http.Request) settings.LoginPage {
	if s.services.Settings == nil {
		return settings.LoginPage{}
	}
	value, err := s.services.Settings.LoginPageSettings(request.Context())
	if err != nil {
		return settings.LoginPage{}
	}
	return value
}

var releaseVersion = regexp.MustCompile(`^v?(\d+\.\d+\.\d+)-[0-9a-f]+-(r\d+)`)

// friendlyRelease turns "v1.1.0-a4ce80a-r134" into "1.1.0 · r134".
func friendlyRelease(version string) string {
	if match := releaseVersion.FindStringSubmatch(strings.TrimSpace(version)); match != nil {
		return match[1] + " · " + match[2]
	}
	return strings.TrimSpace(version)
}

// loginPage fills in everything the sign-in page shows around the form.
func (s *Server) loginPage(request *http.Request, page loginPageData) loginPageData {
	config := s.loginSettings(request)
	page.PanelName = "服务器管理面板"
	if s.services.Settings != nil {
		if system, err := s.services.Settings.SystemSettings(request.Context()); err == nil && system.PanelName != "" {
			page.PanelName = system.PanelName
		}
	}
	page.Title, page.Subtitle = config.Title, config.Subtitle
	page.Notice, page.NoticeWarn = config.Notice, config.NoticeLevel == "warning"
	page.Contact, page.ICP = config.Contact, config.ICP
	if !config.HideClientIP {
		page.ClientIP = s.services.ProxyPolicy.ClientAddress(request)
	}
	if !config.HideVersion {
		page.Version = friendlyRelease(s.runtimeMeta.ServerVersion)
		if s.runtimeMeta.ProductVersion != "" {
			page.Version = runtimecontract.DisplayVersion()
		}
	}
	page.Secure = s.secureCookie(request)
	page.QRLogin = !config.QRLoginDisabled && s.services.Auth != nil
	page.RememberOn = !config.RememberDisabled
	page.MailReset = s.services.SystemMail != nil && s.services.SystemMail.Configured(request.Context())
	if page.MFAToken != "" {
		page.PasskeyMFA = s.passkeyMFAOffered(request, page.MFAToken)
	} else {
		page.Passkey = s.passkeyOffered(request)
	}
	if s.services.SSO != nil && s.services.Auth != nil && s.services.Auth.SSOSupported() {
		status := s.services.SSO.Status(request.Context())
		if status.OIDCEnabled {
			page.SSOName = status.OIDCName
		}
		page.Directory = status.LDAPEnabled
	}
	page.Theme = config.Theme
	now := time.Now()
	page.ServerTime = now.Format(time.RFC3339)
	page.Zone, _ = now.Zone()
	page.Year = now.Year()
	return page
}

func (s *Server) renderLoginPage(writer http.ResponseWriter, request *http.Request, status int, username, credentialError string) {
	s.renderLogin(writer, request, status, loginPageData{Username: username, CredentialError: credentialError})
}

func (s *Server) renderLogin(writer http.ResponseWriter, request *http.Request, status int, page loginPageData) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Referrer-Policy", "same-origin")
	writer.Header().Set("X-Frame-Options", "DENY")
	page.Nonce = setPagePolicy(writer, request)
	writer.WriteHeader(status)
	_ = loginTemplate.Execute(writer, s.loginPage(request, page))
}

// setSessionCookie stores the session. "Keep me signed in" keeps the cookie
// for 30 days (the server still applies the idle timeout and ends every
// session 30 days after sign-in, auth.MaxSessionLifetime); otherwise it is a
// browser-session cookie that goes when the browser closes.
func (s *Server) setSessionCookie(writer http.ResponseWriter, request *http.Request, session auth.Session, remember bool) {
	cookie := &http.Cookie{Name: s.sessionCookieName(request), Value: session.Token, Path: "/", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode}
	if remember {
		cookie.Expires = time.Now().Add(30 * 24 * time.Hour)
	}
	http.SetCookie(writer, cookie)
}

var loginTemplate = template.Must(template.New("v8-login").Parse(loginHead("登录 · {{.PanelName}}") + v8LoginBody))
