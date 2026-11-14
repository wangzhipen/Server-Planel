//go:build windows

package main

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRefusalInsideTheQuietPeriodSaysNobodyWasAsked(t *testing.T) {
	gateway, client, _ := gatewayFixture(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	quiet := time.Duration(0)
	allow := false
	gateway.quiet = func(capability string) time.Duration { return quiet }
	gateway.allow = func(capability, detail string) bool { return allow }
	get := func() *http.Response {
		response, err := client.Get(gateway.origin + "/__local/import?source=putty")
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response
	}
	// The user just said No: a plain refusal.
	if response := get(); response.StatusCode != http.StatusForbidden || response.Header.Get("X-Gateway-Refusal") != "" {
		t.Fatalf("asked and refused: %d %v", response.StatusCode, response.Header)
	}
	// Within the quiet period nobody is asked; the page is told so, and when to retry.
	quiet = 41500 * time.Millisecond
	response := get()
	if response.StatusCode != http.StatusForbidden || response.Header.Get("X-Gateway-Refusal") != "recent" || response.Header.Get("Retry-After") != "42" {
		t.Fatalf("quiet refusal: %d %v", response.StatusCode, response.Header)
	}
	// Allowed after all (another answer won the race): no refusal at all.
	allow = true
	if response := get(); response.StatusCode == http.StatusForbidden {
		t.Fatalf("allowed: %d", response.StatusCode)
	}
}

func TestRefusedLatelyCountsDownAndForgets(t *testing.T) {
	key := consentKey{"p-quiet-test", "import"}
	consents.mu.Lock()
	consents.refused[key] = time.Now().Add(30 * time.Second)
	consents.mu.Unlock()
	t.Cleanup(func() {
		consents.mu.Lock()
		delete(consents.refused, key)
		consents.mu.Unlock()
	})
	if left := refusedLately("p-quiet-test", "import"); left <= 0 || left > 30*time.Second {
		t.Fatalf("left %v", left)
	}
	if refusedLately("p-quiet-test", "diagnostics") != 0 || refusedLately("p-other", "import") != 0 {
		t.Fatal("another ability or panel is not quiet")
	}
	consents.mu.Lock()
	consents.refused[key] = time.Now().Add(-time.Second)
	consents.mu.Unlock()
	if refusedLately("p-quiet-test", "import") != 0 {
		t.Fatal("an expired refusal still counts")
	}
}

func TestImportQuestionNamesTheSource(t *testing.T) {
	app := &App{config: &Config{Lang: "zh"}}
	for source, want := range map[string]string{"ssh": `.ssh\config`, "putty": "PuTTY", "xshell": "Xshell", "xts": "导出文件"} {
		if got := app.consentDetail("import", source); !strings.Contains(got, want) || got == source {
			t.Fatalf("%s: %q", source, got)
		}
	}
	if got := app.consentDetail("import", "other"); got != "other" {
		t.Fatalf("an unknown source is shown as sent: %q", got)
	}
	if got := app.consentDetail("shell", "pwsh"); got != "pwsh" {
		t.Fatalf("other abilities keep their detail: %q", got)
	}
}
