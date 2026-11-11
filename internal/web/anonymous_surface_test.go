package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
)

// The outside view (delivery plan, stage 1 exit): what a visitor without a
// session reaches. Every contract route must refuse them, and the paths
// scanners try first must not hand out files, debug data or the API.

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

func anonymous(t *testing.T, server http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader("{}"))
	request.Header.Set("Content-Type", "application/json")
	request.RemoteAddr = "203.0.113.50:40000"
	record := httptest.NewRecorder()
	server.ServeHTTP(record, request)
	return record
}

func TestAnonymousVisitorsGetNoAPI(t *testing.T) {
	server := NewServer(NewTestServices())
	count := 0
	for _, route := range generated.Routes() {
		path := pathParam.ReplaceAllString(route.Path, "probe0000001")
		record := anonymous(t, server, route.Method, path)
		count++
		if record.Code < 400 || record.Code >= 500 {
			t.Errorf("%s %s without a session: %d %s", route.Method, path, record.Code, firstBytes(record.Body.String()))
		}
	}
	if count < 100 {
		t.Fatalf("only %d routes checked", count)
	}
}

func TestScannerPathsRevealNothing(t *testing.T) {
	server := NewServer(NewTestServices())
	for _, path := range []string{
		"/.env", "/.git/config", "/.git/HEAD", "/config.json", "/server-panel.env", "/etc/server-panel.env",
		"/debug/pprof/", "/debug/pprof/goroutine", "/debug/vars", "/metrics",
		"/static/../go.mod", "/static/..%2fgo.mod", "/static/%2e%2e/go.mod", "/static/react/../../go.mod",
		"/backup.sql", "/panel.db", "/data/panel.db", "/api/v8/diagnostics/sqlite", "/api/v1/users", "/api/users",
		"/swagger.json", "/openapi.json", "/api/openapi.json", "/graphql", "/server-status", "/phpinfo.php",
	} {
		record := anonymous(t, server, http.MethodGet, path)
		body := record.Body.String()
		if record.Code >= 200 && record.Code < 300 {
			// The single-page app may answer unknown paths with its shell; it
			// must be the shell and nothing else.
			if !strings.Contains(body, "<!doctype html") && !strings.Contains(body, "<!DOCTYPE html") {
				t.Errorf("GET %s without a session: %d %s", path, record.Code, firstBytes(body))
			}
		}
		for _, leak := range []string{"module github.com", "PANEL_", "goroutine ", "[core]", "SQLite format", "BEGIN TRANSACTION", "\"users\""} {
			if strings.Contains(body, leak) {
				t.Errorf("GET %s leaks %q", path, leak)
			}
		}
	}
}

// Error answers to anonymous visitors carry no stack traces or file paths.
func TestAnonymousErrorsAreBare(t *testing.T) {
	server := NewServer(NewTestServices())
	for _, path := range []string{"/api/v8/hosts", "/api/v8/hosts/probe0000001/files?path=/etc/shadow", "/api/v8/audit"} {
		body := anonymous(t, server, http.MethodGet, path).Body.String()
		for _, leak := range []string{".go:", "panic", "runtime.", "/etc/shadow", "sql:"} {
			if strings.Contains(body, leak) {
				t.Errorf("GET %s: error body mentions %q: %s", path, leak, firstBytes(body))
			}
		}
	}
}

func firstBytes(value string) string {
	if len(value) > 160 {
		return value[:160]
	}
	return value
}
