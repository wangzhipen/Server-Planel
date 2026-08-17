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
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

func TestSettingsAPIIsAdminOnlyAndPersistsPanelValues(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "pw", Enabled: true})
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "pw", Enabled: true})
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(), nil)
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "settings-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	authService := auth.NewService(users, time.Hour)
	server := NewServer(Services{Auth: authService, Hosts: access, Settings: settings.NewService(settings.NewSQLiteStore(migrations.Database())), StaticDir: filepath.Join("web", "static")})
	member, _, err := authService.Login(context.Background(), "member", "pw")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v4/settings/panel", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("member=%d", response.Code)
	}
	request = httptest.NewRequest(http.MethodGet, "/settings", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("member page=%d", response.Code)
	}
	admin, _, err := authService.Login(context.Background(), "admin", "pw")
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPut, "/api/v4/settings/panel", strings.NewReader(`{"defaultDir":"/srv/apps","terminalFontSize":15,"toastDuration":4000,"monitorInterval":10000,"monitorSampleIntervalSeconds":60,"monitorRetentionDays":7,"monitorMaxConcurrency":5,"alertHistoryRetentionDays":90,"notificationHistoryRetentionDays":30,"softwareTaskMaxConcurrency":2,"softwareTaskTimeoutSeconds":1800,"softwareTaskRetentionDays":90,"softwareTaskLogRetentionDays":30}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "/srv/apps") {
		t.Fatalf("save=%d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodPatch, "/api/v4/settings/panel", strings.NewReader(`{"monitorInterval":10000}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("patch=%d %s", response.Code, response.Body.String())
	}
}
