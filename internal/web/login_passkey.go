package web

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/security"
)

// Passkey sign-in (account plan A7). The sign-in page asks
// /login/passkey/begin for options, the browser asks the authenticator, and
// /login/passkey/finish checks the answer and sets the session cookie. Both
// sit behind the sign-in gate (address allowlist, secure entrance), take
// JSON from this origin only, and share a per-address rate limit.

//go:embed loginassets/passkey.js
var passkeyScript []byte

func (s *Server) passkeyLoginScript(writer http.ResponseWriter, _ *http.Request) {
	writer.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = writer.Write(passkeyScript)
}

// passkeyRP is the relying party this request reached.
func (s *Server) passkeyRP(request *http.Request) (auth.PasskeyRP, error) {
	return auth.PasskeyRPFor(s.panelBaseURL(request))
}

// passkeyOffered: the sign-in page shows the passkey button.
func (s *Server) passkeyOffered(request *http.Request) bool {
	if s.services.Auth == nil || !s.services.Auth.PasskeysSupported() || s.services.Auth.Policy(request.Context()).PasskeySignInDisabled {
		return false
	}
	_, err := s.passkeyRP(request)
	return err == nil
}

// passkeyMFAOffered: the two-factor step shows "use a passkey instead".
func (s *Server) passkeyMFAOffered(request *http.Request, pendingToken string) bool {
	if s.services.Auth == nil || pendingToken == "" {
		return false
	}
	if _, err := s.passkeyRP(request); err != nil {
		return false
	}
	return s.services.Auth.PendingHasPasskeys(request.Context(), pendingToken, s.services.ProxyPolicy.ClientAddress(request))
}

func writePasskeyJSON(writer http.ResponseWriter, status int, body map[string]any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(body)
}

// passkeyRequest reads a JSON body posted from this origin, or answers.
func (s *Server) passkeyRequest(writer http.ResponseWriter, request *http.Request, prefix string, into any) bool {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return false
	}
	// JSON from this origin only: a form on another site can send neither.
	if request.Header.Get("Content-Type") != "application/json" || request.Header.Get("Origin") == "" || !sameOriginPost(request) {
		http.Error(writer, "invalid request", http.StatusForbidden)
		return false
	}
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	if s.loginRateLimit != nil && !s.loginRateLimit.AllowKey(request, prefix+clientAddress) {
		writePasskeyJSON(writer, http.StatusTooManyRequests, map[string]any{"success": false, "message": s.passkeyText(request, "busy")})
		return false
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 64<<10)
	if err := json.NewDecoder(request.Body).Decode(into); err != nil {
		writePasskeyJSON(writer, http.StatusBadRequest, map[string]any{"success": false, "message": s.passkeyText(request, "failed")})
		return false
	}
	if s.services.Auth == nil {
		writePasskeyJSON(writer, http.StatusServiceUnavailable, map[string]any{"success": false, "message": s.passkeyText(request, "unavailable")})
		return false
	}
	return true
}

var passkeyTexts = map[string][2]string{
	"busy":        {"请求过于频繁，请稍后再试。", "Too many requests; please try again later."},
	"failed":      {"Passkey 登录失败，请重试或改用密码。", "Passkey sign-in failed. Try again or use your password."},
	"unavailable": {"现在无法使用 Passkey 登录。", "Passkey sign-in is unavailable right now."},
	"denied":      {"当前网络地址不在允许登录的范围内，请联系管理员。", "Your network address is not allowed to sign in; ask your administrator."},
	"locked":      {"账号已被临时锁定，请稍后再试或联系管理员解锁。", "The account is locked for now; try later or ask an administrator."},
	"expired":     {"两步验证已过期，请重新输入账号和密码。", "The two-factor step expired; enter your username and password again."},
	"disabled":    {"安全策略不允许只用 Passkey 登录，请先输入密码。", "The security policy needs your password first."},
}

func (s *Server) passkeyText(request *http.Request, key string) string {
	if pageLanguage(request) == "en" {
		return passkeyTexts[key][1]
	}
	return passkeyTexts[key][0]
}

func (s *Server) passkeyLoginBegin(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		MFAToken string `json:"mfaToken"`
	}
	if !s.passkeyRequest(writer, request, "passkey:", &input) {
		return
	}
	rp, err := s.passkeyRP(request)
	if err != nil {
		writePasskeyJSON(writer, http.StatusConflict, map[string]any{"success": false, "message": s.passkeyText(request, "unavailable")})
		return
	}
	options, ceremony, err := s.services.Auth.BeginPasskeySignIn(request.Context(), rp, input.MFAToken, s.services.ProxyPolicy.ClientAddress(request))
	switch {
	case err == nil:
		writePasskeyJSON(writer, http.StatusOK, map[string]any{"success": true, "ceremony": ceremony, "options": options})
	case errors.Is(err, auth.ErrPasskeyDisabled):
		writePasskeyJSON(writer, http.StatusForbidden, map[string]any{"success": false, "message": s.passkeyText(request, "disabled")})
	case errors.Is(err, auth.ErrUnauthorized):
		writePasskeyJSON(writer, http.StatusUnauthorized, map[string]any{"success": false, "message": s.passkeyText(request, "expired")})
	default:
		writePasskeyJSON(writer, http.StatusBadRequest, map[string]any{"success": false, "message": s.passkeyText(request, "failed")})
	}
}

func (s *Server) passkeyLoginFinish(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Ceremony   string          `json:"ceremony"`
		MFAToken   string          `json:"mfaToken"`
		Remember   bool            `json:"remember"`
		Credential json.RawMessage `json:"credential"`
	}
	if !s.passkeyRequest(writer, request, "passkey:", &input) {
		return
	}
	ctx := request.Context()
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	rp, err := s.passkeyRP(request)
	if err != nil {
		writePasskeyJSON(writer, http.StatusConflict, map[string]any{"success": false, "message": s.passkeyText(request, "unavailable")})
		return
	}
	session, user, err := s.services.Auth.FinishPasskeySignIn(ctx, rp, input.Ceremony, input.MFAToken, input.Credential, clientAddress, request.UserAgent())
	unknown := auth.User{ID: "unknown", Role: "unknown"}
	observe := func(userID string, success bool, reason string) {
		if s.services.Security != nil {
			s.services.Security.ObserveLogin(ctx, security.LoginObservation{UserID: userID, Username: user.Username, IP: clientAddress, UserAgent: request.UserAgent(), Success: success, Reason: reason})
		}
	}
	how := "passkey"
	if input.MFAToken != "" {
		how = "two-factor, passkey"
	}
	switch {
	case err == nil:
	case errors.Is(err, auth.ErrAddressDenied):
		s.recordAudit(ctx, unknown, "auth.login", "", clientAddress, "failed", "address not allowed ("+how+")")
		observe("", false, "denied")
		writePasskeyJSON(writer, http.StatusForbidden, map[string]any{"success": false, "message": s.passkeyText(request, "denied")})
		return
	case errors.Is(err, auth.ErrLocked):
		s.recordAudit(ctx, unknown, "auth.login", "", clientAddress, "failed", "account locked ("+how+")")
		observe("", false, "locked")
		writePasskeyJSON(writer, http.StatusForbidden, map[string]any{"success": false, "message": s.passkeyText(request, "locked")})
		return
	case errors.Is(err, auth.ErrPasskeyDisabled):
		writePasskeyJSON(writer, http.StatusForbidden, map[string]any{"success": false, "message": s.passkeyText(request, "disabled")})
		return
	case errors.Is(err, auth.ErrUnauthorized) && input.MFAToken != "":
		writePasskeyJSON(writer, http.StatusUnauthorized, map[string]any{"success": false, "message": s.passkeyText(request, "expired")})
		return
	default:
		s.recordAudit(ctx, unknown, "auth.login", "", clientAddress, "failed", "passkey not accepted ("+how+")")
		observe("", false, "passkey")
		writePasskeyJSON(writer, http.StatusUnauthorized, map[string]any{"success": false, "message": s.passkeyText(request, "failed")})
		return
	}
	s.recordAudit(ctx, user, "auth.login", "", clientAddress, "success", "login succeeded ("+how+")")
	observe(user.ID, true, "")
	s.signedIn(request, user, clientAddress, -1)
	s.setSessionCookie(writer, request, session, input.Remember && !s.loginSettings(request).RememberDisabled)
	writePasskeyJSON(writer, http.StatusOK, map[string]any{"success": true, "redirect": "/servers"})
}
