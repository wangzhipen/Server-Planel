package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestV72DiagnosticsAndUpdatesRequireAdmin(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	admin, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v7/diagnostics", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	res := httptest.NewRecorder()
	server.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"report"`) || !strings.Contains(res.Body.String(), `"runtime_contract"`) {
		t.Fatalf("diagnostics response = %d %s", res.Code, res.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v7/updates", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	res = httptest.NewRecorder()
	server.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"currentVersion":"v7.2.1"`) {
		t.Fatalf("updates response = %d %s", res.Code, res.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v7/diagnostics", nil)
	res = httptest.NewRecorder()
	server.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous diagnostics status = %d", res.Code)
	}
	for _, page := range []string{"/diagnostics", "/updates"} {
		req = httptest.NewRequest(http.MethodGet, page, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
		res = httptest.NewRecorder()
		server.ServeHTTP(res, req)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "data-v72-") {
			t.Fatalf("maturity page %s = %d", page, res.Code)
		}
	}
}

func TestV72HostWorkspaceEnforcesHostAccess(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	admin, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v7/hosts/host-1/workspace", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	res := httptest.NewRecorder()
	server.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"workspace"`) {
		t.Fatalf("workspace response = %d %s", res.Code, res.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v7/hosts/not-authorized/workspace", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	res = httptest.NewRecorder()
	server.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("forged workspace status = %d", res.Code)
	}
}

func TestV72HostWorkspacePageUsesOneCapabilityLabelledEntryPoint(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	admin, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/hosts/host-1/overview", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: admin.Token})
	res := httptest.NewRecorder()
	server.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("workspace page status = %d", res.Code)
	}
	body := res.Body.String()
	for _, marker := range []string{"data-v72-host-workspace", "Overview", "Monitoring", "Terminal", "Files", "Software", "Docker", "Website", "Database", "Backup", "Logs"} {
		if !strings.Contains(body, marker) {
			t.Fatalf("workspace page missing %q", marker)
		}
	}
}
