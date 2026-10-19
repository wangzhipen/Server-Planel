package web

import "net/http"

const httpSessionCookie = sessionCookie + "_http"

func (s *Server) sessionCookieName(request *http.Request) string {
	if s.secureCookie(request) {
		return sessionCookie
	}
	return httpSessionCookie
}

// Secure cookies cannot be overwritten by an HTTP response. Give HTTP its
// own browser cookie, then normalize it once before routing so API, account,
// terminal, file and desktop handlers all receive the same session token.
// Legacy HTTP cookies remain accepted until the next login. HTTPS never
// authenticates using the plain HTTP cookie, even when both are sent.
func (s *Server) sessionRequest(request *http.Request) *http.Request {
	if s.secureCookie(request) {
		return request
	}
	plain, err := request.Cookie(httpSessionCookie)
	if err != nil {
		return request
	}
	clone := request.Clone(request.Context())
	clone.Header.Del("Cookie")
	for _, cookie := range request.Cookies() {
		if cookie.Name != sessionCookie && cookie.Name != httpSessionCookie {
			clone.AddCookie(cookie)
		}
	}
	clone.AddCookie(&http.Cookie{Name: sessionCookie, Value: plain.Value})
	return clone
}
