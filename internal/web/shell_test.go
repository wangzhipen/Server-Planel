package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

type fakeMonitoringCollector struct {
	sample monitoring.Sample
	user   hosts.User
	hostID string
}

func (f *fakeMonitoringCollector) Collect(_ context.Context, user hosts.User, hostID string) (monitoring.Sample, error) {
	f.user, f.hostID = user, hostID
	return f.sample, nil
}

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

func TestMonitoringCurrentRequiresSessionAndReturnsServerSample(t *testing.T) {
	services := NewTestServices()
	collector := &fakeMonitoringCollector{sample: monitoring.Sample{Hostname: "vm-01", ProcessCount: 7}}
	services.Monitor = collector
	server := NewServer(services)
	unauthenticated := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/host-1/monitor/current", nil)
	unauthenticatedResponse := httptest.NewRecorder()
	server.ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated monitor response = %d", unauthenticatedResponse.Code)
	}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/host-1/monitor/current", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "vm-01") || collector.user.ID != "admin-1" || collector.hostID != "host-1" {
		t.Fatalf("monitor response = %d %s, collector = %#v", response.Code, response.Body.String(), collector)
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body["success"] != true {
		t.Fatalf("monitor JSON = %#v, %v", body, err)
	}
}

func TestMonitorPageRendersTheSameServerSample(t *testing.T) {
	services := NewTestServices()
	services.Monitor = &fakeMonitoringCollector{sample: monitoring.Sample{Hostname: "vm-01", ProcessCount: 7, CPU: monitoring.CPUSample{Usage: 12.5}, Memory: monitoring.MemorySample{Usage: 50}}}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/monitor?host=host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "12.5%") || !strings.Contains(response.Body.String(), ">7<") {
		t.Fatalf("monitor page response = %d %s", response.Code, response.Body.String())
	}
}

func TestTerminalPageLoadsThinXtermRuntimeForSelectedHost(t *testing.T) {
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/terminal?host=host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "/static/js/terminal-runtime-clean.js") || !strings.Contains(response.Body.String(), "data-host-id=\"host-1\"") {
		t.Fatalf("terminal page response = %d %s", response.Code, response.Body.String())
	}
}

func NewTestServices() Services {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	return Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "演示主机", Address: "192.168.64.125", Enabled: true}), nil), StaticDir: filepath.Join("web", "static")}
}
