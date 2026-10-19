package web

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHTTPSAndHTTPLoginUseIndependentCookies(t *testing.T) {
	services := NewTestServices()
	services.StaticFS = fstest.MapFS{"static/react/index.html": &fstest.MapFile{Data: []byte("<html>panel</html>")}}
	server := NewServer(services)
	login := func(secure bool) *http.Cookie {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://panel.example/login", strings.NewReader(validLoginForm(t).Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if secure {
			req.TLS = &tls.ConnectionState{}
		}
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || len(rec.Result().Cookies()) != 1 {
			t.Fatalf("login status=%d", rec.Code)
		}
		return rec.Result().Cookies()[0]
	}
	secure, plain := login(true), login(false)
	// Chromium refuses an HTTP Set-Cookie that overwrites an existing Secure
	// cookie with the same name/domain/path. The transport names must differ.
	if secure.Name == plain.Name || !secure.Secure || plain.Secure {
		t.Fatalf("HTTP cookie collides with HTTPS cookie: secure=%s plain=%s", secure.Name, plain.Name)
	}
	for _, path := range []string{"/app", "/api/v8/runtime", "/api/v8/features"} {
		req := httptest.NewRequest(http.MethodGet, "http://panel.example"+path, nil)
		req.AddCookie(plain)
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP session not recognized by %s: %d", path, rec.Code)
		}
	}
	logout := httptest.NewRequest(http.MethodPost, "http://panel.example/logout", nil)
	logout.AddCookie(plain)
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, logout)
	if rec.Code != http.StatusFound || len(rec.Result().Cookies()) != 1 || rec.Result().Cookies()[0].Name != plain.Name || rec.Result().Cookies()[0].MaxAge != -1 {
		t.Fatalf("HTTP logout did not expire its own cookie: %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "http://panel.example/api/v8/runtime", nil)
	req.AddCookie(plain)
	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("logged out HTTP session accepted: %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "https://panel.example/api/v8/runtime", nil)
	req.TLS = &tls.ConnectionState{}
	req.AddCookie(secure)
	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTPS session was affected by HTTP logout: %d", rec.Code)
	}
}

func TestHTTPSIgnoresPlainCookieAndHTTPPrefersNewSession(t *testing.T) {
	server := NewServer(NewTestServices())
	for _, path := range []string{"/api/v8/runtime", "/ws/v8/terminal", "/ws/v8/files", "/ws/v8/desktop/test", "/api/v8/account/profile"} {
		req := httptest.NewRequest(http.MethodGet, "http://panel.example"+path, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "legacy"})
		req.AddCookie(&http.Cookie{Name: httpSessionCookie, Value: "current"})
		got := server.sessionRequest(req)
		cookie, err := got.Cookie(sessionCookie)
		if err != nil || cookie.Value != "current" {
			t.Fatalf("%s did not receive current HTTP token", path)
		}
		original, _ := req.Cookie(sessionCookie)
		if original.Value != "legacy" {
			t.Fatal("original request was mutated")
		}
		req.TLS = &tls.ConnectionState{}
		cookie, err = server.sessionRequest(req).Cookie(sessionCookie)
		if err != nil || cookie.Value != "legacy" {
			t.Fatal("HTTP cookie overrode HTTPS session")
		}
	}
	req := httptest.NewRequest(http.MethodGet, "https://panel.example/api/v8/runtime", nil)
	req.TLS = &tls.ConnectionState{}
	req.AddCookie(&http.Cookie{Name: httpSessionCookie, Value: "plain-only"})
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("HTTPS accepted plain cookie: %d", rec.Code)
	}
}
