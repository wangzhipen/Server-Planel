package web

// Single sign-on in the browser (OpenID Connect). LDAP needs no pages of
// its own: directory users sign in through the usual form (see
// auth.Service.SignIn).
//
// The panel session cookie is SameSite=Strict, so the browser does not
// send it on the provider's redirect back to the panel. The callback
// therefore answers with a small page that moves on by itself: that next
// navigation starts on the panel and carries the cookie.

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	"github.com/dapenginfo/server-panel-v4/internal/sso"
)

const (
	ssoStartPath    = "/login/sso/oidc"
	ssoCallbackPath = "/login/sso/oidc/callback"
	ssoConfirmPath  = "/login/sso/oidc/confirm"
	// ssoFlowCookie binds a started sign-in to this browser. Lax: it must
	// come back on the provider's top-level redirect.
	ssoFlowCookie = "sp_sso_flow"
	// ssoConfirmTTL is how long a finished identity check waits for the
	// browser's next step.
	ssoConfirmTTL = 2 * time.Minute
)

// ssoCallbackURL is the redirect URI to register at the provider.
func (s *Server) ssoCallbackURL(request *http.Request) string {
	return s.panelBaseURL(request) + ssoCallbackPath
}

// ssoReturnPath keeps a return address on the panel itself.
func ssoReturnPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 512 || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "\\\r\n\x00") || strings.HasPrefix(raw, "/login") {
		return "/servers"
	}
	return raw
}

func (s *Server) ssoEnabled(request *http.Request) (bool, string) {
	if s.services.SSO == nil || s.services.Auth == nil || !s.services.Auth.SSOSupported() {
		return false, ""
	}
	status := s.services.SSO.Status(request.Context())
	return status.OIDCEnabled, status.OIDCName
}

// ssoStart sends the browser to the provider. ?reauth=1 (from a signed-in
// page) confirms the session owner instead of signing in.
func (s *Server) ssoStart(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	enabled, _ := s.ssoEnabled(request)
	if !enabled {
		http.NotFound(writer, request)
		return
	}
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	if s.loginRateLimit != nil && !s.loginRateLimit.AllowKey(request, "login:"+clientAddress) {
		s.renderLoginPage(writer, request, http.StatusTooManyRequests, "", "登录请求过于频繁，请稍后重试。")
		return
	}
	query := request.URL.Query()
	options := sso.Options{Reauth: query.Get("reauth") == "1", Remember: query.Get("remember") == "1" && !s.loginSettings(request).RememberDisabled}
	if options.Reauth {
		options.ReturnTo = ssoReturnPath(query.Get("return"))
	}
	if client := query.Get("client"); client != "" && !options.Reauth {
		// A desktop client waits for this sign-in (login_sso_client.go).
		if !s.pendingClient(client) {
			s.renderLoginPage(writer, request, http.StatusBadRequest, "", "客户端登录请求已过期，请在客户端上重新点「单点登录」。")
			return
		}
		options.Client = client
	}
	start, err := s.services.SSO.BeginOIDC(request.Context(), s.ssoCallbackURL(request), options)
	if err != nil {
		s.renderLoginPage(writer, request, http.StatusBadGateway, "", "单点登录暂时不可用，请稍后再试或使用面板账号登录。")
		return
	}
	http.SetCookie(writer, &http.Cookie{Name: ssoFlowCookie, Value: start.Binding, Path: "/login/sso/", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteLaxMode, MaxAge: int(sso.FlowTTL.Seconds())})
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(writer, request, start.URL, http.StatusFound)
}

// ssoFailureMessage says why a sign-in was refused, for the person.
func ssoFailureMessage(err error) (status int, message, reason string) {
	switch {
	case errors.Is(err, sso.ErrFlowInvalid):
		return http.StatusBadRequest, "单点登录已过期或不是在这个浏览器里发起的，请重新登录。", "sign-in expired or not started in this browser"
	case errors.Is(err, auth.ErrSSONoRole):
		return http.StatusForbidden, "你的账号所在的组没有分配面板角色，请联系管理员。", "no role mapped to the account's groups"
	case errors.Is(err, auth.ErrSSONotProvisioned):
		return http.StatusForbidden, "面板里还没有你的账号，请联系管理员开通。", "no linked account and automatic creation is off"
	case errors.Is(err, auth.ErrSSOConflict):
		return http.StatusConflict, "面板里已有同名的本地账号，不能自动关联，请联系管理员。", "a local account already uses the name"
	case errors.Is(err, auth.ErrSSOInvalidIdentity):
		return http.StatusBadGateway, "身份提供方没有返回可用的用户名，请联系管理员检查单点登录设置。", "provider returned no usable user name"
	case errors.Is(err, auth.ErrAddressDenied):
		return http.StatusForbidden, "当前网络地址不在允许登录的范围内，请联系管理员。", "address not allowed"
	case errors.Is(err, auth.ErrLocked):
		return http.StatusForbidden, "账号已被临时锁定，请稍后再试或联系管理员解锁。", "account locked"
	case errors.Is(err, auth.ErrUnauthorized):
		return http.StatusForbidden, "这个账号已停用，请联系管理员。", "account disabled"
	case errors.Is(err, sso.ErrProviderRefused):
		return http.StatusUnauthorized, "身份提供方没有确认这次登录，请重新登录。", "provider did not confirm the sign-in"
	}
	return http.StatusBadGateway, "单点登录暂时不可用，请稍后再试或使用面板账号登录。", "single sign-on unavailable"
}

// ssoCallback finishes the sign-in the provider sent back.
func (s *Server) ssoCallback(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.services.SSO == nil || s.services.Auth == nil {
		http.NotFound(writer, request)
		return
	}
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	binding := ""
	if cookie, err := request.Cookie(ssoFlowCookie); err == nil {
		binding = cookie.Value
	}
	// The flow cookie is single-use.
	http.SetCookie(writer, &http.Cookie{Name: ssoFlowCookie, Value: "", Path: "/login/sso/", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteLaxMode, MaxAge: -1})
	query := request.URL.Query()
	result, err := s.services.SSO.FinishOIDC(request.Context(), sso.Callback{State: query.Get("state"), Code: query.Get("code"), Error: query.Get("error"), ErrorDescription: query.Get("error_description"), Binding: binding})
	unknown := auth.User{ID: "unknown", Username: result.Identity.Username, Role: "unknown"}
	observe := func(userID string, success bool, reason string) {
		if s.services.Security != nil {
			s.services.Security.ObserveLogin(request.Context(), security.LoginObservation{Username: result.Identity.Username, UserID: userID, IP: clientAddress, UserAgent: request.UserAgent(), Success: success, Reason: reason})
		}
	}
	fail := func(err error) {
		status, message, reason := ssoFailureMessage(err)
		action := "auth.login"
		if result.Reauth {
			action = "account.reauth"
		}
		s.recordAudit(request.Context(), unknown, action, "", clientAddress, "failed", "OIDC: "+reason)
		if !result.Reauth {
			observe("", false, "sso")
		}
		s.renderLoginPage(writer, request, status, "", message)
	}
	if result.Client != "" {
		// The sign-in belongs to a waiting desktop client: no session here,
		// only the number check that hands it over.
		if err != nil {
			_, message, _ := ssoFailureMessage(err)
			s.ssoClientFailed(result.Client, message)
			fail(err)
			return
		}
		s.ssoClientIdentified(writer, request, result.Client, result.Identity, result.Policy)
		return
	}
	if err != nil {
		fail(err)
		return
	}
	if result.Reauth {
		code := s.ssoConfirmations().put(result.Identity, result.ReturnTo)
		if code == "" {
			fail(errors.New("unavailable"))
			return
		}
		s.renderSSOContinue(writer, request, ssoConfirmPath+"?c="+code)
		return
	}
	session, user, pending, err := s.services.Auth.SignInExternal(request.Context(), auth.ExternalSignIn{Identity: result.Identity, Policy: result.Policy, ClientAddress: clientAddress, UserAgent: request.UserAgent()})
	switch {
	case errors.Is(err, auth.ErrMFARequired):
		// Panel two-factor still applies after the provider; the form posts
		// to /login like the password sign-in.
		s.renderLogin(writer, request, http.StatusOK, loginPageData{Username: user.Username, MFAToken: pending, Remember: result.Remember})
		return
	case err != nil:
		if errors.Is(err, auth.ErrLocked) {
			s.notifySecurity("账号已锁定 / Account locked", "用户 "+result.Identity.Username+" 单点登录时账号处于锁定状态，来源地址 "+clientAddress)
		}
		fail(err)
		return
	}
	s.recordAudit(request.Context(), user, "auth.login", "", clientAddress, "success", "login succeeded (OIDC)")
	observe(user.ID, true, "")
	s.signedIn(request, user, clientAddress, -1)
	s.setSessionCookie(writer, request, session, result.Remember)
	s.renderSSOContinue(writer, request, "/servers")
}

// ssoConfirm marks the session verified after an identity check at the
// provider. It runs on a navigation started by the panel's own page, so
// the Strict session cookie is present.
func (s *Server) ssoConfirm(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.services.SSO == nil || s.services.Auth == nil {
		http.NotFound(writer, request)
		return
	}
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	identity, returnTo, ok := s.ssoConfirmations().take(request.URL.Query().Get("c"))
	cookie, cookieErr := request.Cookie(sessionCookie)
	if !ok || cookieErr != nil {
		s.renderLoginPage(writer, request, http.StatusBadRequest, "", "身份确认已过期，请回到面板重新操作。")
		return
	}
	user, err := s.services.Auth.ConfirmSSOReauth(request.Context(), cookie.Value, identity)
	if err != nil {
		s.recordAudit(request.Context(), auth.User{ID: "unknown", Username: identity.Username, Role: "unknown"}, "account.reauth", "", clientAddress, "failed", "OIDC: the provider's account is not the signed-in account")
		s.renderLoginPage(writer, request, http.StatusForbidden, "", "单点登录的账号和当前登录的面板账号不一致，请用同一个账号确认。")
		return
	}
	s.recordAudit(request.Context(), user, "account.reauth", user.ID, clientAddress, "success", "identity confirmed (OIDC)")
	writer.Header().Set("Cache-Control", "no-store")
	http.Redirect(writer, request, returnTo, http.StatusFound)
}

// ssoConfirmStore holds finished identity checks for ssoConfirmTTL.
type ssoConfirmStore struct {
	mu    sync.Mutex
	items map[string]ssoConfirmItem
}

type ssoConfirmItem struct {
	identity auth.ExternalIdentity
	returnTo string
	created  time.Time
}

func (s *Server) ssoConfirmations() *ssoConfirmStore {
	s.ssoConfirmInit.Do(func() { s.ssoConfirms = &ssoConfirmStore{items: map[string]ssoConfirmItem{}} })
	return s.ssoConfirms
}

func (c *ssoConfirmStore) put(identity auth.ExternalIdentity, returnTo string) string {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return ""
	}
	code := base64.RawURLEncoding.EncodeToString(buffer)
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for key, item := range c.items {
		if now.Sub(item.created) > ssoConfirmTTL {
			delete(c.items, key)
		}
	}
	if len(c.items) >= 1000 {
		return ""
	}
	c.items[code] = ssoConfirmItem{identity: identity, returnTo: returnTo, created: now}
	return code
}

func (c *ssoConfirmStore) take(code string) (auth.ExternalIdentity, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item, ok := c.items[code]
	if !ok || code == "" {
		return auth.ExternalIdentity{}, "", false
	}
	delete(c.items, code)
	if time.Since(item.created) > ssoConfirmTTL {
		return auth.ExternalIdentity{}, "", false
	}
	return item.identity, ssoReturnPath(item.returnTo), true
}

type ssoContinuePage struct {
	Nonce  string
	Target string
	Theme  string
}

var ssoContinueTemplate = template.Must(template.New("sso-continue").Parse(`<!doctype html>
<html lang="zh-CN" data-palette="{{.Theme}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="referrer" content="no-referrer">
<meta http-equiv="refresh" content="0;url={{.Target}}"><title>正在进入面板…</title>
<style nonce="{{.Nonce}}">body{margin:0;min-height:100vh;display:grid;place-items:center;font:15px/1.6 system-ui,-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;color:#44403c;background:#fafaf9}@media(prefers-color-scheme:dark){body{color:#e7e5e4;background:#1c1917}a{color:#fdba74}}</style>
</head><body><p>正在进入面板… <a href="{{.Target}}">没有跳转请点这里</a></p>
<script nonce="{{.Nonce}}">location.replace({{.Target}})</script></body></html>`))

// renderSSOContinue answers the provider's redirect with a page that moves
// on to target (a panel path) by itself.
func (s *Server) renderSSOContinue(writer http.ResponseWriter, request *http.Request, target string) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Referrer-Policy", "no-referrer")
	writer.Header().Set("X-Frame-Options", "DENY")
	page := ssoContinuePage{Target: target, Theme: s.loginSettings(request).Theme}
	page.Nonce = setPagePolicy(writer, request)
	writer.WriteHeader(http.StatusOK)
	_ = ssoContinueTemplate.Execute(writer, page)
}
