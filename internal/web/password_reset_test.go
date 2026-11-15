package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func postForm(server http.Handler, path, body, origin string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	record := httptest.NewRecorder()
	server.ServeHTTP(record, request)
	return record
}

func TestForgotPasswordPageFailsClosedAndIsLimited(t *testing.T) {
	server := NewServer(NewTestServices())
	get := httptest.NewRecorder()
	server.ServeHTTP(get, httptest.NewRequest(http.MethodGet, forgotPasswordPath, nil))
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), `name="login"`) {
		t.Fatalf("GET status=%d", get.Code)
	}
	if record := postForm(server, forgotPasswordPath, "login=admin", "https://evil.example"); record.Code != http.StatusForbidden {
		t.Fatalf("cross-origin post status=%d", record.Code)
	}
	// The memory store has no reset links: the page says so instead of
	// pretending a mail went out.
	if record := postForm(server, forgotPasswordPath, "login=admin", ""); record.Code != http.StatusServiceUnavailable || strings.Contains(record.Body.String(), `name="login"`) {
		t.Fatalf("unsupported store status=%d", record.Code)
	}
	limited := false
	for i := 0; i < 20 && !limited; i++ {
		limited = postForm(server, forgotPasswordPath, "login=admin", "").Code == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("reset requests from one address are never limited")
	}
}

func TestResetPasswordPageKeepsTheTokenToItself(t *testing.T) {
	server := NewServer(NewTestServices())
	get := httptest.NewRecorder()
	server.ServeHTTP(get, httptest.NewRequest(http.MethodGet, resetPasswordPath+"?t="+url.QueryEscape(`"><script>x</script>`), nil))
	if policy := get.Header().Get("Referrer-Policy"); policy != "no-referrer" {
		t.Fatalf("token may leak through Referer: %q", policy)
	}
	if strings.Contains(get.Body.String(), "<script>x</script>") || strings.Contains(get.Body.String(), `name="password"`) {
		t.Fatalf("a link that cannot be checked shows the form or echoes the token: %d", get.Code)
	}
	if record := postForm(server, resetPasswordPath, "t=abc&password=x&confirm=x", "https://evil.example"); record.Code != http.StatusForbidden {
		t.Fatalf("cross-origin post status=%d", record.Code)
	}
	put := httptest.NewRecorder()
	server.ServeHTTP(put, httptest.NewRequest(http.MethodPut, resetPasswordPath, nil))
	if put.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT status=%d", put.Code)
	}
}

func TestLoginPageOffersEmailResetOnlyWithSystemMail(t *testing.T) {
	server := NewServer(NewTestServices())
	record := httptest.NewRecorder()
	server.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/login", nil))
	if strings.Contains(record.Body.String(), `href="`+forgotPasswordPath+`"`) {
		t.Fatal("the email reset is offered without system mail")
	}
}
