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
	request = httptest.NewRequest(http.MethodGet, "/api/v6/hosts/other/metadata", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("unauthorized metadata=%d", response.Code)
	}
}
