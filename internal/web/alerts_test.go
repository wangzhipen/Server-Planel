package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func TestAlertAPIRequiresAuthAndScopesRules(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "pw", Enabled: true})
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "pw", Enabled: true})
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "linux", Name: "Linux", Address: "192.0.2.10", Enabled: true}, hosts.Host{ID: "other", Name: "Other", Address: "192.0.2.11", Enabled: true})
	access := hosts.NewAccessResolver(repository, map[string][]string{"member": {"linux"}})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "alerts-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := auth.NewService(users, time.Hour)
	server := NewServer(Services{Auth: service, Hosts: access, Alerts: alerts.NewService(access, alerts.NewSQLiteRepository(migrations.Database())), StaticDir: filepath.Join("web", "static")})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v4/alerts/rules", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated=%d", response.Code)
	}
	login, _, err := service.Login(context.Background(), "member", "pw")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v4/alerts/rules", strings.NewReader(`{"name":"CPU","hostId":"linux","metric":"cpu_percent","operator":">=","threshold":80,"severity":"warning","durationSeconds":0,"enabled":true}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: login.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("create=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodPost, "/api/v4/alerts/rules", strings.NewReader(`{"name":"Denied","hostId":"other","metric":"cpu_percent","operator":">=","threshold":80,"severity":"warning"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: login.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("denied=%d %s", response.Code, response.Body.String())
	}
}
