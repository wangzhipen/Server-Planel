package main

import (
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// consentFixture is an app with one panel and a scripted answer to every
// native question; it counts the questions.
func consentFixture(t *testing.T, answer bool) (*App, *int) {
	t.Helper()
	dataDirVal = t.TempDir()
	asked := 0
	previous := askConsent
	askConsent = func(uintptr, string, string) bool { asked++; return answer }
	consents = &consentState{refused: map[consentKey]time.Time{}, asking: map[consentKey][]chan bool{}}
	saved := app
	t.Cleanup(func() { askConsent = previous; app = saved })
	a := &App{config: &Config{Lang: "en-US", Panels: []Panel{{ID: "p1", Name: "Prod", URL: "https://panel.example"}}}}
	app = a
	return a, &asked
}

func TestEveryBridgeMessageHasATier(t *testing.T) {
	raw, err := os.ReadFile("bridge.go")
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout may convert the file to CRLF line endings.
	source := strings.ReplaceAll(string(raw), "\r\n", "\n")
	start := strings.Index(source, "func (w *Window) onMessage(")
	if start < 0 {
		t.Fatal("onMessage not found in bridge.go")
	}
	end := strings.Index(source[start:], "\n}\n")
	if end < 0 {
		t.Fatal("end of onMessage not found in bridge.go")
	}
	body := source[start : start+end]
	seen := map[string]bool{}
	for _, match := range regexp.MustCompile(`(?m)^\tcase ((?:"[A-Za-z]+"(?:, )?)+):`).FindAllStringSubmatch(body, -1) {
		for _, name := range regexp.MustCompile(`"([A-Za-z]+)"`).FindAllStringSubmatch(match[1], -1) {
			seen[name[1]] = true
			if bridgeTiers[name[1]] == "" {
				t.Errorf("bridge message %q has no tier in consent.go", name[1])
			}
		}
	}
	if len(seen) < 60 {
		t.Fatalf("read only %d bridge messages; the test no longer finds the switch", len(seen))
	}
	for name := range bridgeTiers {
		if !seen[name] {
			t.Errorf("tier for %q, which the bridge no longer handles", name)
		}
	}
}

func TestSensitiveAbilitiesAreTheDocumentedOnes(t *testing.T) {
	sensitive := []string{}
	for name, tier := range bridgeTiers {
		if tier == tierSensitive {
			sensitive = append(sensitive, name)
		}
	}
	sort.Strings(sensitive)
	want := "addressAdd clientTool editLocal forwardSave forwardToggle mstsc"
	if strings.Join(sensitive, " ") != want {
		t.Fatalf("sensitive bridge messages %v, want %s (update docs/desktop-threat-model.md too)", sensitive, want)
	}
}

func TestRememberedConsentAsksOncePerPanel(t *testing.T) {
	a, asked := consentFixture(t, true)
	if !a.consent("p1", "shell", "") || !a.consent("p1", "shell", "") {
		t.Fatal("allowed shell was refused")
	}
	if *asked != 1 {
		t.Fatalf("asked %d times, want once", *asked)
	}
	if got := a.config.panel("p1").Grants; len(got) != 1 || got[0] != "shell" {
		t.Fatalf("grants %v", got)
	}
	// Revoked: asked again.
	if !a.setGrant("p1", "shell", false) || a.granted("p1", "shell") {
		t.Fatal("revoke did not take")
	}
	a.consent("p1", "shell", "")
	if *asked != 2 {
		t.Fatalf("asked %d times after revoking, want 2", *asked)
	}
}

func TestEachTimeConsentIsNeverRemembered(t *testing.T) {
	a, asked := consentFixture(t, true)
	for range 3 {
		if !a.consent("p1", "forward", "127.0.0.1:8080 → web:80") {
			t.Fatal("refused")
		}
	}
	if *asked != 3 || len(a.config.panel("p1").Grants) != 0 {
		t.Fatalf("asked %d, grants %v", *asked, a.config.panel("p1").Grants)
	}
}

func TestRefusalIsQuietForAWhile(t *testing.T) {
	a, asked := consentFixture(t, false)
	for range 5 {
		if a.consent("p1", "shell", "") {
			t.Fatal("refused ability allowed")
		}
	}
	if *asked != 1 {
		t.Fatalf("a script could ask %d times in a row", *asked)
	}
	if a.granted("p1", "shell") {
		t.Fatal("refusal remembered as a grant")
	}
}

func TestUnknownAbilityAndUnknownPanelAreRefused(t *testing.T) {
	a, asked := consentFixture(t, true)
	if a.consent("p1", "everything", "") {
		t.Fatal("unknown ability allowed")
	}
	if *asked != 0 {
		t.Fatal("asked about an unknown ability")
	}
	// The connect screen is the client's own page.
	if !a.consent("", "shell", "") || *asked != 0 {
		t.Fatal("the client's own page was asked")
	}
}

func TestInjectedScriptCannotUseSensitiveBridgeMessages(t *testing.T) {
	a, asked := consentFixture(t, false)
	gateway := &Gateway{origin: "http://127.0.0.1:17999", hasPanel: true}
	w := &Window{app: a, gateway: gateway, panelID: "p1"}
	a.order = []*Window{w}
	source := gateway.origin + "/app/hosts"
	post := func(message map[string]any) {
		raw, _ := json.Marshal(message)
		w.onMessage(string(raw), source)
		drainUI()
	}
	post(map[string]any{"t": "forwardSave", "forward": map[string]any{"hostId": "h1", "port": 22, "localPort": 2222, "enabled": true}})
	post(map[string]any{"t": "set", "key": "proxy", "value": "http://attacker.example:8080"})
	a.config.Lock = LockSettings{Enabled: true, IdleMinutes: 10}
	post(map[string]any{"t": "set", "key": "lock", "value": map[string]any{"enabled": false}})
	post(map[string]any{"t": "addressAdd", "id": "p1", "url": "https://attacker.example"})
	post(map[string]any{"t": "somethingNew"})
	if len(a.config.Forwards) != 0 {
		t.Fatalf("forward saved without consent: %+v", a.config.Forwards)
	}
	if a.config.Proxy != "" {
		t.Fatalf("proxy changed without consent: %q", a.config.Proxy)
	}
	if !a.config.Lock.Enabled {
		t.Fatal("lock turned off without consent")
	}
	if len(a.config.panel("p1").Addresses) != 0 {
		t.Fatal("address added without consent")
	}
	// Each ability was asked once; the rest were quiet after the refusal.
	if *asked != 4 {
		t.Fatalf("asked %d times, want 4", *asked)
	}
	// A stronger lock needs no question.
	post(map[string]any{"t": "set", "key": "lock", "value": map[string]any{"enabled": true, "idleMinutes": 5, "withWindows": true}})
	if a.config.Lock.IdleMinutes != 5 || *asked != 4 {
		t.Fatalf("stronger lock: %+v, asked %d", a.config.Lock, *asked)
	}
}

func TestGatewayRefusesLocalAbilitiesWithoutConsent(t *testing.T) {
	gateway, client, _ := gatewayFixture(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	asked := []string{}
	gateway.allow = func(capability, detail string) bool { asked = append(asked, capability); return false }
	for _, path := range []string{"/ws/v8/terminal?hostId=local:cmd", labPrefix + "machines", "/__local/import?source=ssh"} {
		response, err := client.Get(gateway.origin + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusForbidden {
			t.Fatalf("%s: %d, want 403", path, response.StatusCode)
		}
	}
	if strings.Join(asked, " ") != "shell lab import" {
		t.Fatalf("asked %v", asked)
	}
	// Without a grant to ask about, a panel gateway refuses rather than allows.
	gateway.allow = nil
	response, err := client.Get(gateway.origin + "/ws/v8/terminal?hostId=local:cmd")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("no consent hook: %d", response.StatusCode)
	}
}

func TestLockRelaxed(t *testing.T) {
	on := LockSettings{Enabled: true, IdleMinutes: 10, WithWindows: true}
	cases := []struct {
		next LockSettings
		want bool
	}{
		{LockSettings{Enabled: true, IdleMinutes: 10, WithWindows: true}, false},
		{LockSettings{Enabled: true, IdleMinutes: 5, WithWindows: true}, false},
		{LockSettings{Enabled: false, IdleMinutes: 10, WithWindows: true}, true},
		{LockSettings{Enabled: true, IdleMinutes: 0, WithWindows: true}, true},
		{LockSettings{Enabled: true, IdleMinutes: 30, WithWindows: true}, true},
		{LockSettings{Enabled: true, IdleMinutes: 10}, true},
	}
	for _, item := range cases {
		if got := lockRelaxed(on, item.next); got != item.want {
			t.Errorf("%+v: %v", item.next, got)
		}
	}
}

// The threat model's message list is the code's (plan CA10): every bridge
// message under its tier, and every message the notification card takes.
func TestThreatModelListsTheCodeTiers(t *testing.T) {
	raw, err := os.ReadFile("../docs/desktop-threat-model.md")
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout may turn line ends into CRLF.
	doc := strings.ReplaceAll(string(raw), "\r\n", "\n")
	start := strings.Index(doc, "### 消息清单")
	if start < 0 {
		t.Fatal("docs/desktop-threat-model.md has no message list")
	}
	section := doc[start:]
	section = section[:strings.Index(section, "\n### ")+1]
	documented := map[string][]string{}
	for _, row := range regexp.MustCompile(`(?m)^\| (window|bounded|sensitive|card) \| (.+) \|$`).FindAllStringSubmatch(section, -1) {
		for _, name := range regexp.MustCompile("`([A-Za-z]+)`").FindAllStringSubmatch(row[2], -1) {
			documented[row[1]] = append(documented[row[1]], name[1])
		}
	}
	code := map[string][]string{}
	for name, tier := range bridgeTiers {
		code[tier] = append(code[tier], name)
	}
	source, err := os.ReadFile("card.go")
	if err != nil {
		t.Fatal(err)
	}
	body := strings.ReplaceAll(string(source), "\r\n", "\n")
	body = body[strings.Index(body, "case \"cardSize\":")-200 : strings.Index(body, "\nfunc cardProc")]
	seen := map[string]bool{}
	for _, match := range regexp.MustCompile(`(?m)^\tcase ((?:"[A-Za-z]+"(?:, )?)+):`).FindAllStringSubmatch(body, -1) {
		for _, name := range regexp.MustCompile(`"([A-Za-z]+)"`).FindAllStringSubmatch(match[1], -1) {
			if !seen[name[1]] {
				seen[name[1]] = true
				code["card"] = append(code["card"], name[1])
			}
		}
	}
	if len(code["card"]) < 7 {
		t.Fatalf("read only %v from the card's handler", code["card"])
	}
	for _, tier := range []string{"window", "bounded", "sensitive", "card"} {
		sort.Strings(documented[tier])
		sort.Strings(code[tier])
		if got, want := strings.Join(documented[tier], " "), strings.Join(code[tier], " "); got != want {
			t.Errorf("%s messages in the threat model:\n  %s\nin the code:\n  %s", tier, got, want)
		}
	}
}

// Every action a panel can send with a lab report answer has a tier, and
// the restore-drill ones are sensitive.
func TestEveryLabActionHasATier(t *testing.T) {
	raw, err := os.ReadFile("vmlab_report.go")
	if err != nil {
		t.Fatal(err)
	}
	source := strings.ReplaceAll(string(raw), "\r\n", "\n")
	start := strings.Index(source, "func (l *Lab) runPanelAction(")
	body := source[start : start+strings.Index(source[start:], "\n}\n")]
	for _, match := range regexp.MustCompile(`case ((?:"[a-z.]+"(?:, )?)+):`).FindAllStringSubmatch(body, -1) {
		for _, name := range regexp.MustCompile(`"([a-z.]+)"`).FindAllStringSubmatch(match[1], -1) {
			if labActionTiers[name[1]] == "" {
				t.Errorf("lab action %q has no tier", name[1])
			}
		}
	}
	for _, name := range []string{"drill.create", "drill.delete"} {
		if labActionTiers[name] != tierSensitive {
			t.Errorf("%s must be sensitive", name)
		}
	}
	if !capabilities["drill"].Remembered {
		t.Error("the drill capability must be asked once and remembered")
	}
}
