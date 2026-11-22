//go:build windows

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestAIBrowserAddresses(t *testing.T) {
	relay := "127.0.0.1:50123"
	ports := map[string]bool{"50999": true}
	for raw, want := range map[string]string{
		"http://localhost:5173/":                        "local",
		"localhost:3000":                                "local",
		"http://127.0.0.1:8080/x":                       "local",
		"http://[::1]:8080/":                            "local",
		"http://192.168.1.20/":                          "local",
		"http://10.0.0.5:9000/":                         "local",
		"http://100.101.1.2/":                           "local",
		"http://nas.local/":                             "local",
		"http://app.test/":                              "local",
		"/ai-preview/0123456789abcdef0123456789abcdef/": "preview",
		"http://127.0.0.1:50123/ai-preview/x/":          "preview",
		"http://127.0.0.1:50123/api/v8/me":              "",
		"http://127.0.0.1:50999/app/":                   "",
		"http://localhost:50999/app/":                   "",
		"https://example.com/":                          "",
		"http://8.8.8.8/":                               "",
		"http://172.32.0.1/":                            "",
	} {
		target, err := aiBrowserTarget(raw, "http://"+relay)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got := aiBrowserVerdict(target, relay, ports); got != want {
			t.Errorf("%s = %q, want %q", raw, got, want)
		}
	}
	for _, raw := range []string{"file:///C:/Windows/win.ini", "javascript:alert(1)", "ftp://host/", ""} {
		if _, err := aiBrowserTarget(raw, "http://"+relay); err == nil {
			t.Errorf("%q was accepted", raw)
		}
	}
	// An allowed outside site stays allowed while the client runs.
	target, _ := aiBrowserTarget("https://example.com/docs", "")
	allowAIBrowserSite("example.com")
	if got := aiBrowserVerdict(target, relay, ports); got != "site" {
		t.Fatalf("allowed site = %q", got)
	}
	// Credentials in an address are dropped.
	if target, _ := aiBrowserTarget("http://user:secret@localhost:3000/", ""); target.User != nil {
		t.Fatal("kept the credentials")
	}
}

func TestPreviewRelay(t *testing.T) {
	var seen *http.Request
	panel := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen = request
		http.SetCookie(writer, &http.Cookie{Name: "sp_session", Value: "x"})
		_, _ = io.WriteString(writer, "preview "+request.URL.Path)
	}))
	defer panel.Close()
	g := &Gateway{hasPanel: true, relayStop: make(chan struct{})}
	defer close(g.relayStop)
	if err := g.setRoute(panel.URL, ""); err != nil {
		t.Fatal(err)
	}
	origin, err := g.previewRelay()
	if err != nil {
		t.Fatal(err)
	}
	request, _ := http.NewRequest("GET", origin+"/ai-preview/abc/index.html", nil)
	request.Header.Set("Cookie", "sp_session=stolen")
	request.Header.Set("Authorization", "Bearer x")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if string(body) != "preview /ai-preview/abc/index.html" {
		t.Fatalf("body = %q", body)
	}
	if seen.Header.Get("Cookie") != "" || seen.Header.Get("Authorization") != "" {
		t.Fatalf("forwarded credentials: %v", seen.Header)
	}
	if response.Header.Get("Set-Cookie") != "" {
		t.Fatal("passed a cookie back")
	}
	response, err = http.Get(origin + "/api/v8/me")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("non-preview path = %d", response.StatusCode)
	}
}

// TestAIBrowserScripts checks the page scripts parse, with node when it is
// installed.
func TestAIBrowserScripts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	dir := t.TempDir()
	for name, script := range map[string]string{"init.js": aiBrowserInit, "page.js": aiBrowserPage} {
		path := dir + "\\" + name
		if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(node, "--check", path).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, strings.TrimSpace(string(output)))
		}
	}
}
