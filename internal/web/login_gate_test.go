package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

type gateStore map[string]string

func (m gateStore) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := m[key]
	return value, ok, nil
}

func (m gateStore) SetMany(_ context.Context, values map[string]string) error {
	for key, value := range values {
		m[key] = value
	}
	return nil
}

func gateServer(t *testing.T, networks []string, entrance string) *Server {
	t.Helper()
	services := NewTestServices()
	services.Settings = settings.NewService(gateStore{})
	policy := auth.DefaultPolicy()
	policy.AllowedNetworks, policy.EntrancePath = networks, entrance
	if _, err := services.Settings.SaveSecurityPolicy(context.Background(), policy); err != nil {
		t.Fatal(err)
	}
	return NewServer(services)
}

func get(server http.Handler, path, address string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "http://panel.example"+path, nil)
	request.RemoteAddr = address + ":40000"
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	return recorder
}

func TestSignInPageHiddenOutsideTheAllowlist(t *testing.T) {
	server := gateServer(t, []string{"203.0.113.0/24"}, "")
	if code := get(server, "/login", "198.51.100.9").Code; code != http.StatusNotFound {
		t.Fatalf("outside the allowlist: %d, want 404", code)
	}
	if code := get(server, "/login/qr/start", "198.51.100.9").Code; code != http.StatusNotFound {
		t.Fatalf("QR sign-in outside the allowlist: %d, want 404", code)
	}
	if code := get(server, "/login", "203.0.113.20").Code; code != http.StatusOK {
		t.Fatalf("inside the allowlist: %d, want 200", code)
	}
	if code := get(server, "/login", "127.0.0.1").Code; code != http.StatusOK {
		t.Fatalf("this machine is always allowed: %d", code)
	}
}

func TestSecureEntrance(t *testing.T) {
	server := gateServer(t, nil, "/ops-7f3k2")
	if code := get(server, "/login", "198.51.100.9").Code; code != http.StatusNotFound {
		t.Fatalf("before the entrance: %d, want 404", code)
	}
	for _, item := range get(server, "/ops-wrong", "198.51.100.9").Result().Cookies() {
		if item.Name == entranceCookie {
			t.Fatal("a wrong entrance must not open the sign-in page")
		}
	}
	opened := get(server, "/ops-7f3k2", "198.51.100.9")
	if opened.Code != http.StatusFound || opened.Header().Get("Location") != "/login" {
		t.Fatalf("the entrance must send the browser to /login: %d %q", opened.Code, opened.Header().Get("Location"))
	}
	var cookie *http.Cookie
	for _, item := range opened.Result().Cookies() {
		if item.Name == entranceCookie {
			cookie = item
		}
	}
	if cookie == nil || !cookie.HttpOnly {
		t.Fatal("the entrance must set an HttpOnly cookie")
	}
	if code := get(server, "/login", "198.51.100.9", cookie).Code; code != http.StatusOK {
		t.Fatalf("after the entrance: %d, want 200", code)
	}
	forged := &http.Cookie{Name: entranceCookie, Value: entranceToken("/something-else")}
	if code := get(server, "/login", "198.51.100.9", forged).Code; code != http.StatusNotFound {
		t.Fatalf("a cookie for another entrance must not count: %d", code)
	}
}

func TestEntranceOutsideTheAllowlistIsHiddenToo(t *testing.T) {
	server := gateServer(t, []string{"203.0.113.0/24"}, "/ops-7f3k2")
	if code := get(server, "/ops-7f3k2", "198.51.100.9").Code; code != http.StatusNotFound {
		t.Fatalf("the entrance outside the allowlist: %d, want 404", code)
	}
}

func TestNoPolicyKeepsSignInOpen(t *testing.T) {
	services := NewTestServices()
	if code := get(NewServer(services), "/login", "198.51.100.9").Code; code != http.StatusOK {
		t.Fatalf("without settings the sign-in page must stay reachable: %d", code)
	}
}

func TestValidateEntrance(t *testing.T) {
	for _, bad := range []string{"ops", "/ab", "/api", "/login", "/app-panel", "/has space", "/a/b/c/d/e", "/" + strings.Repeat("a", 70)} {
		if auth.ValidateEntrance(bad) == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	for _, good := range []string{"", "/ops-7f3k2", "/My_Panel_2026"} {
		if err := auth.ValidateEntrance(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}
