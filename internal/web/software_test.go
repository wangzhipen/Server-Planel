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
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/software"
)

func TestSoftwareAPIUsesCatalogAndHostAccess(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "pw", Enabled: true})
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "pw", Enabled: true})
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "linux", Name: "Linux", Address: "192.0.2.10", OS: "linux", ConnectionMode: "direct", Enabled: true},
		hosts.Host{ID: "other", Name: "Other", Address: "192.0.2.11", OS: "linux", ConnectionMode: "direct", Enabled: true},
	)
	access := hosts.NewAccessResolver(repository, map[string][]string{"member": {"linux"}})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "software-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: access, Software: software.NewService(access, software.NewSQLiteStore(migrations.Database()), nil), StaticDir: filepath.Join("web", "static")}
	server := NewServer(services)

	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v4/software/catalog", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated catalog=%d", response.Code)
	}

	login := func(username string) *http.Cookie {
		token, _, loginErr := services.Auth.Login(context.Background(), username, "pw")
		if loginErr != nil {
			t.Fatal(loginErr)
		}
		return &http.Cookie{Name: sessionCookie, Value: token.Token}
	}
	adminCookie := login("admin")
	request := httptest.NewRequest(http.MethodGet, "/api/v4/software/catalog", nil)
	request.AddCookie(adminCookie)
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "nginx") {
		t.Fatalf("catalog=%d %s", response.Code, response.Body.String())
	}

	memberCookie := login("member")
	preflight := func(cookie *http.Cookie, hostID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v4/software/preflight", strings.NewReader(`{"hostId":"`+hostID+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		result := httptest.NewRecorder()
		server.ServeHTTP(result, req)
		return result
	}
	if result := preflight(memberCookie, "linux"); result.Code != http.StatusOK || !strings.Contains(result.Body.String(), "preflight") {
		t.Fatalf("allowed preflight=%d %s", result.Code, result.Body.String())
	}
	if result := preflight(memberCookie, "other"); result.Code != http.StatusForbidden {
		t.Fatalf("denied preflight=%d %s", result.Code, result.Body.String())
	}
	create := func(cookie *http.Cookie, hostID string) *httptest.ResponseRecorder {
		body := `{"hostId":"` + hostID + `","operation":"install","softwareId":"nginx","version":"system"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v4/software/tasks", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		result := httptest.NewRecorder()
		server.ServeHTTP(result, req)
		return result
	}
	allowed := create(memberCookie, "linux")
	if allowed.Code != http.StatusCreated {
		t.Fatalf("allowed create=%d %s", allowed.Code, allowed.Body.String())
	}
	denied := create(memberCookie, "other")
	if denied.Code != http.StatusForbidden {
		t.Fatalf("denied create=%d %s", denied.Code, denied.Body.String())
	}

	var created struct {
		Task software.Task `json:"task"`
	}
	if err := json.Unmarshal(allowed.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	get := httptest.NewRequest(http.MethodGet, "/api/v4/software/tasks/"+url.PathEscape(created.Task.ID), nil)
	get.AddCookie(memberCookie)
	result := httptest.NewRecorder()
	server.ServeHTTP(result, get)
	if result.Code != http.StatusOK {
		t.Fatalf("allowed get=%d %s", result.Code, result.Body.String())
	}
}

type inventorySoftwareExecutor struct{}

func (inventorySoftwareExecutor) Execute(context.Context, hosts.User, hosts.Host, software.Task, func(string, string) error) error {
	return nil
}

func (inventorySoftwareExecutor) Inventory(_ context.Context, _ hosts.User, host hosts.Host) ([]software.Installation, error) {
	return []software.Installation{{ID: "nginx", Name: "Nginx", Version: "1.24", Source: host.ConnectionMode, Available: true, Installed: true}}, nil
}

func TestSoftwareInstalledAPIRequiresAuthorizedHost(t *testing.T) {
	users := auth.NewMemoryStore()
	users.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "pw", Enabled: true})
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "allowed", Name: "Allowed", OS: "linux", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "denied", Name: "Denied", OS: "linux", ConnectionMode: "agent", Enabled: true},
	)
	access := hosts.NewAccessResolver(repository, map[string][]string{"member": {"allowed"}})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "software-inventory-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	services := Services{Auth: auth.NewService(users, time.Hour), Hosts: access, Software: software.NewService(access, software.NewSQLiteStore(migrations.Database()), inventorySoftwareExecutor{})}
	token, _, err := services.Auth.Login(context.Background(), "member", "pw")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(services)
	for _, test := range []struct {
		hostID string
		want   int
	}{
		{hostID: "allowed", want: http.StatusOK},
		{hostID: "denied", want: http.StatusForbidden},
	} {
		request := httptest.NewRequest(http.MethodGet, "/api/v4/software/installed?hostId="+test.hostID, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: token.Token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != test.want {
			t.Fatalf("host=%s inventory=%d %s", test.hostID, response.Code, response.Body.String())
		}
	}
}
