package web

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	webassets "github.com/dapenginfo/server-panel-v4/web"
)

// Production HTTP-mode runtime contracts: WS must derive ws:// on HTTP and
// wss:// only on HTTPS; the AI assistant must bind open/drag events; the connect
// runtime must normalize capitalized Go API host fields.
func TestProductionHTTPRuntimeContracts(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "js", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	term := read("terminal-runtime-clean.js")
	if !strings.Contains(term, "location.protocol === 'https:' ? 'wss:' : 'ws:'") {
		t.Fatalf("terminal runtime must derive ws:// on HTTP and wss:// on HTTPS")
	}
	desktop := read("desktop-runtime.js")
	if !strings.Contains(desktop, "location.protocol === 'https:' ? 'wss:' : 'ws:'") {
		t.Fatalf("desktop runtime must derive ws:// on HTTP and wss:// on HTTPS")
	}

	ai := read("ai-runtime.js")
	for _, marker := range []string{"ai-drag-handle", "mousemove", "mouseup", "#btnSendAi", "#aiQuickModel", "/api/v7/mcp/tools", "aiMcpToolsStatus"} {
		if !strings.Contains(ai, marker) {
			t.Fatalf("ai runtime missing binding %q", marker)
		}
	}
	mcpRuntime := read("mcp-runtime.js")
	for _, marker := range []string{"/api/v7/mcp/connectors", "data-v75-mcp-list", "serverPanelApi.fetch"} {
		if !strings.Contains(mcpRuntime, marker) {
			t.Fatalf("MCP runtime missing %q", marker)
		}
	}
	shell := read("production-shell-runtime.js")
	if !strings.Contains(shell, "#aiLauncher") {
		t.Fatalf("shell runtime must bind the AI launcher open button")
	}

	connect := read("production-connect-runtime.js")
	if !strings.Contains(connect, "normalizeHost") {
		t.Fatalf("connect runtime must normalize host field casing")
	}
	tools := read("linux-tools-runtime.js")
	for _, marker := range []string{"data-v5-linux-tool", "/api/v4/hosts/", "confirm", "data-linux-tool-action"} {
		if !strings.Contains(tools, marker) {
			t.Fatalf("linux tools runtime missing binding %q", marker)
		}
	}
	apps := read("app-center-runtime.js")
	for _, marker := range []string{"/api/v4/apps/catalog", "data-app-deploy", "/docker"} {
		if !strings.Contains(apps, marker) {
			t.Fatalf("app center runtime missing binding %q", marker)
		}
	}
	website := read("website-runtime.js")
	for _, marker := range []string{"/api/v4/hosts/", "data-website-action", "data-website-domain"} {
		if !strings.Contains(website, marker) {
			t.Fatalf("website runtime missing binding %q", marker)
		}
	}
	for _, name := range []string{"v6-api.js", "v6-plugins-runtime.js", "v6-hostmeta-runtime.js", "v7-automation-runtime.js"} {
		if content := read(name); content == "" {
			t.Fatalf("V6 runtime %s is empty", name)
		}
	}
	client := read("api-client.js")
	for _, marker := range []string{"X-API-Contract", "X-Request-ID", "AbortController", "fetchWithPolicy", "serverPanelApi", "serverpanel:http-", "serverpanel:timeout", "serverpanel:network-error"} {
		if !strings.Contains(client, marker) {
			t.Fatalf("API client missing %q", marker)
		}
	}
	sync := read("runtime-sync.js")
	for _, marker := range []string{"EventSource", "runtime.ready", "serverpanel:runtime-changed", "permissions.changed", "agent.changed"} {
		if !strings.Contains(sync, marker) {
			t.Fatalf("runtime sync missing %q", marker)
		}
	}
	multihost := read("v74-multihost-runtime.js")
	for _, marker := range []string{"host.offline", "Host offline", "历史数据保留"} {
		if !strings.Contains(multihost, marker) {
			t.Fatalf("multi-host offline handler missing %q", marker)
		}
	}
}

func TestFrontendBootstrapRunsBeforeEveryPageRuntime(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/servers", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("servers page=%d", response.Code)
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("page cache=%q", got)
	}
	body := response.Body.String()
	ordered := []string{
		`/static/js/frontend-bootstrap.js?v=v7.2.1`,
		`/static/generated/api-contract.js?v=v7.2.1`,
		`/static/js/api-client.js?v=v7.2.1`,
		`/static/js/runtime-sync.js?v=v7.2.1`,
		`/static/js/production-connect-runtime.js?v=v7.2.1`,
	}
	last := -1
	for _, marker := range ordered {
		at := strings.Index(body, marker)
		if at < 0 || at <= last {
			t.Fatalf("frontend bootstrap order missing or invalid at %q", marker)
		}
		last = at
	}
}

func TestLoginHTMLIsNeverCached(t *testing.T) {
	response := httptest.NewRecorder()
	NewServer(NewTestServices()).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/login", nil))
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("login response=%d cache=%q", response.Code, response.Header().Get("Cache-Control"))
	}
}

func TestFrontendStaticReferencesExistInEmbeddedBundle(t *testing.T) {
	services := NewTestServices()
	services.StaticFS = webassets.StaticFS
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/servers", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("servers page=%d", response.Code)
	}
	re := regexp.MustCompile(`(?:src|href)="(/static/[^"?]+)`)
	for _, match := range re.FindAllStringSubmatch(response.Body.String(), -1) {
		path := strings.TrimPrefix(match[1], "/static/")
		if _, err := fs.Stat(webassets.StaticFS, "static/"+path); err != nil {
			t.Fatalf("HTML references missing embedded asset %q: %v", path, err)
		}
	}
	bootstrap, err := fs.ReadFile(webassets.StaticFS, "static/js/frontend-bootstrap.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"serverPanelBootstrap", "serverPanelApi", "System initializing...", "serverpanel:api-ready"} {
		if !strings.Contains(string(bootstrap), marker) {
			t.Fatalf("bootstrap missing %q", marker)
		}
	}
}

func TestPageRuntimesUseTheSharedAPIClient(t *testing.T) {
	entries, err := fs.ReadDir(webassets.StaticFS, "static/js")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".js") || entry.Name() == "api-client.js" {
			continue
		}
		body, readErr := fs.ReadFile(webassets.StaticFS, "static/js/"+entry.Name())
		if readErr != nil {
			t.Fatal(readErr)
		}
		if regexp.MustCompile(`(?:^|[^.\w])fetch\s*\(`).Match(body) {
			t.Fatalf("page runtime %s bypasses the shared API client", entry.Name())
		}
	}
}
