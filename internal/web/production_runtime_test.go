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
}
