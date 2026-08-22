package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/automation"
	"github.com/dapenginfo/server-panel-v4/internal/hostmeta"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/license"
)

func TestV6PluginAndHostGroupAPIsEnforceAdminMutations(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	repo := hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "Host 1", Address: "192.0.2.1", ConnectionMode: "agent", Enabled: true})
	access := hosts.NewAccessResolver(repo, map[string][]string{"member": {"host-1"}})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: access, HostMeta: hostmeta.NewService(nil)}
	adminSession, _, err := services.Auth.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	memberSession, _, err := services.Auth.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(services)
	request := httptest.NewRequest(http.MethodPost, "/api/v6/host-groups", strings.NewReader(`{"kind":"group","name":"生产","description":"prod"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminSession.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("admin group create=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodPost, "/api/v6/host-groups", strings.NewReader(`{"kind":"group","name":"blocked"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("member group create=%d", response.Code)
	}
	groups, err := services.HostMeta.Groups(context.Background())
	if err != nil || len(groups) != 1 {
		t.Fatalf("groups=%#v err=%v", groups, err)
	}
	request = httptest.NewRequest(http.MethodPatch, "/api/v6/hosts/host-1/metadata", strings.NewReader(`{"groupId":"`+groups[0].ID+`","tagIds":[]}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("admin metadata bind=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v6/hosts/host-1/metadata", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"hostId":"host-1"`) {
		t.Fatalf("member metadata=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v6/host-groups", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"name":"生产"`) {
		t.Fatalf("member host groups=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodPost, "/api/v7/plugins", strings.NewReader(`{"id":"metrics","name":"Metrics","version":"1.0","author":"Community","builtIn":true}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusCreated || strings.Contains(response.Body.String(), `"builtIn":true`) {
		t.Fatalf("plugin install=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodPatch, "/api/v7/plugins/metrics", strings.NewReader(`{"version":"1.1"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"version":"1.1"`) {
		t.Fatalf("plugin upgrade=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodDelete, "/api/v7/plugins/metrics", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("plugin uninstall=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v6/hosts/other/metadata", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("unauthorized metadata=%d", response.Code)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v7/plugins/not-a-plugin", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("unknown plugin detail=%d %s", response.Code, response.Body.String())
	}
}

func TestV7AutomationAPIRequiresAdminForMutation(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	repo := hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "Host 1", Address: "192.0.2.1", ConnectionMode: "agent", Enabled: true})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(repo, map[string][]string{"member": {"host-1"}})}
	adminSession, _, err := services.Auth.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	memberSession, _, err := services.Auth.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(services)
	body := `{"name":"manual health","trigger":"manual","enabled":true,"actions":[{"type":"health_check","hostId":"host-1"}]}`
	request := httptest.NewRequest(http.MethodPost, "/api/v7/automation", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("member automation create=%d", response.Code)
	}
	request = httptest.NewRequest(http.MethodPost, "/api/v7/automation", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("admin automation create=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v7/automation", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"manual health"`) {
		t.Fatalf("member automation list=%d %s", response.Code, response.Body.String())
	}
}

func TestV7AutomationMemberCannotRunGlobalBackup(t *testing.T) {
	server := NewServer(Services{})
	if err := server.authorizeAutomationWorkflow(auth.User{ID: "member", Role: "member"}, automation.Workflow{Actions: []automation.Action{{Type: "backup", Target: "database"}}}); err == nil {
		t.Fatal("member was allowed to authorize global backup")
	}
}

type v7LicenseStore struct{ item license.License }

func (s *v7LicenseStore) Get(context.Context) (license.License, error) { return s.item, nil }
func (s *v7LicenseStore) Save(_ context.Context, item license.License) error {
	s.item = item
	return nil
}
func (s *v7LicenseStore) Delete(context.Context) error { s.item = license.License{}; return nil }

func TestV7FeatureGateIsEnforcedByLicenseService(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	session, _, err := authService.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	licenseStore := &v7LicenseStore{item: license.License{Version: "v7", Edition: "community", ExpiresAt: time.Now().Add(time.Hour), MaxAgents: 1, MaxUsers: 1}}
	server := NewServer(Services{Auth: authService, License: license.NewService(licenseStore)})
	request := httptest.NewRequest(http.MethodPost, "/api/v7/plugins", strings.NewReader(`{"id":"metrics","name":"Metrics","version":"1"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("community plugin mutation=%d %s", response.Code, response.Body.String())
	}
}
