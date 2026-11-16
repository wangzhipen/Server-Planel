package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func postPasskey(server http.Handler, path, body, origin, contentType string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Host = "example.com"
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	record := httptest.NewRecorder()
	server.ServeHTTP(record, request)
	return record
}

func TestPasskeySignInRefusesOtherSitesAndFailsClosed(t *testing.T) {
	server := NewServer(NewTestServices())
	for _, item := range []struct{ origin, contentType string }{
		{"https://evil.example", "application/json"},
		{"", "application/json"},
		{"http://example.com", "application/x-www-form-urlencoded"},
	} {
		if record := postPasskey(server, "/login/passkey/begin", `{}`, item.origin, item.contentType); record.Code != http.StatusForbidden {
			t.Fatalf("%+v: status=%d", item, record.Code)
		}
	}
	get := httptest.NewRecorder()
	server.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/login/passkey/finish", nil))
	if get.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status=%d", get.Code)
	}
	// Plain HTTP on a domain: browsers refuse passkeys, so the panel does too.
	record := postPasskey(server, "/login/passkey/begin", `{}`, "http://example.com", "application/json")
	if record.Code != http.StatusConflict || !strings.Contains(record.Body.String(), `"success":false`) {
		t.Fatalf("plain HTTP status=%d body=%s", record.Code, record.Body.String())
	}
	if record := postPasskey(server, "/login/passkey/finish", `{"ceremony":"x","credential":{}}`, "http://example.com", "application/json"); record.Code == http.StatusOK || strings.Contains(record.Header().Get("Set-Cookie"), "session") {
		t.Fatalf("an unchecked answer signed in: %d", record.Code)
	}
	limited := false
	for i := 0; i < 40 && !limited; i++ {
		limited = postPasskey(server, "/login/passkey/begin", `{}`, "http://example.com", "application/json").Code == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("passkey requests from one address are never limited")
	}
}

func TestLoginPageOffersPasskeysOnlyWhereTheyWork(t *testing.T) {
	server := NewServer(NewTestServices())
	record := httptest.NewRecorder()
	server.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/login", nil))
	if strings.Contains(record.Body.String(), `id="passkey-signin"`) || strings.Contains(record.Body.String(), "/login/passkey.js") {
		t.Fatal("passkeys are offered where the store or address cannot support them")
	}
	script := httptest.NewRecorder()
	server.ServeHTTP(script, httptest.NewRequest(http.MethodGet, "/login/passkey.js", nil))
	if script.Code != http.StatusOK || !strings.Contains(script.Header().Get("Content-Type"), "javascript") || !strings.Contains(script.Body.String(), "/login/passkey/finish") {
		t.Fatalf("script status=%d", script.Code)
	}
}
