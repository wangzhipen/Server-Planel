package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestV8HostsAPIRequiresAuthAndRetiresOldTransport(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	unauthenticated := httptest.NewRecorder()
	server.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/api/v8/hosts", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("v8 unauthenticated=%d body=%s", unauthenticated.Code, unauthenticated.Body.String())
	}

	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/hosts", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(record, request)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), "host-1") {
		t.Fatalf("v8 hosts status=%d body=%s", record.Code, record.Body.String())
	}
	retired := httptest.NewRecorder()
	server.ServeHTTP(retired, httptest.NewRequest(http.MethodGet, "/api/v4/hosts", nil))
	if retired.Code != http.StatusGone {
		t.Fatalf("retired transport status=%d body=%s", retired.Code, retired.Body.String())
	}
	for _, path := range []string{"/ws/agent", "/ws/v4/terminal", "/ws/v6/terminal", "/ws/v7/terminal", "/ws/legacy/terminal", "/api/legacy/hosts", "/static/js/app.js"} {
		gone := httptest.NewRecorder()
		server.ServeHTTP(gone, httptest.NewRequest(http.MethodGet, path, nil))
		if gone.Code != http.StatusGone {
			t.Fatalf("retired endpoint %s status=%d body=%s", path, gone.Code, gone.Body.String())
		}
	}
}

func TestV8HostsAPIDeniesMemberOutsideAssignedHost(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "member-1", Username: "member-1", Role: "member", Password: "member-password", Enabled: true})
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "演示主机", Address: "192.168.64.125", Enabled: true})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(repository, map[string][]string{}), HostManager: hosts.NewService(repository), StaticDir: filepath.Join("web", "static")}
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "member-1", "member-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/hosts/host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(record, request)
	if record.Code != http.StatusForbidden {
		t.Fatalf("member status=%d body=%s", record.Code, record.Body.String())
	}
}

func TestV8SessionIsAuthorizedByGateway(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/session", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(record, request)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"success":true`) || !strings.Contains(record.Body.String(), `"id":"admin-1"`) {
		t.Fatalf("session status=%d body=%s", record.Code, record.Body.String())
	}
}

func TestV8ContractRoutesHaveGatewayPolicy(t *testing.T) {
	for _, route := range generated.Routes() {
		path := strings.ReplaceAll(route.Path, "{hostId}", "host-1")
		path = strings.ReplaceAll(path, "{serviceName}", "service")
		path = strings.ReplaceAll(path, "{providerId}", "provider-1")
		path = strings.ReplaceAll(path, "{conversationId}", "conversation-1")
		path = strings.ReplaceAll(path, "{connectorId}", "connector-1")
		path = strings.ReplaceAll(path, "{pluginId}", "plugin-1")
		path = strings.ReplaceAll(path, "{taskId}", "task-1")
		if permission, ok := v8RoutePermission(path, route.Method); !ok || permission != route.Permission {
			t.Errorf("route %s %s policy=(%q,%v), contract permission=%q", route.Method, route.Path, permission, ok, route.Permission)
		}
	}
}

func TestV8HostCreateUsesBackendGeneratedID(t *testing.T) {
	repository := hosts.NewMemoryRepository()
	services := NewTestServices()
	services.Hosts = hosts.NewAccessResolver(repository, nil)
	services.HostManager = hosts.NewService(repository)
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/hosts", strings.NewReader(`{"name":"Agent","address":"192.0.2.20","connectionMode":"agent"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(record, request)
	if record.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", record.Code, record.Body.String())
	}
	items, err := services.Hosts.AccessibleHosts(hosts.User{ID: "admin", Role: "admin"})
	if err != nil || len(items) != 1 || !strings.HasPrefix(items[0].ID, "host-") {
		t.Fatalf("created hosts=%+v err=%v", items, err)
	}
}

func TestV8HostCreateRejectsDuplicateExplicitID(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "host-dup", Name: "Existing", Address: "192.0.2.20", Enabled: true})
	services := NewTestServices()
	services.Hosts = hosts.NewAccessResolver(repository, nil)
	services.HostManager = hosts.NewService(repository)
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/hosts", strings.NewReader(`{"id":"host-dup","name":"Duplicate","address":"192.0.2.21","connectionMode":"agent"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	server.ServeHTTP(record, request)
	if record.Code != http.StatusConflict {
		t.Fatalf("duplicate create status=%d body=%s", record.Code, record.Body.String())
	}
}
