package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestLoginSetsStrictHttpOnlySessionCookie(t *testing.T) {
	services := NewTestServices()
	services.SecureCookies = true
	server := NewServer(services)

	form := url.Values{"username": {"admin"}, "password": {"correct-password"}}
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)

	if response.Code != http.StatusFound || response.Header().Get("Location") != "/servers" {
		t.Fatalf("login response = %d %q", response.Code, response.Header().Get("Location"))
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("login cookies = %#v", cookies)
	}
	cookie := cookies[0]
	if cookie.Name != sessionCookie || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Value == "" {
		t.Fatalf("session cookie does not meet security contract: %#v", cookie)
	}
}

func TestLoginRejectsOversizedFormBody(t *testing.T) {
	server := NewServer(NewTestServices())
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=admin&password="+strings.Repeat("x", 9<<10)))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("oversized login response = %d", response.Code)
	}
}

func TestValidateStaticDirRequiresDirectory(t *testing.T) {
	directory := t.TempDir()
	if err := ValidateStaticDir(directory); err != nil {
		t.Fatalf("directory should be valid: %v", err)
	}
	if err := ValidateStaticDir(filepath.Join(directory, "missing")); err == nil {
		t.Fatal("missing static directory must fail validation")
	}
}

func TestShellRedirectsUnauthenticatedUsersAndRendersSelectedHost(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	request := httptest.NewRequest(http.MethodGet, "/servers", nil)
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusFound || response.Header().Get("Location") != "/login" {
		t.Fatalf("unauthenticated response = %d %q", response.Code, response.Header().Get("Location"))
	}

	session, _, err := services.Auth.Login(request.Context(), "admin", "correct-password")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	cookie := &http.Cookie{Name: sessionCookie, Value: session.Token}
	request = httptest.NewRequest(http.MethodGet, "/servers?host=host-1", nil)
	request.AddCookie(cookie)
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "演示主机") {
		t.Fatalf("shell response = %d %s", response.Code, response.Body.String())
	}
}

func NewTestServices() Services {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	return Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "演示主机", Address: "192.168.64.125", Enabled: true}), nil), StaticDir: filepath.Join("web", "static")}
}
