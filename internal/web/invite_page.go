package web

import (
	"errors"
	"html/template"
	"log"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

// Invitations (account plan A3). /invite is where an invitation link lands:
// opening it shows who is invited and as what, and the form makes the
// account. Like the reset page it sits behind the address allowlist but not
// the secure entrance, since the link itself is the proof; a made account
// gets the entrance cookie, so "sign in" leads straight to the sign-in page.

type invitePage struct {
	State    string // form | done | busy | invalid | unavailable
	Token    string
	Email    string
	Role     string
	Username string
	Error    string
	Rules    string
	Text     inviteText
	Theme    string
	Nonce    string
}

type inviteText struct {
	Brand, Title, Lead, As, Username, UsernameHint, Password, Confirm, Submit,
	Mismatch, Taken, BadName, DoneTitle, DoneBody, SignIn, InvalidTitle, InvalidBody,
	UnavailableTitle, UnavailableBody, Busy, RoleAdmin, RoleMember, RoleReadOnly string
}

var inviteTexts = map[string]inviteText{
	"zh": {
		Brand: "接受邀请", Title: "创建你的账号", Lead: "邀请发给", As: "身份",
		Username: "用户名", UsernameHint: "3–32 个字符，可用字母、数字、点、短横线和下划线。",
		Password: "密码", Confirm: "再输入一次密码", Submit: "创建账号",
		Mismatch: "两次输入的密码不一致。", Taken: "这个用户名已被使用，请换一个。", BadName: "用户名格式不正确。",
		DoneTitle: "账号已创建", DoneBody: "邮箱已验证。现在可以用刚才的用户名和密码登录。", SignIn: "去登录",
		InvalidTitle: "邀请链接无效", InvalidBody: "链接可能已过期、已被使用或已被撤销。请联系邀请你的管理员重新发送。",
		UnavailableTitle: "暂时无法接受邀请", UnavailableBody: "面板现在无法处理这个请求，请稍后再试，或联系面板管理员。",
		Busy: "请求过于频繁，请稍后再试。", RoleAdmin: "管理员", RoleMember: "成员", RoleReadOnly: "只读成员",
	},
	"en": {
		Brand: "Invitation", Title: "Create your account", Lead: "Invitation for", As: "Role",
		Username: "Username", UsernameHint: "3–32 characters: letters, digits, dots, dashes and underscores.",
		Password: "Password", Confirm: "Password again", Submit: "Create account",
		Mismatch: "The two passwords don't match.", Taken: "That username is taken; please pick another.", BadName: "The username isn't valid.",
		DoneTitle: "Account created", DoneBody: "Your email is verified. Sign in with the username and password you just chose.", SignIn: "Sign in",
		InvalidTitle: "This invitation link is invalid", InvalidBody: "It may have expired, been used or been revoked. Ask the administrator who invited you to send a new one.",
		UnavailableTitle: "Invitations are unavailable", UnavailableBody: "The panel can't handle this request right now. Try again later or ask your panel administrator.",
		Busy: "Too many requests; please try again later.", RoleAdmin: "Administrator", RoleMember: "Member", RoleReadOnly: "Read-only member",
	},
}

func (t inviteText) role(role string) string {
	switch role {
	case auth.RoleAdmin:
		return t.RoleAdmin
	case auth.RoleReadOnly:
		return t.RoleReadOnly
	}
	return t.RoleMember
}

func (s *Server) renderInvite(writer http.ResponseWriter, request *http.Request, status int, page invitePage) {
	page.Theme = s.loginSettings(request).Theme
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("X-Frame-Options", "DENY")
	// The token is in the address; never pass it on to another site.
	writer.Header().Set("Referrer-Policy", "no-referrer")
	page.Nonce = setPagePolicy(writer, request)
	writer.WriteHeader(status)
	_ = inviteTemplate.Execute(writer, page)
}

func (s *Server) acceptInvite(writer http.ResponseWriter, request *http.Request) {
	page := invitePage{Text: inviteTexts[pageLanguage(request)]}
	policy := s.signInPolicy(request)
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	if !policy.AddressAllowed(clientAddress) {
		http.NotFound(writer, request)
		return
	}
	if request.Method != http.MethodGet && request.Method != http.MethodHead && request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.services.Auth == nil {
		page.State = "unavailable"
		s.renderInvite(writer, request, http.StatusServiceUnavailable, page)
		return
	}
	ctx := request.Context()
	page.Rules = s.resetRules(ctx, resetTexts[pageLanguage(request)])
	token := request.URL.Query().Get("t")
	if request.Method == http.MethodPost {
		request.Body = http.MaxBytesReader(writer, request.Body, 8<<10)
		if request.ParseForm() != nil || !sameOriginPost(request) {
			http.Error(writer, "invalid request", http.StatusForbidden)
			return
		}
		token = request.PostFormValue("t")
		if s.loginRateLimit != nil && !s.loginRateLimit.AllowKey(request, "invite:"+clientAddress) {
			page.State = "busy"
			s.renderInvite(writer, request, http.StatusTooManyRequests, page)
			return
		}
	}
	info, err := s.services.Auth.InviteInfo(ctx, token)
	switch {
	case err == nil:
	case errors.Is(err, auth.ErrInviteToken):
		page.State = "invalid"
		s.renderInvite(writer, request, http.StatusBadRequest, page)
		return
	default:
		// The page only says "unavailable"; the log keeps the cause (a
		// store error here hid the r393 PostgreSQL scan failure).
		log.Printf("invite: reading the invitation failed: %v", err)
		page.State = "unavailable"
		s.renderInvite(writer, request, http.StatusServiceUnavailable, page)
		return
	}
	page.State, page.Token, page.Email, page.Role = "form", token, info.Email, page.Text.role(info.Role)
	if request.Method != http.MethodPost {
		s.renderInvite(writer, request, http.StatusOK, page)
		return
	}
	page.Username = request.PostFormValue("username")
	password := request.PostFormValue("password")
	if password != request.PostFormValue("confirm") {
		page.Error = page.Text.Mismatch
		s.renderInvite(writer, request, http.StatusBadRequest, page)
		return
	}
	user, invite, err := s.services.Auth.AcceptInvite(ctx, token, page.Username, password)
	actor := auth.User{ID: "unknown", Username: page.Username, Role: "unknown"}
	switch {
	case err == nil:
	case errors.Is(err, auth.ErrWeakPassword):
		page.Error = page.Rules
		s.renderInvite(writer, request, http.StatusBadRequest, page)
		return
	case errors.Is(err, auth.ErrUserExists):
		page.Error = page.Text.Taken
		s.renderInvite(writer, request, http.StatusConflict, page)
		return
	case errors.Is(err, auth.ErrInvalidUserInput):
		page.Error = page.Text.BadName
		s.renderInvite(writer, request, http.StatusBadRequest, page)
		return
	case errors.Is(err, auth.ErrInviteToken):
		s.recordAudit(ctx, actor, "user.invite.accept", "", info.ID, "failed", "link ended before the account was made")
		page = invitePage{State: "invalid", Text: page.Text}
		s.renderInvite(writer, request, http.StatusBadRequest, page)
		return
	default:
		if user.ID == "" {
			log.Printf("invite: making the account failed: %v", err)
			page.State = "unavailable"
			s.renderInvite(writer, request, http.StatusServiceUnavailable, page)
			return
		}
		// The account exists; only a later step (verifying the address or
		// closing the link) failed. Say so in the log and let them sign in.
		s.recordAudit(ctx, auth.User{ID: user.ID, Username: user.Username, Role: user.Role}, "user.invite.accept", "", invite.ID, "failed", "account made but the invitation was not closed: "+err.Error())
	}
	if err == nil {
		s.recordAudit(ctx, auth.User{ID: user.ID, Username: user.Username, Role: user.Role}, "user.invite.accept", "", invite.ID, "success", "account "+user.Username+" made from an invitation by "+invite.CreatorName+" ("+user.Role+") from "+clientAddress)
	}
	if policy.EntrancePath != "" {
		http.SetCookie(writer, &http.Cookie{Name: entranceCookie, Value: entranceToken(policy.EntrancePath), Path: "/", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteLaxMode, MaxAge: 30 * 24 * 3600})
	}
	s.renderInvite(writer, request, http.StatusOK, invitePage{State: "done", Text: page.Text})
}

var inviteTemplate = template.Must(template.New("invite").Parse(loginHead("Server Panel") + inviteBody))

const inviteBody = `
<body>
  <main class="shell">
    <div class="single">
      <div class="brand" style="margin-bottom:18px"><span class="mark-icon" aria-hidden="true"><svg width="21" height="21" viewBox="0 0 24 24" fill="none"><circle cx="9" cy="8" r="4" stroke="currentColor" stroke-width="2"/><path d="M2 21a7 7 0 0 1 14 0M19 8v6M16 11h6" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg></span><span class="brand-name"><b>{{.Text.Brand}}</b><span>Server Panel</span></span></div>
      {{if eq .State "form"}}
        <h2 class="login-heading">{{.Text.Title}}</h2>
        <p class="login-subtitle">{{.Text.Lead}} <strong>{{.Email}}</strong> · {{.Text.As}} <strong>{{.Role}}</strong></p>
        {{if .Error}}<p class="form-error" role="alert">{{.Error}}</p>{{end}}
        <form method="post" action="` + api.InvitePath + `">
          <input type="hidden" name="t" value="{{.Token}}">
          <div class="field"><label for="invite-username">{{.Text.Username}}</label><input id="invite-username" name="username" type="text" value="{{.Username}}" minlength="3" maxlength="32" required autocomplete="username" autocapitalize="off" spellcheck="false" autofocus aria-describedby="invite-username-hint"><p class="field-hint" id="invite-username-hint">{{.Text.UsernameHint}}</p></div>
          <div class="field"><label for="invite-password">{{.Text.Password}}</label><input id="invite-password" name="password" type="password" maxlength="256" required autocomplete="new-password" aria-describedby="invite-rules"><p class="field-hint" id="invite-rules">{{.Rules}}</p></div>
          <div class="field"><label for="invite-confirm">{{.Text.Confirm}}</label><input id="invite-confirm" name="confirm" type="password" maxlength="256" required autocomplete="new-password"></div>
          <button class="submit-button" type="submit">{{.Text.Submit}}</button>
        </form>
      {{else if eq .State "done"}}
        <h2 class="login-heading">{{.Text.DoneTitle}}</h2>
        <p class="login-subtitle">{{.Text.DoneBody}}</p>
        <a class="submit-button" style="display:grid;place-items:center;text-decoration:none" href="/login">{{.Text.SignIn}}</a>
      {{else if eq .State "busy"}}
        <h2 class="login-heading">{{.Text.Busy}}</h2>
      {{else if eq .State "unavailable"}}
        <h2 class="login-heading">{{.Text.UnavailableTitle}}</h2>
        <p class="login-subtitle">{{.Text.UnavailableBody}}</p>
      {{else}}
        <h2 class="login-heading">{{.Text.InvalidTitle}}</h2>
        <p class="login-subtitle">{{.Text.InvalidBody}}</p>
      {{end}}
    </div>
  </main>
</body>
</html>`
