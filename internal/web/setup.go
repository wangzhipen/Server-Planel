package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

// First-run setup. A panel with no account yet (started with Docker
// Compose, say) shows /setup instead of the sign-in form: the person picks
// personal or team use and creates the administrator there.
//
// Who may do that: a browser on this machine or the local network sets it
// up directly; anyone else needs the one-time setup code the panel prints
// in its log at start-up (docker compose logs panel), so a panel opened on
// the internet cannot be claimed by whoever finds it first. install.sh
// creates the administrator itself, so those panels never show this page.

const (
	setupPath   = "/setup"
	setupCookie = "sp_setup"
)

type setupState struct {
	mu   sync.Mutex
	done bool
	code string
}

// setupNeeded reports whether no account exists yet. Once one does, the
// answer is remembered and the page is gone for good.
func (s *Server) setupNeeded(ctx context.Context) bool {
	if s.services.Auth == nil {
		return false
	}
	s.setup.mu.Lock()
	done := s.setup.done
	s.setup.mu.Unlock()
	if done {
		return false
	}
	has, err := s.services.Auth.HasUsers(ctx)
	if err != nil {
		return false
	}
	if has {
		s.setup.mu.Lock()
		s.setup.done, s.setup.code = true, ""
		s.setup.mu.Unlock()
		return false
	}
	return true
}

// setupCode returns the one-time code, making it on first use.
func (s *Server) setupCode() string {
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	if s.setup.code == "" {
		s.setup.code = newSetupCode()
	}
	return s.setup.code
}

// announceSetup prints the setup code at start-up when the panel has no
// account, so it is in the log before anyone opens the page.
func (s *Server) announceSetup() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !s.setupNeeded(ctx) {
		return
	}
	code := s.setupCode()
	log.Printf("first-run setup: no account yet. Open the panel in a browser to create the administrator. "+
		"From this machine or the local network no code is needed; from anywhere else enter the setup code %s "+
		"(首次初始化：还没有账号。用浏览器打开面板创建管理员；本机或局域网直接设置，其他地址需要输入初始化码 %s)", code, code)
}

// setupUsername is the rule the page states.
var setupUsername = regexp.MustCompile(`^[A-Za-z0-9._-]{2,64}$`)

const setupAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func newSetupCode() string {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	out := make([]byte, 0, 9)
	for i, b := range raw {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, setupAlphabet[int(b)%len(setupAlphabet)])
	}
	return string(out)
}

func normaliseSetupCode(value string) string {
	value = strings.ToUpper(value)
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, value)
}

// setupLocal: the browser is on this machine or a private network. Docker
// Desktop and WSL show the host as a private gateway address.
func setupLocal(address string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(address))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() {
		return true
	}
	// Carrier-grade NAT range, used by Tailscale and similar private meshes.
	return netip.MustParsePrefix("100.64.0.0/10").Contains(addr)
}

// setupFromLocal: the browser and every address a proxy says it forwarded
// for are local. Behind the Compose nginx the panel itself only sees the
// proxy's private address, so the forwarded address must be local too.
// PANEL_SETUP_REQUIRE_CODE=1 asks for the code from everywhere.
func (s *Server) setupFromLocal(request *http.Request) bool {
	if os.Getenv("PANEL_SETUP_REQUIRE_CODE") == "1" {
		return false
	}
	if !setupLocal(s.services.ProxyPolicy.ClientAddress(request)) {
		return false
	}
	var forwarded []string
	for _, value := range request.Header.Values("X-Forwarded-For") {
		forwarded = append(forwarded, strings.Split(value, ",")...)
	}
	forwarded = append(forwarded, request.Header.Values("X-Real-IP")...)
	for _, value := range request.Header.Values("Forwarded") {
		for _, part := range strings.FieldsFunc(value, func(r rune) bool { return r == ';' || r == ',' }) {
			part = strings.TrimSpace(part)
			if len(part) > 4 && strings.EqualFold(part[:4], "for=") {
				forwarded = append(forwarded, part[4:])
			}
		}
	}
	for _, address := range forwarded {
		address = strings.Trim(strings.TrimSpace(address), "\"")
		if address == "" {
			continue
		}
		if host, _, err := net.SplitHostPort(address); err == nil {
			address = host
		}
		if !setupLocal(strings.Trim(address, "[]")) {
			return false
		}
	}
	return true
}

type setupPage struct {
	Nonce    string
	Theme    string
	Text     setupText
	Error    string
	Username string
	Mode     string
	NeedCode bool
	Rules    string
	Form     string
}

type setupText struct {
	Brand, Title, Lead, Mode, Personal, PersonalHint, Team, TeamHint string
	Username, UsernameHint, Password, Confirm, Code, CodeHint        string
	Submit, Mismatch, BadUsername, BadCode, Busy, Failed, TooMany    string
}

var setupTexts = map[string]setupText{
	"zh": {
		Brand: "服务器管理面板", Title: "初始化面板", Lead: "还没有任何账号。设置管理员账号后就能开始使用。",
		Mode: "怎么用这个面板", Personal: "个人使用", PersonalHint: "只有你自己用：界面精简，不常用的功能先收起来，随时可以在设置里打开。",
		Team: "团队使用", TeamHint: "几个人一起用：之后可以邀请成员、分配角色，并显示单点登录、扫码登录和审计保全。",
		Username: "管理员用户名", UsernameHint: "字母、数字、点、下划线或短横线。", Password: "密码", Confirm: "再输入一次密码",
		Code: "初始化码", CodeHint: "你不是在本机或局域网打开的面板，需要输入初始化码。它在面板启动日志里：docker compose logs panel",
		Submit: "完成初始化并登录", Mismatch: "两次输入的密码不一致。", BadUsername: "用户名只能用字母、数字、点、下划线或短横线。",
		BadCode: "初始化码不对。请从面板启动日志里复制：docker compose logs panel", Busy: "面板已经初始化，请直接登录。",
		Failed: "初始化没有成功，请稍后重试。", TooMany: "尝试次数太多，请稍后再试。",
	},
	"en": {
		Brand: "Server Panel", Title: "Set up the panel", Lead: "There is no account yet. Create the administrator to start.",
		Mode: "How will you use it", Personal: "Just me", PersonalHint: "One person: a lean interface; features you rarely need stay tucked away and can be turned on in Settings.",
		Team: "A team", TeamHint: "Several people: invite members and give them roles later; single sign-on, QR sign-in and audit keeping are shown.",
		Username: "Administrator user name", UsernameHint: "Letters, digits, dots, underscores or dashes.", Password: "Password", Confirm: "Password again",
		Code: "Setup code", CodeHint: "You are not on this machine or its local network, so the setup code is needed. It is in the panel's start-up log: docker compose logs panel",
		Submit: "Finish and sign in", Mismatch: "The passwords do not match.", BadUsername: "Use letters, digits, dots, underscores or dashes only.",
		BadCode: "That setup code is not right. Copy it from the panel's start-up log: docker compose logs panel", Busy: "The panel is already set up; please sign in.",
		Failed: "Setup did not finish. Please try again.", TooMany: "Too many attempts. Please wait a moment.",
	},
}

func (s *Server) renderSetup(writer http.ResponseWriter, request *http.Request, status int, page setupPage) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Referrer-Policy", "same-origin")
	writer.Header().Set("X-Frame-Options", "DENY")
	page.Nonce = setPagePolicy(writer, request)
	page.Theme = s.loginSettings(request).Theme
	page.NeedCode = !s.setupFromLocal(request)
	if page.Mode == "" {
		page.Mode = "personal"
	}
	// A form token in a same-site cookie: another site cannot post this
	// form from someone's browser on the local network.
	form := newSetupCode()
	http.SetCookie(writer, &http.Cookie{Name: setupCookie, Value: form, Path: setupPath, HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, MaxAge: 3600})
	page.Form = form
	writer.WriteHeader(status)
	_ = setupTemplate.Execute(writer, page)
}

func (s *Server) setupHandler(writer http.ResponseWriter, request *http.Request) {
	if !s.setupNeeded(request.Context()) {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	text := setupTexts[pageLanguage(request)]
	page := setupPage{Text: text, Rules: s.resetRules(request.Context(), resetTexts[pageLanguage(request)])}
	if request.Method == http.MethodGet {
		s.renderSetup(writer, request, http.StatusOK, page)
		return
	}
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 8<<10)
	if err := request.ParseForm(); err != nil {
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	page.Username = strings.TrimSpace(request.FormValue("username"))
	page.Mode = request.FormValue("mode")
	if page.Mode != "team" {
		page.Mode = "personal"
	}
	fail := func(status int, message string) {
		page.Error = message
		s.renderSetup(writer, request, status, page)
	}
	cookie, err := request.Cookie(setupCookie)
	if err != nil || cookie.Value == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(request.FormValue("form"))) != 1 {
		fail(http.StatusBadRequest, text.Failed)
		return
	}
	client := s.services.ProxyPolicy.ClientAddress(request)
	if s.loginRateLimit != nil && !s.loginRateLimit.AllowKey(request, "setup:"+client) {
		fail(http.StatusTooManyRequests, text.TooMany)
		return
	}
	if !s.setupFromLocal(request) {
		want := normaliseSetupCode(s.setupCode())
		got := normaliseSetupCode(request.FormValue("code"))
		if want == "" || subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
			fail(http.StatusForbidden, text.BadCode)
			return
		}
	}
	password := request.FormValue("password")
	if !setupUsername.MatchString(page.Username) || !auth.ValidUsername(page.Username) {
		fail(http.StatusBadRequest, text.BadUsername)
		return
	}
	if password != request.FormValue("confirm") {
		fail(http.StatusBadRequest, text.Mismatch)
		return
	}
	if err := s.services.Auth.Policy(request.Context()).CheckPassword(password); err != nil {
		fail(http.StatusBadRequest, page.Rules)
		return
	}
	// One setup at a time; the second browser finds an account and stops.
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	if s.setup.done {
		fail(http.StatusConflict, text.Busy)
		return
	}
	if has, err := s.services.Auth.HasUsers(request.Context()); err != nil || has {
		s.setup.done = err == nil
		fail(http.StatusConflict, text.Busy)
		return
	}
	created, err := s.services.Auth.BootstrapAdmin(request.Context(), page.Username, password)
	if err != nil || !created {
		log.Printf("first-run setup failed: %v", err)
		fail(http.StatusInternalServerError, text.Failed)
		return
	}
	s.setup.done, s.setup.code = true, ""
	s.applySetupMode(request.Context(), page.Mode)
	log.Printf("first-run setup: administrator %q created from %s (%s use)", page.Username, client, page.Mode)
	session, _, err := s.services.Auth.Login(request.Context(), page.Username, password)
	if err != nil {
		http.Redirect(writer, request, "/login", http.StatusSeeOther)
		return
	}
	s.setSessionCookie(writer, request, session, true)
	http.SetCookie(writer, &http.Cookie{Name: setupCookie, Value: "", Path: setupPath, MaxAge: -1})
	http.Redirect(writer, request, "/", http.StatusSeeOther)
}

// applySetupMode: team use shows the sign-in and audit features a team
// needs; personal use keeps the defaults (they are off).
func (s *Server) applySetupMode(ctx context.Context, mode string) {
	if mode != "team" || s.services.Settings == nil {
		return
	}
	if login, err := s.services.Settings.LoginPageSettings(ctx); err == nil {
		login.QRLogin = true
		if _, err := s.services.Settings.SaveLoginPageSettings(ctx, login); err != nil {
			log.Printf("first-run setup: team sign-in settings: %v", err)
		}
	}
	if modules, err := s.services.Settings.Modules(ctx); err == nil {
		modules.SSO, modules.AuditKeep = true, true
		if _, err := s.services.Settings.SaveModules(ctx, modules); err != nil {
			log.Printf("first-run setup: team modules: %v", err)
		}
	}
}

var setupTemplate = template.Must(template.New("setup").Parse(loginHead("{{.Text.Title}}") + setupBody))

const setupBody = `
<body>
  <main class="shell">
    <div class="single setup">
      <div class="brand" style="margin-bottom:18px"><span class="mark-icon" aria-hidden="true"><svg width="21" height="21" viewBox="0 0 24 24" fill="none"><path d="m12 3 8.5 4.5L12 12 3.5 7.5 12 3Z" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/><path d="m3.5 12 8.5 4.5 8.5-4.5M3.5 16.5 12 21l8.5-4.5" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/></svg></span><span class="brand-name"><b>{{.Text.Brand}}</b><span>Server Panel</span></span></div>
      <h2 class="login-heading">{{.Text.Title}}</h2>
      <p class="login-subtitle">{{.Text.Lead}}</p>
      {{if .Error}}<p class="form-error" role="alert">{{.Error}}</p>{{end}}
      <form method="post" action="/setup" autocomplete="on">
        <input type="hidden" name="form" value="{{.Form}}">
        <fieldset class="modes">
          <legend>{{.Text.Mode}}</legend>
          <label class="mode"><input type="radio" name="mode" value="personal"{{if ne .Mode "team"}} checked{{end}}><span><b>{{.Text.Personal}}</b><small>{{.Text.PersonalHint}}</small></span></label>
          <label class="mode"><input type="radio" name="mode" value="team"{{if eq .Mode "team"}} checked{{end}}><span><b>{{.Text.Team}}</b><small>{{.Text.TeamHint}}</small></span></label>
        </fieldset>
        {{if .NeedCode}}<div class="field"><label for="setup-code">{{.Text.Code}}</label><input id="setup-code" name="code" type="text" required autocomplete="off" autocapitalize="characters" spellcheck="false" placeholder="XXXX-XXXX" aria-describedby="setup-code-hint"><p class="field-hint" id="setup-code-hint">{{.Text.CodeHint}}</p></div>{{end}}
        <div class="field"><label for="setup-username">{{.Text.Username}}</label><input id="setup-username" name="username" type="text" value="{{.Username}}" maxlength="64" required autocomplete="username" autocapitalize="off" spellcheck="false"{{if not .NeedCode}} autofocus{{end}} aria-describedby="setup-username-hint"><p class="field-hint" id="setup-username-hint">{{.Text.UsernameHint}}</p></div>
        <div class="field"><label for="setup-password">{{.Text.Password}}</label><input id="setup-password" name="password" type="password" maxlength="256" required autocomplete="new-password" aria-describedby="setup-rules"><p class="field-hint" id="setup-rules">{{.Rules}}</p></div>
        <div class="field"><label for="setup-confirm">{{.Text.Confirm}}</label><input id="setup-confirm" name="confirm" type="password" maxlength="256" required autocomplete="new-password"></div>
        <button class="submit-button" type="submit">{{.Text.Submit}}</button>
      </form>
    </div>
  </main>
</body>
</html>`
