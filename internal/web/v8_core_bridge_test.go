package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestV8CoreLegacyPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "dashboard", path: "/api/v8/core/dashboard", want: "/api/v4/dashboard"},
		{name: "host workspace", path: "/api/v8/core/hosts/host-1/workspace", want: "/api/v7/hosts/host-1/workspace"},
		{name: "runtime features", path: "/api/v8/core/features", want: "/api/v7/features"},
		{name: "host operation", path: "/api/v8/core/hosts/host-1/services", want: "/api/v4/hosts/host-1/services"},
		{name: "reject outside facade", path: "/api/v7/features", want: ""},
		{name: "reject empty suffix", path: "/api/v8/core/", want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := v8CoreLegacyPath(test.path); got != test.want {
				t.Fatalf("v8CoreLegacyPath(%q)=%q, want %q", test.path, got, test.want)
			}
		})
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

func TestV8OnlyRedirectsLegacyPagesAndRejectsLegacyAgentAPI(t *testing.T) {
	services := NewTestServices()
	services.V8Only = true
	server := NewServer(services)
	page := httptest.NewRecorder()
	server.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if page.Code != http.StatusTemporaryRedirect || page.Header().Get("Location") != "/app/" {
		t.Fatalf("legacy page redirect status=%d location=%q", page.Code, page.Header().Get("Location"))
	}
	for _, path := range []string{"/api/v6/host-groups", "/api/v7/features", "/ws/v4/terminal", "/agent/v4/register"} {
		record := httptest.NewRecorder()
		server.ServeHTTP(record, httptest.NewRequest(http.MethodGet, path, nil))
		if record.Code != http.StatusGone {
			t.Fatalf("legacy route %s status=%d body=%s", path, record.Code, record.Body.String())
		}
	}
	for _, path := range []string{"/static/js/ai-runtime.js", "/static/generated/api-contract.js", "/static/css/styles.css"} {
		record := httptest.NewRecorder()
		server.ServeHTTP(record, httptest.NewRequest(http.MethodGet, path, nil))
		if record.Code != http.StatusGone {
			t.Fatalf("legacy static asset %s status=%d", path, record.Code)
		}
	}
}
