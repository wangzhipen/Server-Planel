package web

// Single sign-on for the desktop client (plan C-13). The client cannot run
// the provider's pages inside its own window: the provider sends the browser
// back to the panel's address, which the client's local gateway never sees.
// So the client asks the panel for a hand-off, opens the provider in the
// system browser and waits. After the provider, the browser shows a two-digit
// number check (like QR sign-in): the person picks the number the client
// shows, which keeps a link someone else sends from signing *them* in on the
// sender's client. The waiting client then receives its own session.

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/security"
)

const (
	ssoClientStartPath   = "/login/sso/client/start"
	ssoClientStatusPath  = "/login/sso/client/status"
	ssoClientApprovePath = "/login/sso/client/approve"
	ssoClientCookie      = "sp_ssoc_"
	ssoClientTTL         = 5 * time.Minute
	ssoClientMax         = 500
)

type ssoClientLogin struct {
	waiting  [32]byte // SHA-256 of the waiting client's secret cookie
	approve  [32]byte // SHA-256 of the browser page's approval token
	number   int
	choices  []int
	created  time.Time
	ip       string
	status   string // pending | identified | approved | denied | used | failed
	identity auth.ExternalIdentity
	policy   auth.ExternalPolicy
	message  string
}

type ssoClientStore struct {
	mu    sync.Mutex
	items map[string]*ssoClientLogin
}

func (s *ssoClientStore) put(id string, item *ssoClientLogin) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = map[string]*ssoClientLogin{}
	}
	now := time.Now()
	for key, value := range s.items {
		if now.Sub(value.created) > ssoClientTTL+time.Minute {
			delete(s.items, key)
		}
	}
	if len(s.items) >= ssoClientMax {
		return false
	}
	s.items[id] = item
	return true
}

// with runs fn on a live hand-off under the lock.
func (s *ssoClientStore) with(id string, fn func(*ssoClientLogin)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[id]
	if !ok || time.Since(item.created) > ssoClientTTL {
		return false
	}
	fn(item)
	return true
}

// pendingClient reports whether id is a hand-off still waiting for the
// provider, so the sign-in it starts may finish it.
func (s *Server) pendingClient(id string) bool {
	if !validQRID(id) {
		return false
	}
	pending := false
	s.ssoClients.with(id, func(item *ssoClientLogin) { pending = item.status == qrStatusPending })
	return pending
}

// ssoClientStart opens a hand-off for a waiting desktop client.
func (s *Server) ssoClientStart(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if enabled, _ := s.ssoEnabled(request); !enabled {
		writeQRJSON(writer, http.StatusNotFound, map[string]any{"success": false, "message": "单点登录未开启"})
		return
	}
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	if s.loginRateLimit != nil && !s.loginRateLimit.AllowKey(request, "login:"+clientAddress) {
		writeQRJSON(writer, http.StatusTooManyRequests, map[string]any{"success": false, "message": "请求过于频繁，请稍后再试"})
		return
	}
	base := s.panelBaseURL(request)
	if base == "" {
		writeQRJSON(writer, http.StatusServiceUnavailable, map[string]any{"success": false, "message": "面板没有设置公开访问地址，客户端无法使用单点登录"})
		return
	}
	id, secret := randomHex(16), randomHex(32)
	number := randomInt(10, 99)
	choices := []int{number}
	for len(choices) < 3 {
		candidate := randomInt(10, 99)
		duplicate := false
		for _, existing := range choices {
			duplicate = duplicate || existing == candidate
		}
		if !duplicate {
			choices = append(choices, candidate)
		}
	}
	for i := len(choices) - 1; i > 0; i-- {
		j := randomInt(0, i)
		choices[i], choices[j] = choices[j], choices[i]
	}
	item := &ssoClientLogin{waiting: sha256.Sum256([]byte(secret)), number: number, choices: choices, created: time.Now(), ip: clientAddress, status: qrStatusPending}
	if !s.ssoClients.put(id, item) {
		writeQRJSON(writer, http.StatusServiceUnavailable, map[string]any{"success": false, "message": "当前登录请求过多，请稍后再试"})
		return
	}
	http.SetCookie(writer, &http.Cookie{Name: ssoClientCookie + id[:12], Value: secret, Path: "/login/sso/client", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, MaxAge: int((ssoClientTTL + time.Minute).Seconds())})
	writeQRJSON(writer, http.StatusOK, map[string]any{"success": true, "id": id, "url": base + ssoStartPath + "?client=" + id, "number": number, "expiresIn": int(ssoClientTTL.Seconds())})
}

// ssoClientIdentified records who finished the provider's sign-in for a
// waiting client and shows the browser the number check.
func (s *Server) ssoClientIdentified(writer http.ResponseWriter, request *http.Request, id string, identity auth.ExternalIdentity, policy auth.ExternalPolicy) {
	page := ssoClientPage{ID: id, Username: identity.Username, Theme: s.loginSettings(request).Theme}
	token := randomHex(32)
	found := s.ssoClients.with(id, func(item *ssoClientLogin) {
		if item.status != qrStatusPending {
			return
		}
		item.status, item.identity, item.policy, item.approve = "identified", identity, policy, sha256.Sum256([]byte(token))
		page.State, page.Choices, page.Token, page.Created = "ask", item.choices, token, item.created.Local().Format("15:04:05")
	})
	if !found || page.State == "" {
		page.State = "expired"
	}
	s.renderSSOClientPage(writer, request, page)
}

// ssoClientFailed tells a waiting client its sign-in failed at the provider.
func (s *Server) ssoClientFailed(id, message string) {
	s.ssoClients.with(id, func(item *ssoClientLogin) {
		if item.status == qrStatusPending || item.status == "identified" {
			item.status, item.message = "failed", message
		}
	})
}

// ssoClientApprove records the number check from the browser.
func (s *Server) ssoClientApprove(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 4<<10)
	if request.ParseForm() != nil {
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	if origin := request.Header.Get("Origin"); origin != "" {
		if parsed, err := url.Parse(origin); origin == "null" || err != nil || parsed.Host != request.Host {
			http.Error(writer, "cross-origin request refused", http.StatusForbidden)
			return
		}
	}
	id := request.FormValue("c")
	page := ssoClientPage{ID: id, Theme: s.loginSettings(request).Theme, State: "expired"}
	presented := sha256.Sum256([]byte(request.FormValue("t")))
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	var number int
	found := validQRID(id) && s.ssoClients.with(id, func(item *ssoClientLogin) {
		if item.status != "identified" || subtle.ConstantTimeCompare(presented[:], item.approve[:]) != 1 {
			return
		}
		page.Username, number = item.identity.Username, item.number
		switch {
		case request.FormValue("decision") != "approve":
			item.status, page.State = "denied", "denied"
		case request.FormValue("choice") != strconv.Itoa(item.number):
			item.status, page.State = "denied", "mismatch"
		default:
			item.status, page.State = "approved", "approved"
		}
	})
	if found && page.State != "expired" {
		actor := auth.User{ID: "unknown", Username: page.Username, Role: "unknown"}
		outcome, message := "success", "approved a desktop client sign-in (OIDC)"
		if page.State != "approved" {
			outcome, message = "failed", "refused a desktop client sign-in (OIDC, "+page.State+")"
		}
		s.recordAudit(request.Context(), actor, "auth.sso.client", "", clientAddress, outcome, message)
		if page.State == "mismatch" {
			s.notifySecurity("客户端单点登录数字不匹配 / Client SSO number mismatch", "用户 "+page.Username+" 拒绝了一次客户端单点登录（数字不匹配，应为 "+strconv.Itoa(number)+"），可能有人发来了别人电脑上的登录链接。")
		}
	}
	s.renderSSOClientPage(writer, request, page)
}

// ssoClientStatus is polled by the waiting client; once approved it
// receives its session here, with the panel's own two-factor step after it.
func (s *Server) ssoClientStatus(writer http.ResponseWriter, request *http.Request) {
	id := request.URL.Query().Get("id")
	if !validQRID(id) {
		writeQRJSON(writer, http.StatusBadRequest, map[string]any{"success": false, "status": "invalid"})
		return
	}
	cookie, err := request.Cookie(ssoClientCookie + id[:12])
	if err != nil {
		writeQRJSON(writer, http.StatusForbidden, map[string]any{"success": false, "status": "invalid"})
		return
	}
	presented := sha256.Sum256([]byte(cookie.Value))
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	var status, message string
	var identity auth.ExternalIdentity
	var policy auth.ExternalPolicy
	found := s.ssoClients.with(id, func(item *ssoClientLogin) {
		if subtle.ConstantTimeCompare(presented[:], item.waiting[:]) != 1 || item.ip != clientAddress {
			status = "invalid"
			return
		}
		status, message, identity, policy = item.status, item.message, item.identity, item.policy
		if item.status == "approved" {
			item.status = "used"
		}
	})
	switch {
	case !found:
		writeQRJSON(writer, http.StatusOK, map[string]any{"success": true, "status": "expired"})
		return
	case status == "identified":
		// The browser still has to pick the number.
		writeQRJSON(writer, http.StatusOK, map[string]any{"success": true, "status": "pending", "identified": true})
		return
	case status == "failed":
		writeQRJSON(writer, http.StatusOK, map[string]any{"success": false, "status": "failed", "message": message})
		return
	case status != "approved":
		writeQRJSON(writer, http.StatusOK, map[string]any{"success": true, "status": status})
		return
	}
	clear := &http.Cookie{Name: cookie.Name, Value: "", Path: "/login/sso/client", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, MaxAge: -1}
	session, user, pending, err := s.services.Auth.SignInExternal(request.Context(), auth.ExternalSignIn{Identity: identity, Policy: policy, ClientAddress: clientAddress, UserAgent: request.UserAgent()})
	observe := func(userID string, success bool, reason string) {
		if s.services.Security != nil {
			s.services.Security.ObserveLogin(request.Context(), security.LoginObservation{Username: identity.Username, UserID: userID, IP: clientAddress, UserAgent: request.UserAgent(), DeviceID: request.URL.Query().Get("fp"), Success: success, Reason: reason})
		}
	}
	switch {
	case errors.Is(err, auth.ErrMFARequired):
		http.SetCookie(writer, clear)
		// The client shows the panel's two-factor form, which posts to /login.
		writeQRJSON(writer, http.StatusOK, map[string]any{"success": true, "status": "mfa", "token": pending, "username": user.Username})
		return
	case err != nil:
		_, text, reason := ssoFailureMessage(err)
		if errors.Is(err, auth.ErrLocked) {
			s.notifySecurity("账号已锁定 / Account locked", "用户 "+identity.Username+" 在客户端单点登录时账号处于锁定状态，来源地址 "+clientAddress)
		}
		s.recordAudit(request.Context(), auth.User{ID: "unknown", Username: identity.Username, Role: "unknown"}, "auth.login", "", clientAddress, "failed", "OIDC (desktop client): "+reason)
		observe("", false, "sso")
		http.SetCookie(writer, clear)
		writeQRJSON(writer, http.StatusOK, map[string]any{"success": false, "status": "failed", "message": text})
		return
	}
	s.recordAudit(request.Context(), user, "auth.login", "", clientAddress, "success", "login succeeded (OIDC, desktop client)")
	observe(user.ID, true, "")
	s.signedIn(request, user, clientAddress, -1)
	remember := request.URL.Query().Get("remember") == "1" && !s.loginSettings(request).RememberDisabled
	s.setSessionCookie(writer, request, session, remember)
	http.SetCookie(writer, clear)
	writeQRJSON(writer, http.StatusOK, map[string]any{"success": true, "status": "approved"})
}

type ssoClientPage struct {
	State    string // ask | approved | denied | mismatch | expired
	ID       string
	Token    string
	Username string
	Created  string
	Choices  []int
	Theme    string
	Nonce    string
}

func (s *Server) renderSSOClientPage(writer http.ResponseWriter, request *http.Request, page ssoClientPage) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("X-Frame-Options", "DENY")
	writer.Header().Set("Referrer-Policy", "no-referrer")
	page.Nonce = setPagePolicy(writer, request)
	writer.WriteHeader(http.StatusOK)
	_ = ssoClientTemplate.Execute(writer, page)
}

var ssoClientTemplate = template.Must(template.New("sso-client").Parse(loginHead("客户端登录") + ssoClientBody))

const ssoClientBody = `
<body>
  <main class="shell">
    <div class="single">
      <div class="brand" style="margin-bottom:18px"><span class="mark-icon" aria-hidden="true"><svg width="21" height="21" viewBox="0 0 24 24" fill="none"><path d="m12 3 8.5 4.5L12 12 3.5 7.5 12 3Z" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/><path d="m3.5 12 8.5 4.5 8.5-4.5M3.5 16.5 12 21l8.5-4.5" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg></span><span class="brand-name"><b>客户端登录</b><span>Desktop client sign-in</span></span></div>
      {{if eq .State "approved"}}
        <h2 class="login-heading">已确认</h2>
        <p class="login-subtitle">客户端会自动以 <b>{{.Username}}</b> 的身份登录。可以关闭这个页面，回到客户端。<br>Confirmed. The client signs in as <b>{{.Username}}</b>; you can close this page.</p>
      {{else if eq .State "denied"}}
        <h2 class="login-heading">已拒绝</h2>
        <p class="login-subtitle">这次客户端登录已被拒绝，客户端不会登录。<br>Refused. The client will not be signed in.</p>
      {{else if eq .State "mismatch"}}
        <h2 class="login-heading" style="color:var(--danger)">数字不匹配，已拒绝</h2>
        <p class="login-subtitle">你选的数字和客户端上显示的不一致，这次登录已被拒绝并记录。如果这个登录链接不是你自己的客户端打开的，可能有人试图让你替他登录。<br>The number did not match, so this sign-in was refused and logged.</p>
      {{else if eq .State "ask"}}
        <h2 class="login-heading">在客户端登录？</h2>
        <p class="login-subtitle">将以 <b>{{.Username}}</b> 的身份登录 Server Panel 客户端。只有客户端是你本人刚刚打开的才确认。<br>Sign in to the desktop client as <b>{{.Username}}</b>? Confirm only if you just started it yourself.</p>
        <dl class="kv"><dt>发起时间</dt><dd>{{.Created}}</dd></dl>
        <form method="post" action="/login/sso/client/approve">
          <input type="hidden" name="c" value="{{.ID}}">
          <input type="hidden" name="t" value="{{.Token}}">
          <p class="field-hint" style="text-align:center;margin:0">选择客户端上显示的数字 · Pick the number the client shows</p>
          <div class="choices" role="radiogroup">{{range .Choices}}<label><input type="radio" name="choice" value="{{.}}" required><span>{{.}}</span></label>{{end}}</div>
          <div class="actions">
            <button class="submit-button secondary-button" type="submit" name="decision" value="deny" formnovalidate>拒绝 Refuse</button>
            <button class="submit-button" type="submit" name="decision" value="approve">确认登录 Sign in</button>
          </div>
        </form>
      {{else}}
        <h2 class="login-heading">登录请求已失效</h2>
        <p class="login-subtitle">这个客户端登录请求已过期或已处理。请在客户端上重新点「单点登录」。<br>This sign-in expired or was already handled. Start again from the client.</p>
      {{end}}
    </div>
  </main>
</body>
</html>`
