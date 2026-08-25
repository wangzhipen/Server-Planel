package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestV8HostsAPIRequiresAuthAndPreservesV4Compatibility(t *testing.T) {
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
	for _, path := range []string{"/api/v8/hosts", "/api/v4/hosts"} {
		record := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		server.ServeHTTP(record, request)
		if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), "host-1") {
			t.Fatalf("path=%s status=%d body=%s", path, record.Code, record.Body.String())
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
