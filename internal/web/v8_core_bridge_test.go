package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestV8CoreLegacyPath(t *testing.T) {
	for _, path := range []string{"/api/v8/core/tasks", "/api/v8/core/hosts/host-1/workspace", "/api/v8/core/features", "/api/v8/core/hosts/host-1/services"} {
		if _, ok := v8RoutePermission(path, http.MethodGet); ok {
			t.Fatalf("removed V8 core facade route %s still has a policy", path)
		}
	}
}

func TestIsDeprecatedPanelRoute(t *testing.T) {
	for _, path := range []string{"/api/v4/hosts", "/api/v6/host-groups", "/api/v7/features", "/api/runtime", "/ws/v4/terminal", "/agent/v4/register"} {
		if !isDeprecatedPanelRoute(path) {
			t.Fatalf("expected deprecated route %q", path)
		}
	}
	for _, path := range []string{"/api/v8/runtime", "/api/v8/core/hosts", "/ws/v8/agent", "/app"} {
		if isDeprecatedPanelRoute(path) {
			t.Fatalf("unexpected deprecated route %q", path)
		}
	}
}

func TestV8OnlyRedirectsLegacyPagesAndReturnsNotFoundForLegacyTransport(t *testing.T) {
	services := NewTestServices()
	services.V8Only = true
	server := NewServer(services)
	page := httptest.NewRecorder()
	server.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if page.Code != http.StatusTemporaryRedirect || page.Header().Get("Location") != "/app/" {
		t.Fatalf("legacy page redirect status=%d location=%q", page.Code, page.Header().Get("Location"))
	}
	for _, path := range []string{"/api/v6/host-groups", "/api/v7/features", "/ws/v4/terminal", "/agent/v4/register", "/legacy/css/v3.css", "/legacy/"} {
		record := httptest.NewRecorder()
		server.ServeHTTP(record, httptest.NewRequest(http.MethodGet, path, nil))
		if record.Code != http.StatusNotFound {
			t.Fatalf("legacy route %s status=%d body=%s", path, record.Code, record.Body.String())
		}
	}
	for _, path := range []string{"/static/js/ai-runtime.js", "/static/generated/api-contract.js", "/static/css/styles.css"} {
		record := httptest.NewRecorder()
		server.ServeHTTP(record, httptest.NewRequest(http.MethodGet, path, nil))
		if record.Code != http.StatusNotFound {
			t.Fatalf("legacy static asset %s status=%d", path, record.Code)
		}
	}
}
