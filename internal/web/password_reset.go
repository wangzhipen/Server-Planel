package web

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
)

// Password reset by email (account plan A4). /forgot-password asks for a
// username or verified address and always gives the same answer.
// /reset-password is where the mailed link lands: opening it only shows the
// form, and the token is used up by a reset that goes through. Both are
// plain server pages like the sign-in page, behind the same address
// allowlist; the reset page does not need the secure entrance, since the
// link itself is the proof.

const (
	forgotPasswordPath = "/forgot-password"
	resetPasswordPath  = "/reset-password"
)

type resetPage struct {
	State     string // ask | sent | form | done | invalid | unavailable
	Token     string
	Username  string
	NeedsCode bool
	Error     string
	Rules     string
	Text      resetText
	Theme     string
	Nonce     string
}

type resetText struct {
	Brand, ForgotTitle, ForgotBody, Login, Send, SentTitle, SentBody, Back,
	FormTitle, FormLead, Password, Confirm, Code, CodeHint, Submit,
	Mismatch, WrongCode, DoneTitle, DoneBody, SignIn, InvalidTitle, InvalidBody,
	UnavailableTitle, UnavailableBody, Busy, RulesLength, RulesMixed string
}

var resetTexts = map[string]resetText{
	"zh": {
		Brand: "找回密码", ForgotTitle: "通过邮箱重置密码", ForgotBody: "输入用户名或已验证的邮箱。账号存在并且邮箱已验证时，会收到一封重置邮件，链接 15 分钟内有效。",
		Login: "用户名或邮箱", Send: "发送重置邮件", SentTitle: "请查收邮件",
		SentBody: "如果这个账号存在并且邮箱已经验证，重置邮件已经发出，链接 15 分钟内有效。没有收到时，请检查垃圾邮件，或联系面板管理员。",
		Back:     "返回登录", FormTitle: "设置新密码", FormLead: "账号", Password: "新密码", Confirm: "再输入一次新密码",
		Code: "两步验证码或恢复码", CodeHint: "验证器里的 6 位数字，或一个恢复码。", Submit: "重置密码",
		Mismatch: "两次输入的新密码不一致。", WrongCode: "验证码或恢复码不正确。",
		DoneTitle: "密码已重置", DoneBody: "所有已登录的设备都已退出，请用新密码登录。", SignIn: "去登录",
		InvalidTitle: "链接无效或已过期", InvalidBody: "重置链接 15 分钟内有效，只能使用一次。请回到登录页重新申请。",
		UnavailableTitle: "暂时无法重置密码", UnavailableBody: "面板现在无法处理这个请求，请稍后再试，或联系面板管理员。",
		Busy: "请求过于频繁，请稍后再试。", RulesLength: "至少 %d 个字符", RulesMixed: "，需同时包含字母和数字",
	},
	"en": {
		Brand: "Password recovery", ForgotTitle: "Reset your password by email", ForgotBody: "Enter your username or verified email. If the account exists and its email is verified, a reset mail goes out; its link works for 15 minutes.",
		Login: "Username or email", Send: "Send reset mail", SentTitle: "Check your inbox",
		SentBody: "If this account exists and its email is verified, a reset mail is on its way; the link works for 15 minutes. If nothing arrives, check your spam folder or ask your panel administrator.",
		Back:     "Back to sign-in", FormTitle: "Choose a new password", FormLead: "Account", Password: "New password", Confirm: "New password again",
		Code: "Two-factor code or recovery code", CodeHint: "The 6 digits in your authenticator app, or a recovery code.", Submit: "Reset password",
		Mismatch: "The two passwords don't match.", WrongCode: "The code or recovery code is wrong.",
		DoneTitle: "Password reset", DoneBody: "Every signed-in device was signed out. Sign in with your new password.", SignIn: "Sign in",
		InvalidTitle: "This link is invalid or has expired", InvalidBody: "A reset link works once, within 15 minutes. Go back to the sign-in page and ask again.",
		UnavailableTitle: "Password reset is unavailable", UnavailableBody: "The panel can't handle this request right now. Try again later or ask your panel administrator.",
		Busy: "Too many requests; please try again later.", RulesLength: "At least %d characters", RulesMixed: ", with both letters and digits",
	},
}

func (s *Server) renderReset(writer http.ResponseWriter, request *http.Request, status int, page resetPage) {
	page.Theme = s.loginSettings(request).Theme
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("X-Frame-Options", "DENY")
	// The token is in the address; never pass it on to another site.
	writer.Header().Set("Referrer-Policy", "no-referrer")
	page.Nonce = setPagePolicy(writer, request)
	writer.WriteHeader(status)
	_ = resetTemplate.Execute(writer, page)
}

// sameOriginPost refuses a form posted from another site or sandboxed iframe.
func sameOriginPost(request *http.Request) bool {
	origin := strings.TrimSpace(request.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	if strings.EqualFold(origin, "null") {
		return false
	}
	parsed, err := url.Parse(origin)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host == request.Host
}

func (s *Server) resetRules(ctx context.Context, text resetText) string {
	policy := auth.DefaultPolicy()
	if s.services.Auth != nil {
		policy = s.services.Auth.Policy(ctx)
	}
	rules := fmt.Sprintf(text.RulesLength, policy.PasswordMinLength)
	if policy.PasswordRequireMixed {
		rules += text.RulesMixed
	}
	return rules
}

func (s *Server) forgotPassword(writer http.ResponseWriter, request *http.Request) {
	page := resetPage{Text: resetTexts[pageLanguage(request)]}
	switch request.Method {
	case http.MethodGet, http.MethodHead:
		page.State = "ask"
		s.renderReset(writer, request, http.StatusOK, page)
		return
	case http.MethodPost:
	default:
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 4<<10)
	if request.ParseForm() != nil || !sameOriginPost(request) {
		http.Error(writer, "invalid request", http.StatusForbidden)
		return
	}
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	if s.loginRateLimit != nil && !s.loginRateLimit.AllowKey(request, "forgot:"+clientAddress) {
		page.State, page.Error = "ask", page.Text.Busy
		s.renderReset(writer, request, http.StatusTooManyRequests, page)
		return
	}
	if s.services.Auth == nil {
		page.State = "unavailable"
		s.renderReset(writer, request, http.StatusServiceUnavailable, page)
		return
	}
	ctx := request.Context()
	mail, ok, err := s.services.Auth.RequestPasswordReset(ctx, request.PostFormValue("login"))
	unknown := auth.User{ID: "unknown", Username: "", Role: "unknown"}
	switch {
	case errors.Is(err, auth.ErrUnavailable):
		page.State = "unavailable"
		s.renderReset(writer, request, http.StatusServiceUnavailable, page)
		return
	case err != nil:
		s.recordAudit(ctx, unknown, "auth.password.reset.request", "", clientAddress, "failed", "lookup failed")
	case !ok:
		// No account, no verified address, excluded by policy or asked too
		// often: the page says the same either way.
		s.recordAudit(ctx, unknown, "auth.password.reset.request", "", clientAddress, "failed", "no reset mail sent")
	default:
		user := auth.User{ID: mail.UserID, Username: mail.Username}
		link := s.panelBaseURL(request) + resetPasswordPath + "?t=" + url.QueryEscape(mail.Token)
		sendErr := errors.New("system mail is not set up")
		if s.services.SystemMail != nil {
			sendErr = s.services.SystemMail.Send(ctx, sysmail.Mail{To: mail.To, Language: mail.Language, Template: sysmail.TemplatePasswordReset, Data: sysmail.Data{Username: mail.Username, Link: link, Address: clientAddress}})
		}
		if sendErr != nil {
			s.recordAudit(ctx, user, "auth.password.reset.request", "", mail.UserID, "failed", "reset mail to "+sysmail.Mask(mail.To)+" failed: "+sendErr.Error())
		} else {
			s.recordAudit(ctx, user, "auth.password.reset.request", "", mail.UserID, "success", "reset mail sent to "+sysmail.Mask(mail.To)+" from "+clientAddress)
		}
	}
	page.State = "sent"
	s.renderReset(writer, request, http.StatusOK, page)
}

func (s *Server) resetPassword(writer http.ResponseWriter, request *http.Request) {
	page := resetPage{Text: resetTexts[pageLanguage(request)]}
	if !s.signInPolicy(request).AddressAllowed(s.services.ProxyPolicy.ClientAddress(request)) {
		http.NotFound(writer, request)
		return
	}
	if request.Method != http.MethodGet && request.Method != http.MethodHead && request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.services.Auth == nil {
		page.State = "unavailable"
		s.renderReset(writer, request, http.StatusServiceUnavailable, page)
		return
	}
	ctx := request.Context()
	page.Rules = s.resetRules(ctx, page.Text)
	token := request.URL.Query().Get("t")
	if request.Method == http.MethodPost {
		request.Body = http.MaxBytesReader(writer, request.Body, 8<<10)
		if request.ParseForm() != nil || !sameOriginPost(request) {
			http.Error(writer, "invalid request", http.StatusForbidden)
			return
		}
		token = request.PostFormValue("t")
	}
	info, err := s.services.Auth.PasswordResetInfo(ctx, token)
	switch {
	case err == nil:
	case errors.Is(err, auth.ErrResetToken):
		page.State = "invalid"
		s.renderReset(writer, request, http.StatusBadRequest, page)
		return
	default:
		page.State = "unavailable"
		s.renderReset(writer, request, http.StatusServiceUnavailable, page)
		return
	}
	page.State, page.Token, page.Username, page.NeedsCode = "form", token, info.Username, info.NeedsCode
	if request.Method != http.MethodPost {
		s.renderReset(writer, request, http.StatusOK, page)
		return
	}
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	if s.loginRateLimit != nil && !s.loginRateLimit.AllowKey(request, "reset:"+clientAddress) {
		page.Error = page.Text.Busy
		s.renderReset(writer, request, http.StatusTooManyRequests, page)
		return
	}
	password := request.PostFormValue("password")
	if password != request.PostFormValue("confirm") {
		page.Error = page.Text.Mismatch
		s.renderReset(writer, request, http.StatusBadRequest, page)
		return
	}
	done, err := s.services.Auth.ResetPassword(ctx, token, password, request.PostFormValue("code"))
	user := auth.User{ID: "unknown", Username: info.Username, Role: "unknown"}
	switch {
	case err == nil:
	case errors.Is(err, auth.ErrWeakPassword):
		page.Error = page.Rules
		s.renderReset(writer, request, http.StatusBadRequest, page)
		return
	case errors.Is(err, auth.ErrInvalidCode):
		s.recordAudit(ctx, user, "auth.password.reset", "", clientAddress, "failed", "wrong two-factor code")
		page.Error = page.Text.WrongCode
		s.renderReset(writer, request, http.StatusBadRequest, page)
		return
	case errors.Is(err, auth.ErrResetToken):
		s.recordAudit(ctx, user, "auth.password.reset", "", clientAddress, "failed", "link ended")
		page.State = "invalid"
		s.renderReset(writer, request, http.StatusBadRequest, page)
		return
	default:
		page.State = "unavailable"
		s.renderReset(writer, request, http.StatusServiceUnavailable, page)
		return
	}
	user = auth.User{ID: done.UserID, Username: done.Username}
	how := "password reset through an email link; every session ended"
	if done.UsedRecoveryCode {
		how += " (a recovery code was used)"
	}
	s.recordAudit(ctx, user, "auth.password.reset", "", done.UserID, "success", how+" from "+clientAddress)
	if done.To != "" && s.services.SystemMail != nil {
		// Best effort: the reset stands; the attempt is in the audit log.
		_ = s.services.SystemMail.Send(ctx, sysmail.Mail{To: done.To, Language: done.Language, Template: sysmail.TemplatePasswordWasReset, Data: sysmail.Data{Username: done.Username, Address: clientAddress}})
	}
	page = resetPage{State: "done", Text: page.Text}
	s.renderReset(writer, request, http.StatusOK, page)
}

var resetTemplate = template.Must(template.New("password-reset").Parse(loginHead("Server Panel") + resetBody))

const resetBody = `
<body>
  <main class="shell">
    <div class="single">
      <div class="brand" style="margin-bottom:18px"><span class="mark-icon" aria-hidden="true"><svg width="21" height="21" viewBox="0 0 24 24" fill="none"><rect x="4" y="10" width="16" height="10" rx="2" stroke="currentColor" stroke-width="2"/><path d="M8 10V7a4 4 0 0 1 8 0v3" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg></span><span class="brand-name"><b>{{.Text.Brand}}</b><span>Server Panel</span></span></div>
      {{if eq .State "ask"}}
        <h2 class="login-heading">{{.Text.ForgotTitle}}</h2>
        <p class="login-subtitle">{{.Text.ForgotBody}}</p>
        {{if .Error}}<p class="form-error" role="alert">{{.Error}}</p>{{end}}
        <form method="post" action="` + forgotPasswordPath + `">
          <div class="field"><label for="reset-login">{{.Text.Login}}</label><input id="reset-login" name="login" type="text" maxlength="254" required autocomplete="username" autocapitalize="off" spellcheck="false" autofocus></div>
          <button class="submit-button" type="submit">{{.Text.Send}}</button>
        </form>
        <p class="field-hint"><a href="/login">{{.Text.Back}}</a></p>
      {{else if eq .State "sent"}}
        <h2 class="login-heading">{{.Text.SentTitle}}</h2>
        <p class="login-subtitle">{{.Text.SentBody}}</p>
        <a class="submit-button" style="display:grid;place-items:center;text-decoration:none" href="/login">{{.Text.Back}}</a>
      {{else if eq .State "form"}}
        <h2 class="login-heading">{{.Text.FormTitle}}</h2>
        <p class="login-subtitle">{{.Text.FormLead}} <strong>{{.Username}}</strong></p>
        {{if .Error}}<p class="form-error" role="alert">{{.Error}}</p>{{end}}
        <form method="post" action="` + resetPasswordPath + `">
          <input type="hidden" name="t" value="{{.Token}}">
          <input type="text" name="username" value="{{.Username}}" autocomplete="username" hidden>
          <div class="field"><label for="reset-password">{{.Text.Password}}</label><input id="reset-password" name="password" type="password" maxlength="256" required autocomplete="new-password" autofocus aria-describedby="reset-rules"><p class="field-hint" id="reset-rules">{{.Rules}}</p></div>
          <div class="field"><label for="reset-confirm">{{.Text.Confirm}}</label><input id="reset-confirm" name="confirm" type="password" maxlength="256" required autocomplete="new-password"></div>
          {{if .NeedsCode}}<div class="field"><label for="reset-code">{{.Text.Code}}</label><input id="reset-code" name="code" type="text" maxlength="16" required autocomplete="one-time-code" autocapitalize="off" spellcheck="false" aria-describedby="reset-code-hint"><p class="field-hint" id="reset-code-hint">{{.Text.CodeHint}}</p></div>{{end}}
          <button class="submit-button" type="submit">{{.Text.Submit}}</button>
        </form>
      {{else if eq .State "done"}}
        <h2 class="login-heading">{{.Text.DoneTitle}}</h2>
        <p class="login-subtitle">{{.Text.DoneBody}}</p>
        <a class="submit-button" style="display:grid;place-items:center;text-decoration:none" href="/login">{{.Text.SignIn}}</a>
      {{else if eq .State "unavailable"}}
        <h2 class="login-heading">{{.Text.UnavailableTitle}}</h2>
        <p class="login-subtitle">{{.Text.UnavailableBody}}</p>
      {{else}}
        <h2 class="login-heading">{{.Text.InvalidTitle}}</h2>
        <p class="login-subtitle">{{.Text.InvalidBody}}</p>
        <a class="submit-button" style="display:grid;place-items:center;text-decoration:none" href="/login">{{.Text.Back}}</a>
      {{end}}
    </div>
  </main>
</body>
</html>`
