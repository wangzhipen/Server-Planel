package web

// Browser sign-in and sign-out with the panel session cookie.

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
)

func (s *Server) login(writer http.ResponseWriter, request *http.Request) {
	if request.Method == http.MethodGet {
		if s.setupNeeded(request.Context()) {
			http.Redirect(writer, request, setupPath, http.StatusFound)
			return
		}
		// ?preview=1 shows the page to a signed-in administrator checking the
		// Settings → Security sign-in page options.
		if cookie, err := request.Cookie(sessionCookie); err == nil && request.URL.Query().Get("preview") != "1" {
			if _, userErr := s.services.Auth.CurrentUser(request.Context(), cookie.Value); userErr == nil {
				http.Redirect(writer, request, "/servers", http.StatusFound)
				return
			}
		}
		s.renderLoginPage(writer, request, http.StatusOK, "", "")
		return
	}
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 8<<10)
	if err := request.ParseForm(); err != nil {
		http.Error(writer, "登录请求无效", http.StatusBadRequest)
		return
	}
	username := request.FormValue("username")
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	if s.loginRateLimit != nil && !s.loginRateLimit.AllowKey(request, "login:"+clientAddress) {
		s.renderLoginPage(writer, request, http.StatusTooManyRequests, username, "登录请求过于频繁，请稍后重试。")
		return
	}
	unknown := auth.User{ID: "unknown", Username: username, Role: "unknown"}
	observe := func(userID string, success bool, reason string) {
		if s.services.Security != nil {
			s.services.Security.ObserveLogin(request.Context(), security.LoginObservation{Username: username, UserID: userID, IP: clientAddress, UserAgent: request.UserAgent(), DeviceID: request.FormValue("fp"), Success: success, Reason: reason})
		}
	}
	if pending := request.FormValue("mfa_token"); pending != "" {
		session, user, err := s.services.Auth.CompleteMFA(request.Context(), pending, request.FormValue("code"), clientAddress)
		switch {
		case errors.Is(err, auth.ErrInvalidCode):
			s.recordAudit(request.Context(), unknown, "auth.mfa", "", clientAddress, "failed", "invalid one-time code")
			observe("", false, "mfa")
			s.renderLogin(writer, request, http.StatusUnauthorized, loginPageData{Username: username, MFAToken: pending, Remember: request.FormValue("remember") == "1", CredentialError: "验证码或恢复码不正确，请重新输入。"})
			return
		case errors.Is(err, auth.ErrLocked):
			s.recordAudit(request.Context(), unknown, "auth.login", "", clientAddress, "failed", "account locked")
			observe("", false, "locked")
			s.notifySecurity("账号已锁定 / Account locked", "用户 "+username+" 因多次登录失败被临时锁定，来源地址 "+clientAddress)
			s.renderLoginPage(writer, request, http.StatusForbidden, username, "多次验证失败，账号已被临时锁定，请稍后再试或联系管理员解锁。")
			return
		case err != nil:
			s.renderLoginPage(writer, request, http.StatusUnauthorized, username, "两步验证已过期，请重新输入账号和密码。")
			return
		}
		if auth.IsRecoveryCode(request.FormValue("code")) {
			left, _ := s.services.Auth.RecoveryCodesLeft(request.Context(), user.ID)
			s.recordAudit(request.Context(), user, "auth.login", "", clientAddress, "success", fmt.Sprintf("login succeeded (recovery code; %d left)", left))
			observe(user.ID, true, "")
			s.signedIn(request, user, clientAddress, left)
			// The workspace says how many are left (components/recovery-notice).
			http.SetCookie(writer, &http.Cookie{Name: recoveryNoticeCookie, Value: strconv.Itoa(left), Path: "/", Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, MaxAge: 600})
			s.finishLogin(writer, request, session)
			return
		}
		s.recordAudit(request.Context(), user, "auth.login", "", clientAddress, "success", "login succeeded (two-factor)")
		observe(user.ID, true, "")
		s.signedIn(request, user, clientAddress, -1)
		s.finishLogin(writer, request, session)
		return
	}
	session, user, pending, err := s.services.Auth.SignIn(request.Context(), auth.LoginInput{Username: username, Password: request.FormValue("password"), ClientAddress: clientAddress, UserAgent: request.UserAgent()})
	switch {
	case errors.Is(err, auth.ErrMFARequired):
		s.renderLogin(writer, request, http.StatusOK, loginPageData{Username: user.Username, MFAToken: pending, Remember: request.FormValue("remember") == "1"})
		return
	case errors.Is(err, auth.ErrLocked):
		s.recordAudit(request.Context(), unknown, "auth.login", "", clientAddress, "failed", "account locked")
		observe("", false, "locked")
		s.notifySecurity("账号已锁定 / Account locked", "用户 "+username+" 因多次登录失败被临时锁定，来源地址 "+clientAddress)
		s.renderLoginPage(writer, request, http.StatusForbidden, username, "多次登录失败，账号已被临时锁定，请稍后再试或联系管理员解锁。")
		return
	case errors.Is(err, auth.ErrAddressDenied):
		s.recordAudit(request.Context(), unknown, "auth.login", "", clientAddress, "failed", "address not allowed")
		observe("", false, "denied")
		s.renderLoginPage(writer, request, http.StatusForbidden, username, "当前网络地址不在允许登录的范围内，请联系管理员。")
		return
	case errors.Is(err, auth.ErrDirectoryUnavailable):
		// Not counted as a wrong password; local accounts still sign in.
		s.recordAudit(request.Context(), unknown, "auth.login", "", clientAddress, "failed", "LDAP: directory unavailable")
		observe("", false, "directory")
		s.renderLoginPage(writer, request, http.StatusServiceUnavailable, username, "目录服务（LDAP）暂时连不上，请稍后再试；面板本地账号不受影响。")
		return
	case errors.Is(err, auth.ErrSSONoRole), errors.Is(err, auth.ErrSSONotProvisioned), errors.Is(err, auth.ErrSSOConflict):
		status, message, reason := ssoFailureMessage(err)
		s.recordAudit(request.Context(), unknown, "auth.login", "", clientAddress, "failed", "LDAP: "+reason)
		observe("", false, "directory")
		s.renderLoginPage(writer, request, status, username, message)
		return
	case err != nil:
		s.recordAudit(request.Context(), unknown, "auth.login", "", clientAddress, "failed", "authentication failed")
		observe("", false, "failed")
		s.renderLoginPage(writer, request, http.StatusUnauthorized, username, "用户名或密码错误，请检查账号和密码。")
		return
	}
	message := "login succeeded"
	if s.services.Auth.AuthSource(request.Context(), user.ID) == auth.ProviderLDAP {
		message = "login succeeded (LDAP)"
	}
	s.recordAudit(request.Context(), user, "auth.login", "", clientAddress, "success", message)
	observe(user.ID, true, "")
	s.signedIn(request, user, clientAddress, -1)
	s.finishLogin(writer, request, session)
}

func (s *Server) finishLogin(writer http.ResponseWriter, request *http.Request, session auth.Session) {
	// The server enforces the idle timeout and extends active sessions, so a
	// remembered cookie only needs the policy's longest lifetime (30 days);
	// tying it to the first expiry made browsers drop sessions still in use.
	// Without "keep me signed in" it lasts until the browser closes.
	remember := request.FormValue("remember") == "1" && !s.loginSettings(request).RememberDisabled
	s.setSessionCookie(writer, request, session, remember)
	http.Redirect(writer, request, "/servers", http.StatusFound)
}

func (s *Server) logout(writer http.ResponseWriter, request *http.Request) {
	if cookie, err := request.Cookie(sessionCookie); err == nil {
		if user, userErr := s.services.Auth.CurrentUser(request.Context(), cookie.Value); userErr == nil {
			s.recordAudit(request.Context(), user, "auth.logout", "", s.services.ProxyPolicy.ClientAddress(request), "success", "logout succeeded")
		}
		if err := s.services.Auth.Logout(request.Context(), cookie.Value); err != nil {
			http.Error(writer, "退出登录失败，请重试", http.StatusInternalServerError)
			return
		}
	}
	http.SetCookie(writer, &http.Cookie{Name: s.sessionCookieName(request), Value: "", Path: "/", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, MaxAge: -1})
	http.Redirect(writer, request, "/login", http.StatusFound)
}

func (s *Server) secureCookie(request *http.Request) bool {
	return s.services.ProxyPolicy.IsHTTPS(request)
}

// recoveryNoticeCookie carries, for a few minutes after a sign-in with a
// recovery code, how many codes are left; the workspace shows it once.
const recoveryNoticeCookie = "sp_recovery_left"

// signedIn tells the owner about a sign-in from a device the account has
// not used in 90 days, and about a recovery code used (account plan A5).
// recoveryLeft is negative when no recovery code was used.
func (s *Server) signedIn(request *http.Request, user auth.User, clientAddress string, recoveryLeft int) {
	ctx := request.Context()
	if recoveryLeft >= 0 {
		s.services.SecurityNotices.Notify(ctx, user.ID, user.Username, sysmail.EventRecoveryCodeUsed, clientAddress, strconv.Itoa(recoveryLeft))
	}
	if s.services.Auth.RememberDevice(ctx, user.ID, request.UserAgent(), clientAddress) {
		device := auth.BrowserFamily(request.UserAgent())
		s.recordAudit(ctx, user, "auth.login.new-device", "", clientAddress, "success", "sign-in from a new device: "+device+", "+auth.AddressNetwork(clientAddress))
		s.services.SecurityNotices.Notify(ctx, user.ID, user.Username, sysmail.EventNewSignIn, clientAddress, device)
	}
}
