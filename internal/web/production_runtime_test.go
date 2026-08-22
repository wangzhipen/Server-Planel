package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	for _, marker := range []string{"ai-drag-handle", "mousemove", "mouseup", "#btnSendAi", "#aiQuickModel"} {
		if !strings.Contains(ai, marker) {
			t.Fatalf("ai runtime missing binding %q", marker)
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
	for _, marker := range []string{"X-API-Contract", "X-Request-ID", "AbortController", "serverPanelApi"} {
		if !strings.Contains(client, marker) {
			t.Fatalf("API client missing %q", marker)
		}
	}
	sync := read("runtime-sync.js")
	for _, marker := range []string{"EventSource", "permissions.changed", "agent.changed"} {
		if !strings.Contains(sync, marker) {
			t.Fatalf("runtime sync missing %q", marker)
		}
	}
}
