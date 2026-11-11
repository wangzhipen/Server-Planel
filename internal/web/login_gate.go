package web

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

// entranceCookie marks a browser that opened the secure entrance.
const entranceCookie = "sp_entrance"

func entranceToken(path string) string {
	sum := sha256.Sum256([]byte("server-panel-entrance:" + path))
	return hex.EncodeToString(sum[:16])
}

// signInPolicy is the saved sign-in policy, or the defaults when settings are
// unavailable (a broken setting must never lock everyone out).
func (s *Server) signInPolicy(request *http.Request) auth.Policy {
	if s.services.Settings == nil {
		return auth.DefaultPolicy()
	}
	policy, err := s.services.Settings.SecurityPolicy(request.Context())
	if err != nil {
		return auth.DefaultPolicy()
	}
	return policy
}

// openEntrance answers the secure entrance path: it remembers the browser
// and sends it to the sign-in page. It reports whether it answered.
func (s *Server) openEntrance(writer http.ResponseWriter, request *http.Request) bool {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		return false
	}
	path := strings.TrimRight(request.URL.Path, "/")
	// Only a path shaped like an entrance costs a settings read.
	if path == "" || auth.ValidateEntrance(path) != nil {
		return false
	}
	policy := s.signInPolicy(request)
	if policy.EntrancePath == "" || path != policy.EntrancePath {
		return false
	}
	if !policy.AddressAllowed(s.services.ProxyPolicy.ClientAddress(request)) {
		http.NotFound(writer, request)
		return true
	}
	http.SetCookie(writer, &http.Cookie{Name: entranceCookie, Value: entranceToken(policy.EntrancePath), Path: "/", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteLaxMode, MaxAge: 30 * 24 * 3600})
	http.Redirect(writer, request, "/login", http.StatusFound)
	return true
}

// signInGate hides the sign-in endpoints with a plain 404 from addresses
// outside the allowlist and, when a secure entrance is set, from browsers
// that have not opened it. A browser already signed in passes.
func (s *Server) signInGate(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if !s.signInVisible(request) {
			http.NotFound(writer, request)
			return
		}
		next(writer, request)
	}
}

func (s *Server) signInVisible(request *http.Request) bool {
	policy := s.signInPolicy(request)
	if !policy.AddressAllowed(s.services.ProxyPolicy.ClientAddress(request)) {
		return false
	}
	if policy.EntrancePath == "" {
		return true
	}
	if cookie, err := request.Cookie(entranceCookie); err == nil && cookie.Value == entranceToken(policy.EntrancePath) {
		return true
	}
	if cookie, err := request.Cookie(sessionCookie); err == nil && s.services.Auth != nil {
		if _, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value); err == nil {
			return true
		}
	}
	return false
}
