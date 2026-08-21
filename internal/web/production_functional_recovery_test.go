package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestProductionFunctional(t *testing.T) {
	services := NewTestServices()
	services.StaticDir = filepath.Join("..", "..", "web", "static")
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(services)
	pages := map[string]string{
		"/dashboard?host=host-1":      `仪表盘`,
		"/servers?host=host-1":        `data-v4-connect`,
		"/monitor?host=host-1":        `data-v4-monitor`,
		"/terminal?host=host-1":       `data-v4-terminal`,
		"/files?host=host-1":          `文件工作区`,
		"/transfers?host=host-1":      `文件传输`,
		"/remote-desktop?host=host-1": `data-v4-desktop`,
		"/settings?host=host-1":       `data-v4-settings`,
		"/health-checks?host=host-1":  `data-v4-health-checks`,
		"/backups?host=host-1":        `data-v4-backups`,
		"/license?host=host-1":        `data-v4-license`,
	}
	for path, marker := range pages {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), marker) || !strings.Contains(response.Body.String(), `id="aiLauncher"`) {
			t.Fatalf("%s functional shell status=%d marker=%q", path, response.Code, marker)
		}
	}

	for _, asset := range []string{
		"/static/js/production-shell-runtime.js",
		"/static/js/ai-runtime.js",
		"/static/js/terminal-runtime-clean.js",
		"/static/js/monitor-runtime.js",
		"/static/js/desktop-runtime.js",
		"/static/js/healthcheck-runtime.js",
		"/static/js/backup-runtime.js",
		"/static/js/license-runtime.js",
	} {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, asset, nil))
		if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s status=%d cache=%q", asset, response.Code, response.Header().Get("Cache-Control"))
		}
	}
	logsRuntime, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "js", "system-logs-runtime.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logsRuntime), "data-system-log-next") || !strings.Contains(string(logsRuntime), "offset") {
		t.Fatal("system log runtime must expose server-backed pagination")
	}
}

func TestAgentPermission(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "admin-password", Enabled: true})
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "member-password", Enabled: true})
	authService := auth.NewService(users, time.Hour)
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "host-a", Name: "A", Enabled: true, ConnectionMode: "agent"},
		hosts.Host{ID: "host-b", Name: "B", Enabled: true, ConnectionMode: "agent"},
	)
	server := NewServer(Services{Auth: authService, Hosts: hosts.NewAccessResolver(repository, map[string][]string{"member": {"host-a"}})})

	admin, _, err := authService.Login(context.Background(), "admin", "admin-password")
	if err != nil {
		t.Fatal(err)
	}
	member, _, err := authService.Login(context.Background(), "member", "member-password")
	if err != nil {
		t.Fatal(err)
	}

	adminList := authenticatedRequest(server, admin.Token, http.MethodGet, "/api/v4/hosts")
	if adminList.Code != http.StatusOK || !strings.Contains(adminList.Body.String(), `"ID":"host-a"`) || !strings.Contains(adminList.Body.String(), `"ID":"host-b"`) {
		t.Fatalf("admin must see every enabled host: status=%d body=%s", adminList.Code, adminList.Body.String())
	}
	memberList := authenticatedRequest(server, member.Token, http.MethodGet, "/api/v4/hosts")
	if memberList.Code != http.StatusOK || !strings.Contains(memberList.Body.String(), `"ID":"host-a"`) || strings.Contains(memberList.Body.String(), `"ID":"host-b"`) {
		t.Fatalf("member host filtering failed: status=%d body=%s", memberList.Code, memberList.Body.String())
	}
	denied := authenticatedRequest(server, member.Token, http.MethodGet, "/api/v4/hosts/host-b")
	if denied.Code != http.StatusForbidden {
		t.Fatalf("unassigned member host status=%d want 403", denied.Code)
	}
}

func TestProductCenterAdminPagesStayRestricted(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-center", Username: "admin-center", Role: "admin", Password: "admin-password", Enabled: true})
	store.AddUser(auth.User{ID: "member-center", Username: "member-center", Role: "member", Password: "member-password", Enabled: true})
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "center-host", Name: "Center host", Enabled: true})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(repository, map[string][]string{"member-center": {"center-host"}}), StaticDir: filepath.Join("web", "static")}
	member, _, err := services.Auth.Login(context.Background(), "member-center", "member-password")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(services)
	for _, path := range []string{"/backups", "/license"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: member.Token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("member page %s status=%d body=%s", path, response.Code, response.Body.String())
		}
	}
}

func authenticatedRequest(server http.Handler, token, method, path string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	return response
}
