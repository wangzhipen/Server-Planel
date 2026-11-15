package web

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
)

// The page a verification link opens (account plan A2). Opening the link
// only shows a button: mail scanners that fetch links must not use it up.
// The button posts the token back, which applies the new address once and
// tells the old address, when it was verified, that it was replaced. No
// sign-in is needed: the token is the proof and works on any device.

type verifyEmailPage struct {
	State string // ask | done | invalid | unavailable
	Token string
	Email string
	Text  verifyEmailText
	Theme string
	Nonce string
}

type verifyEmailText struct {
	Brand, AskTitle, AskBody, Confirm, DoneTitle, DoneBody, InvalidTitle, InvalidBody, UnavailableTitle, UnavailableBody, SignIn string
}

var verifyEmailTexts = map[string]verifyEmailText{
	"zh": {Brand: "邮箱验证", AskTitle: "确认使用这个邮箱", AskBody: "点击下面的按钮，把这个地址设为你的账号邮箱。", Confirm: "确认验证", DoneTitle: "邮箱已验证", DoneBody: "账号邮箱已改为", InvalidTitle: "链接无效或已过期", InvalidBody: "验证链接 24 小时内有效，只能使用一次。请在面板的「设置 → 我的账号」里重新发送。", UnavailableTitle: "暂时无法验证", UnavailableBody: "面板现在无法完成验证，请稍后再试。", SignIn: "去登录"},
	"en": {Brand: "Email verification", AskTitle: "Confirm this email address", AskBody: "Use the button below to make this address your account email.", Confirm: "Verify", DoneTitle: "Email verified", DoneBody: "Your account email is now", InvalidTitle: "This link is invalid or has expired", InvalidBody: "A verification link works once, within 24 hours. Send a new one from Settings → My account in the panel.", UnavailableTitle: "Verification is unavailable", UnavailableBody: "The panel can't complete the verification right now. Please try again later.", SignIn: "Sign in"},
}

func pageLanguage(request *http.Request) string {
	accept := strings.ToLower(request.Header.Get("Accept-Language"))
	if strings.HasPrefix(strings.TrimSpace(accept), "en") {
		return "en"
	}
	return "zh"
}

func (s *Server) verifyEmail(writer http.ResponseWriter, request *http.Request) {
	page := verifyEmailPage{Theme: s.loginSettings(request).Theme, Text: verifyEmailTexts[pageLanguage(request)]}
	render := func(status int) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("X-Frame-Options", "DENY")
		// The token is in the address; never pass it on to another site.
		writer.Header().Set("Referrer-Policy", "no-referrer")
		page.Nonce = setPagePolicy(writer, request)
		writer.WriteHeader(status)
		_ = verifyEmailTemplate.Execute(writer, page)
	}
	switch request.Method {
	case http.MethodGet:
		page.Token = request.URL.Query().Get("t")
		page.State = "ask"
		if page.Token == "" || len(page.Token) > 128 {
			page.State = "invalid"
		}
		render(http.StatusOK)
		return
	case http.MethodPost:
	default:
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 4<<10)
	if request.ParseForm() != nil {
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	if origin := request.Header.Get("Origin"); origin != "" && origin != "null" {
		if parsed, err := url.Parse(origin); err != nil || parsed.Host != request.Host {
			http.Error(writer, "cross-origin request refused", http.StatusForbidden)
			return
		}
	}
	if s.services.Auth == nil {
		page.State = "unavailable"
		render(http.StatusServiceUnavailable)
		return
	}
	ctx := request.Context()
	change, err := s.services.Auth.ConfirmEmail(ctx, request.PostFormValue("t"))
	switch {
	case err == nil:
	case errors.Is(err, auth.ErrEmailToken):
		page.State = "invalid"
		render(http.StatusBadRequest)
		return
	default:
		page.State = "unavailable"
		render(http.StatusServiceUnavailable)
		return
	}
	user := auth.User{ID: change.UserID, Username: change.Username}
	s.recordAudit(ctx, user, "account.email.verify", "", change.UserID, "success", "email changed to "+sysmail.Mask(change.NewEmail))
	if change.OldVerified && change.OldEmail != "" && !strings.EqualFold(change.OldEmail, change.NewEmail) && s.services.SystemMail != nil {
		// Best effort: the change stands even if the notice cannot go out;
		// the attempt is in the audit log either way.
		_ = s.services.SystemMail.Send(ctx, sysmail.Mail{To: change.OldEmail, Language: change.Language, Template: sysmail.TemplateEmailChanged, Data: sysmail.Data{Username: change.Username, NewEmail: sysmail.Mask(change.NewEmail)}})
	}
	page.State, page.Email = "done", change.NewEmail
	render(http.StatusOK)
}

var verifyEmailTemplate = template.Must(template.New("verify-email").Parse(loginHead("Server Panel") + verifyEmailBody))

const verifyEmailBody = `
<body>
  <main class="shell">
    <div class="single">
      <div class="brand" style="margin-bottom:18px"><span class="mark-icon" aria-hidden="true"><svg width="21" height="21" viewBox="0 0 24 24" fill="none"><rect x="3" y="5" width="18" height="14" rx="2" stroke="currentColor" stroke-width="2"/><path d="m4 7 8 6 8-6" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg></span><span class="brand-name"><b>{{.Text.Brand}}</b><span>Server Panel</span></span></div>
      {{if eq .State "ask"}}
        <h2 class="login-heading">{{.Text.AskTitle}}</h2>
        <p class="login-subtitle">{{.Text.AskBody}}</p>
        <form method="post" action="` + v8api.VerifyEmailPath + `">
          <input type="hidden" name="t" value="{{.Token}}">
          <button class="submit-button" type="submit">{{.Text.Confirm}}</button>
        </form>
      {{else if eq .State "done"}}
        <h2 class="login-heading">{{.Text.DoneTitle}}</h2>
        <p class="login-subtitle">{{.Text.DoneBody}} <b>{{.Email}}</b></p>
        <a class="submit-button" style="display:grid;place-items:center;text-decoration:none" href="/login">{{.Text.SignIn}}</a>
      {{else if eq .State "unavailable"}}
        <h2 class="login-heading">{{.Text.UnavailableTitle}}</h2>
        <p class="login-subtitle">{{.Text.UnavailableBody}}</p>
      {{else}}
        <h2 class="login-heading">{{.Text.InvalidTitle}}</h2>
        <p class="login-subtitle">{{.Text.InvalidBody}}</p>
        <a class="submit-button" style="display:grid;place-items:center;text-decoration:none" href="/login">{{.Text.SignIn}}</a>
      {{end}}
    </div>
  </main>
</body>
</html>`
