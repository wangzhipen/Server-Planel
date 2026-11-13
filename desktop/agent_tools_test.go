package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "ct_0123456789abcdef0123456789abcdef"

type clientToolFixture struct {
	app     *App
	asked   *int
	mu      sync.Mutex
	results []map[string]any
	windows []*Window
	ran     int
}

// clientToolHarness runs client tools with fake runners and records what
// each window was told.
func clientToolHarness(t *testing.T, allow bool) *clientToolFixture {
	t.Helper()
	a, asked := consentFixture(t, allow)
	a.config.Panels = append(a.config.Panels, Panel{ID: "p2", Name: "Staging", URL: "https://staging.example"})
	fixture := &clientToolFixture{app: a, asked: asked}
	savedRunners, savedEmit, savedTimeout := clientToolRunners, emitClientResult, clientToolTimeout
	t.Cleanup(func() { clientToolRunners, emitClientResult, clientToolTimeout = savedRunners, savedEmit, savedTimeout })
	clientToolRunners = map[string]func(context.Context, *Window, map[string]any) (string, string, error){
		"local_net_check": func(context.Context, *Window, map[string]any) (string, string, error) {
			fixture.mu.Lock()
			fixture.ran++
			fixture.mu.Unlock()
			return "tcp 443: connected", "", nil
		},
		"local_clipboard_read": func(ctx context.Context, _ *Window, _ map[string]any) (string, string, error) {
			<-ctx.Done() // never finishes: the timeout answers
			return "", "", ctx.Err()
		},
	}
	emitClientResult = func(w *Window, result map[string]any) {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		fixture.results = append(fixture.results, result)
		fixture.windows = append(fixture.windows, w)
	}
	return fixture
}

// run calls one tool and serves the UI thread until it answers.
func (f *clientToolFixture) run(t *testing.T, w *Window, tool string, args map[string]any) map[string]any {
	t.Helper()
	before := len(f.results)
	finished := make(chan struct{})
	go func() { w.runClientTool(testToken, tool, args); close(finished) }()
	deadline := time.After(5 * time.Second)
	for {
		drainUI()
		select {
		case <-finished:
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.results) != before+1 {
				t.Fatalf("%s: %d answers, want 1", tool, len(f.results)-before)
			}
			return f.results[before]
		case <-deadline:
			t.Fatalf("%s did not answer", tool)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func clientWindow(a *App, panelID string) *Window {
	return &Window{app: a, panelID: panelID, panel: a.config.panel(panelID)}
}

// Refused: nothing runs, the model hears "refused", and a script asking again
// at once is refused without another dialog.
func TestClientToolRefusedRunsNothing(t *testing.T) {
	f := clientToolHarness(t, false)
	w := clientWindow(f.app, "p1")
	for range 3 {
		result := f.run(t, w, "local_net_check", map[string]any{"target": "web01.example.com"})
		if result["ok"] != false || result["error"] != "refused" || result["t"] != "clientToolResult" || result["id"] != testToken {
			t.Fatalf("result %v", result)
		}
	}
	if f.ran != 0 {
		t.Fatalf("a refused tool ran %d times", f.ran)
	}
	if *f.asked != 1 {
		t.Fatalf("asked %d times, want 1 (quiet after a refusal)", *f.asked)
	}
}

// Allowed: each call is asked on its own, never remembered.
func TestClientToolAsksEveryCall(t *testing.T) {
	f := clientToolHarness(t, true)
	w := clientWindow(f.app, "p1")
	for range 2 {
		if result := f.run(t, w, "local_net_check", map[string]any{"target": "web01.example.com:443"}); result["ok"] != true || result["content"] != "tcp 443: connected" {
			t.Fatalf("result %v", result)
		}
	}
	if *f.asked != 2 || f.ran != 2 {
		t.Fatalf("asked %d, ran %d; want 2 and 2", *f.asked, f.ran)
	}
	if f.app.granted("p1", "agent") {
		t.Fatal("the agent ability was remembered")
	}
}

// Timeout: a tool that never finishes answers "timeout".
func TestClientToolTimesOut(t *testing.T) {
	f := clientToolHarness(t, true)
	clientToolTimeout = 50 * time.Millisecond
	result := f.run(t, clientWindow(f.app, "p1"), "local_clipboard_read", nil)
	if result["ok"] != false || result["error"] != "timeout" {
		t.Fatalf("result %v", result)
	}
}

// Unavailable: a window without a panel (the client offline, its connect
// page) or a tool outside the fixed list answers "unavailable" without a
// question.
func TestClientToolUnavailableWithoutAPanelOrForUnknownTools(t *testing.T) {
	f := clientToolHarness(t, true)
	if result := f.run(t, &Window{app: f.app}, "local_net_check", map[string]any{"target": "web01"}); result["error"] != "unavailable" {
		t.Fatalf("no panel: %v", result)
	}
	for _, tool := range []string{"local_shell", "host_exec", "local_open", ""} {
		if result := f.run(t, clientWindow(f.app, "p1"), tool, nil); result["error"] != "unavailable" {
			t.Fatalf("%q: %v", tool, result)
		}
	}
	if result := f.run(t, clientWindow(f.app, "p1"), "local_net_check", map[string]any{"target": "web01 & calc.exe"}); result["error"] != "unavailable" {
		t.Fatalf("bad target: %v", result)
	}
	if *f.asked != 0 || f.ran != 0 {
		t.Fatalf("asked %d, ran %d", *f.asked, f.ran)
	}
}

// Across panels: the answer goes only to the window that asked, and the
// question names that window's panel.
func TestClientToolAnswersOnlyTheAskingPanel(t *testing.T) {
	f := clientToolHarness(t, true)
	bodies := []string{}
	askConsent = func(_ uintptr, body, _ string) bool { bodies = append(bodies, body); return true }
	staging := clientWindow(f.app, "p2")
	prod := clientWindow(f.app, "p1")
	f.app.order = []*Window{prod, staging}
	f.run(t, staging, "local_net_check", map[string]any{"target": "10.0.0.5"})
	if len(f.windows) != 1 || f.windows[0] != staging {
		t.Fatal("the answer went to another panel's window")
	}
	if len(bodies) != 1 || !strings.Contains(bodies[0], "Staging") || strings.Contains(bodies[0], "Prod") {
		t.Fatalf("question %q does not name the asking panel", bodies)
	}
}

// An injected script: a message without a token issued by the panel is
// dropped, and with consent refused nothing runs.
func TestInjectedScriptCannotRunClientToolsUnasked(t *testing.T) {
	f := clientToolHarness(t, false)
	gateway := &Gateway{origin: "http://127.0.0.1:17999", hasPanel: true}
	w := &Window{app: f.app, gateway: gateway, panelID: "p1", panel: f.app.config.panel("p1")}
	f.app.order = []*Window{w}
	post := func(message map[string]any) {
		raw, _ := json.Marshal(message)
		w.onMessage(string(raw), gateway.origin+"/app/ai")
	}
	post(map[string]any{"t": "clientTool", "id": "not-a-token", "tool": "local_net_check", "args": map[string]any{"target": "web01"}})
	post(map[string]any{"t": "clientTool", "id": testToken, "tool": "local_net_check", "args": map[string]any{"target": "web01"}})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		drainUI()
		f.mu.Lock()
		count := len(f.results)
		f.mu.Unlock()
		if count > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(f.results) != 1 || f.results[0]["error"] != "refused" || f.ran != 0 || *f.asked != 1 {
		t.Fatalf("results %v ran %d asked %d", f.results, f.ran, *f.asked)
	}
}

func TestNetCheckTargetsArePlainNamesAndPorts(t *testing.T) {
	host, ports, err := netCheckTarget(map[string]any{"target": "https://web01.example.com:8443/health", "ports": []any{22.0, 22.0, 70000.0, 1.5}})
	if err != nil || host != "web01.example.com" || joinPorts(ports) != "8443, 22" {
		t.Fatalf("host %q ports %v err %v", host, ports, err)
	}
	if _, ports, _ := netCheckTarget(map[string]any{"target": "10.0.0.5"}); joinPorts(ports) != "22, 80, 443" {
		t.Fatalf("default ports %v", ports)
	}
	if host, _, err := netCheckTarget(map[string]any{"target": "[2001:db8::1]:22"}); err != nil || host != "2001:db8::1" {
		t.Fatalf("ipv6: %q %v", host, err)
	}
	for _, bad := range []string{"", "web01 & calc", "a;b", "$(whoami)", "web01|x", "-h 1 web01", "web01:99999", "x\ny"} {
		if _, _, err := netCheckTarget(map[string]any{"target": bad}); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestAttachedFilesMustBeText(t *testing.T) {
	if text, ok := fileText([]byte("\xEF\xBB\xBFerror: disk full\n")); !ok || text != "error: disk full\n" {
		t.Fatalf("utf-8: %q %v", text, ok)
	}
	if text, ok := fileText([]byte{0xFF, 0xFE, 'o', 0, 'k', 0}); !ok || text != "ok" {
		t.Fatalf("utf-16: %q %v", text, ok)
	}
	for _, binary := range [][]byte{{'M', 'Z', 0, 1}, {0xC3, 0x28}} {
		if _, ok := fileText(binary); ok {
			t.Fatalf("binary accepted: %v", binary)
		}
	}
}

func TestSnipBitmapsDecode(t *testing.T) {
	// A 2x2 bottom-up 32-bit bitmap: bottom row red, blue; top row green, white.
	header := make([]byte, 40)
	put := func(offset int, value uint32) {
		header[offset], header[offset+1], header[offset+2], header[offset+3] = byte(value), byte(value>>8), byte(value>>16), byte(value>>24)
	}
	put(0, 40)
	put(4, 2)
	put(8, 2)
	header[12], header[14] = 1, 32
	pixels := []byte{0, 0, 255, 0, 255, 0, 0, 0, 0, 255, 0, 0, 255, 255, 255, 0}
	picture, err := decodeDIB(append(header, pixels...))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := picture.At(0, 1).RGBA(); r>>8 != 255 || g != 0 || b != 0 {
		t.Fatalf("bottom left %d %d %d", r>>8, g>>8, b>>8)
	}
	if r, g, b, _ := picture.At(0, 0).RGBA(); r != 0 || g>>8 != 255 || b != 0 {
		t.Fatalf("top left %d %d %d", r>>8, g>>8, b>>8)
	}
	if _, err := decodeDIB(header[:20]); err == nil {
		t.Fatal("a truncated bitmap was decoded")
	}
	encoded, err := encodeSnip(picture)
	if err != nil || !strings.HasPrefix(encoded, "data:image/png;base64,") {
		t.Fatalf("encoded %q %v", encoded[:min(len(encoded), 30)], err)
	}
}

// Every client tool, four ways (plan CA10): refused runs nothing, a tool that
// hangs answers "timeout", a window with no panel (the client offline) answers
// "unavailable" without asking, and the answer goes only to the panel that
// asked, whose name the question carries.
func TestEveryClientToolRefusalTimeoutOfflineAndPanel(t *testing.T) {
	argsFor := map[string]map[string]any{
		"local_net_check":      {"target": "web01.example.com", "ports": []any{443.0}},
		"local_screenshot":     nil,
		"local_file_attach":    nil,
		"local_clipboard_read": nil,
	}
	tools := []string{}
	for tool := range clientToolRunners {
		tools = append(tools, tool)
	}
	if len(tools) != len(argsFor) {
		t.Fatalf("client tools %v; this test covers %d", tools, len(argsFor))
	}
	for _, tool := range tools {
		args, covered := argsFor[tool]
		if !covered {
			t.Fatalf("%s has no case here", tool)
		}
		t.Run(tool, func(t *testing.T) {
			hang := false
			ran := 0
			fake := func(ctx context.Context, _ *Window, _ map[string]any) (string, string, error) {
				ran++
				if hang {
					<-ctx.Done()
					return "", "", ctx.Err()
				}
				return "done", "", nil
			}
			// Refused.
			f := clientToolHarness(t, false)
			clientToolRunners = map[string]func(context.Context, *Window, map[string]any) (string, string, error){tool: fake}
			if result := f.run(t, clientWindow(f.app, "p1"), tool, args); result["error"] != "refused" || ran != 0 {
				t.Fatalf("refused: %v, ran %d", result, ran)
			}
			// Timeout.
			f = clientToolHarness(t, true)
			clientToolRunners = map[string]func(context.Context, *Window, map[string]any) (string, string, error){tool: fake}
			clientToolTimeout, hang = 50*time.Millisecond, true
			if result := f.run(t, clientWindow(f.app, "p1"), tool, args); result["error"] != "timeout" {
				t.Fatalf("timeout: %v", result)
			}
			hang, ran = false, 0
			// The client offline: no panel behind the window.
			if result := f.run(t, &Window{app: f.app}, tool, args); result["error"] != "unavailable" || ran != 0 {
				t.Fatalf("offline: %v, ran %d", result, ran)
			}
			// Across panels.
			bodies := []string{}
			askConsent = func(_ uintptr, body, _ string) bool { bodies = append(bodies, body); return true }
			staging, prod := clientWindow(f.app, "p2"), clientWindow(f.app, "p1")
			f.app.order = []*Window{prod, staging}
			before := len(f.windows)
			if result := f.run(t, staging, tool, args); result["ok"] != true {
				t.Fatalf("allowed: %v", result)
			}
			if f.windows[before] != staging || len(f.windows) != before+1 {
				t.Fatal("the answer went to another panel's window")
			}
			if len(bodies) != 1 || !strings.Contains(bodies[0], "Staging") {
				t.Fatalf("question %q does not name the asking panel", bodies)
			}
		})
	}
}
