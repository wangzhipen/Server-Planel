package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hostmeta"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestV74MultiHostOverviewAndPermissionIsolation(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	repo := hosts.NewMemoryRepository(
		hosts.Host{ID: "host-a", Name: "Host A", Address: "192.0.2.10", OS: "linux", ConnectionMode: "direct", Enabled: true},
		hosts.Host{ID: "host-b", Name: "Host B", Address: "192.0.2.11", OS: "linux", ConnectionMode: "direct", Enabled: true},
	)
	authService := auth.NewService(store, time.Hour)
	memberSession, _, _ := authService.Login(context.Background(), "member", "password")
	server := NewServer(Services{Auth: authService, Hosts: hosts.NewAccessResolver(repo, map[string][]string{"member": {"host-a"}}), HostMeta: hostmeta.NewService(nil)})
	request := httptest.NewRequest(http.MethodGet, "/api/v7/hosts/overview", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "host-b") || !strings.Contains(response.Body.String(), "host-a") {
		t.Fatalf("overview=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodPost, "/api/v7/hosts/batch", strings.NewReader(`{"hostIds":["host-a","host-b"],"action":"health_check"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("batch unauthorized=%d %s", response.Code, response.Body.String())
	}
}

func TestV74ApplicationManifestAndPluginContractEndpoints(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	session, _, _ := authService.Login(context.Background(), "admin", "password")
	server := NewServer(Services{Auth: authService, Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-a", Name: "Host A", Enabled: true}), nil)})
	request := httptest.NewRequest(http.MethodGet, "/api/v7/apps/manifests", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "uptime-kuma") || !strings.Contains(response.Body.String(), "minimumResources") {
		t.Fatalf("manifests=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodPost, "/api/v7/plugins", strings.NewReader(`{"id":"metrics","name":"Metrics","version":"1","capabilities":["monitoring"],"contract":{"uiEntry":"/plugins/metrics.js","features":["metrics"]}}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("plugin=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v7/plugins/metrics/contract", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "uiEntry") {
		t.Fatalf("contract=%d %s", response.Code, response.Body.String())
	}
}
