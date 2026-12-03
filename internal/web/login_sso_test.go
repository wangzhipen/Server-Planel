package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/sso"
)

func TestSSOReturnPathStaysOnThePanel(t *testing.T) {
	cases := map[string]string{
		"/settings/security":       "/settings/security",
		"/servers?tab=1":           "/servers?tab=1",
		"":                         "/servers",
		"https://evil.example":     "/servers",
		"//evil.example/x":         "/servers",
		"/\\evil.example":          "/servers",
		"/login":                   "/servers",
		"/login/sso/oidc?reauth=1": "/servers",
		"/ok\r\nSet-Cookie: x=1":   "/servers",
		"javascript:alert(1)":      "/servers",
	}
	for input, want := range cases {
		if got := ssoReturnPath(input); got != want {
			t.Fatalf("ssoReturnPath(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSSOSettingsNeedARecentIdentityCheck(t *testing.T) {
	for _, item := range []struct{ path, method string }{
		{"/api/v8/settings/sso", http.MethodPut},
		{"/api/v8/settings/sso/test", http.MethodPost},
	} {
		if !reauthRequired(item.path, item.method) {
			t.Fatalf("%s %s must need a recent identity check", item.method, item.path)
		}
	}
	if reauthRequired("/api/v8/settings/sso", http.MethodGet) {
		t.Fatal("reading the settings needs no identity check")
	}
}

func TestSSOPagesOffWithoutConfiguration(t *testing.T) {
	services := NewTestServices()
	services.Settings = settings.NewService(gateStore{})
	services.SSO = sso.New(services.Settings, nil, nil)
	server := NewServer(services)

	page := httptest.NewRecorder()
	server.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/login", nil))
	if page.Code != http.StatusOK || strings.Contains(page.Body.String(), `id="sso-signin"`) {
		t.Fatalf("login page shows single sign-on while it is off: status=%d", page.Code)
	}

	start := httptest.NewRecorder()
	server.ServeHTTP(start, httptest.NewRequest(http.MethodGet, ssoStartPath, nil))
	if start.Code != http.StatusNotFound {
		t.Fatalf("start while off: status=%d", start.Code)
	}

	callback := httptest.NewRecorder()
	server.ServeHTTP(callback, httptest.NewRequest(http.MethodGet, ssoCallbackPath+"?state=x&code=y", nil))
	if callback.Code == http.StatusFound || len(callback.Result().Cookies()) > 1 {
		t.Fatalf("a callback with no flow must not sign in: status=%d cookies=%v", callback.Code, callback.Result().Cookies())
	}
	for _, cookie := range callback.Result().Cookies() {
		if cookie.Name != ssoFlowCookie || cookie.MaxAge >= 0 {
			t.Fatalf("unexpected cookie from a failed callback: %+v", cookie)
		}
	}

	confirm := httptest.NewRecorder()
	server.ServeHTTP(confirm, httptest.NewRequest(http.MethodGet, ssoConfirmPath+"?code=nothing", nil))
	if confirm.Code == http.StatusFound && !strings.HasPrefix(confirm.Header().Get("Location"), "/login") {
		t.Fatalf("confirm without a session went to %q", confirm.Header().Get("Location"))
	}
}

func TestSSOStatusIsOffWhenUnsupported(t *testing.T) {
	// The memory auth store cannot link outside identities, so even a
	// saved configuration leaves the local sign-in as the only way in.
	services := NewTestServices()
	store := gateStore{}
	services.Settings = settings.NewService(store)
	seal := func(value string) (string, error) { return "s:" + value, nil }
	open := func(value string) (string, error) { return strings.TrimPrefix(value, "s:"), nil }
	services.SSO = sso.New(services.Settings, seal, open)
	if _, err := services.SSO.Save(context.Background(), sso.Config{OIDC: sso.OIDCConfig{Enabled: true, Issuer: "https://idp.example.com", ClientID: "panel"}}); err != nil {
		t.Fatal(err)
	}
	server := NewServer(services)
	start := httptest.NewRecorder()
	server.ServeHTTP(start, httptest.NewRequest(http.MethodGet, ssoStartPath, nil))
	if start.Code != http.StatusNotFound {
		t.Fatalf("single sign-on started on a store that cannot link accounts: status=%d", start.Code)
	}
	page := httptest.NewRecorder()
	server.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/login", nil))
	if strings.Contains(page.Body.String(), `id="sso-signin"`) {
		t.Fatal("login page offers single sign-on on a store that cannot link accounts")
	}
}
