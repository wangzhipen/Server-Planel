package web

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

var nonceAttr = regexp.MustCompile(`<script nonce="([^"]+)"`)

func appResponse(t *testing.T, index string) *httptest.ResponseRecorder {
	t.Helper()
	services := NewTestServices()
	services.StaticFS = fstest.MapFS{"static/react/index.html": &fstest.MapFile{Data: []byte(index)}}
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/app/hosts", nil)
	request.Host = "panel.example.com:8443"
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("app: %d", response.Code)
	}
	return response
}

func TestAppPageScriptsCarryTheResponseNonce(t *testing.T) {
	t.Setenv("PANEL_CSP", "enforce")
	response := appResponse(t, `<html><head><script>theme()</script><script type="module" src="/static/react/assets/index.js"></script></head><body><scripts-not-a-tag></body></html>`)
	policy := response.Header().Get("Content-Security-Policy")
	matches := nonceAttr.FindAllStringSubmatch(response.Body.String(), -1)
	if len(matches) != 2 || matches[0][1] != matches[1][1] {
		t.Fatalf("script tags: %s", response.Body.String())
	}
	if strings.Contains(response.Body.String(), "<scripts-not-a-tag nonce") {
		t.Fatal("nonce added to something that is not a script tag")
	}
	for _, want := range []string{"'nonce-" + matches[0][1] + "'", "script-src 'self'", "connect-src 'self' ws://panel.example.com:8443 wss://panel.example.com:8443", "object-src 'none'", "frame-ancestors 'none'", "report-uri /csp-report"} {
		if !strings.Contains(policy, want) {
			t.Fatalf("policy lacks %q: %s", want, policy)
		}
	}
	if strings.Contains(policy, "'unsafe-inline'") && strings.Contains(strings.Split(strings.Split(policy, "script-src")[1], ";")[0], "unsafe-inline") {
		t.Fatalf("scripts allow inline code: %s", policy)
	}
	again := appResponse(t, `<script>x()</script>`)
	if nonceAttr.FindStringSubmatch(again.Body.String())[1] == matches[0][1] {
		t.Fatal("the nonce must change per response")
	}
}

func TestPolicyIsEnforcedUnlessReportOnlyIsAskedFor(t *testing.T) {
	for _, mode := range []string{"", "  ", "enforced", "REPORT_ONLY", "yes"} {
		t.Setenv("PANEL_CSP", mode)
		response := appResponse(t, `<script>x()</script>`)
		if got := response.Header().Get("Content-Security-Policy"); !strings.Contains(got, "script-src 'self'") {
			t.Fatalf("PANEL_CSP=%q: enforced policy %q", mode, got)
		}
		if report := response.Header().Get("Content-Security-Policy-Report-Only"); report != "" {
			t.Fatalf("PANEL_CSP=%q: report-only header %q", mode, report)
		}
	}
}

func TestReportOnlyModeStillRefusesFraming(t *testing.T) {
	t.Setenv("PANEL_CSP", " Report-Only ")
	response := appResponse(t, `<script>x()</script>`)
	if got := response.Header().Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
		t.Fatalf("enforced policy: %q", got)
	}
	if report := response.Header().Get("Content-Security-Policy-Report-Only"); !strings.Contains(report, "script-src") {
		t.Fatalf("report-only policy: %q", report)
	}
	t.Setenv("PANEL_CSP", "off")
	off := appResponse(t, `<script>x()</script>`)
	if off.Header().Get("Content-Security-Policy-Report-Only") != "" || strings.Contains(off.Body.String(), "nonce") {
		t.Fatalf("off mode: %v", off.Header())
	}
}

func TestPolicyIgnoresAForgedHost(t *testing.T) {
	policy := pagePolicy("evil.com; script-src *", "n")
	if strings.Contains(policy, "evil.com") {
		t.Fatalf("host injected into the policy: %s", policy)
	}
	if !strings.Contains(pagePolicy("[::1]:8443", "n"), "ws://[::1]:8443") {
		t.Fatal("IPv6 host")
	}
}

func TestLoginPageScriptsCarryTheHeaderNonce(t *testing.T) {
	t.Setenv("PANEL_CSP", "enforce")
	server := NewServer(NewTestServices())
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/login", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("login: %d", response.Code)
	}
	body := response.Body.String()
	policy := response.Header().Get("Content-Security-Policy")
	nonces := nonceAttr.FindAllStringSubmatch(body, -1)
	if len(nonces) == 0 {
		t.Fatal("no nonce on the login scripts")
	}
	for _, nonce := range nonces {
		if !strings.Contains(policy, "'nonce-"+nonce[1]+"'") {
			t.Fatalf("nonce %q not in %s", nonce[1], policy)
		}
	}
	if strings.Contains(body, "<script>") {
		t.Fatal("an inline script without the nonce would be blocked")
	}
	if regexp.MustCompile(`\son[a-z]+="`).MatchString(body) {
		t.Fatal("inline event handlers are blocked by the policy")
	}
}

func TestCSPReportLogsEachViolationOnceWithoutQueries(t *testing.T) {
	reportedViolations = &cspReports{seen: map[string]bool{}}
	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(previous) })
	server := NewServer(NewTestServices())
	send := func(method, body string) int {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(method, cspReportPath, strings.NewReader(body)))
		return response.Code
	}
	report := `{"csp-report":{"document-uri":"https://panel/app/hosts?token=secret","effective-directive":"script-src-elem","blocked-uri":"https://cdn.example.com/x.js?k=secret","source-file":"https://panel/app/hosts","line-number":3}}`
	for i := 0; i < 3; i++ {
		if code := send(http.MethodPost, report); code != http.StatusNoContent {
			t.Fatalf("report: %d", code)
		}
	}
	text := logged.String()
	if strings.Count(text, "csp violation") != 1 || !strings.Contains(text, "script-src-elem blocked https://cdn.example.com on /app/hosts") {
		t.Fatalf("log: %s", text)
	}
	if strings.Contains(text, "secret") {
		t.Fatalf("query strings must not be logged: %s", text)
	}
	if code := send(http.MethodGet, ""); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", code)
	}
	if code := send(http.MethodPost, "{not json"); code != http.StatusBadRequest {
		t.Fatalf("bad json: %d", code)
	}
	if code := send(http.MethodPost, `{"csp-report":{"effective-directive":"x","blocked-uri":"`+strings.Repeat("a", 20000)+`"}}`); code != http.StatusBadRequest {
		t.Fatalf("oversized report: %d", code)
	}
	for i := 0; i < 600; i++ {
		reportedViolations.first(strings.Repeat("k", i))
	}
	if len(reportedViolations.seen) > 500 {
		t.Fatal("the violation set must stay bounded")
	}
}

func TestPreviewFrameIsSandboxedAndFramableByThePanel(t *testing.T) {
	server := NewServer(NewTestServices())
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/preview-frame", nil))
	header := response.Header()
	if response.Code != http.StatusOK || !strings.HasPrefix(header.Get("Content-Security-Policy"), "sandbox allow-scripts ") {
		t.Fatalf("preview: %d %v", response.Code, header)
	}
	if strings.Contains(header.Get("Content-Security-Policy"), "allow-same-origin") {
		t.Fatal("the preview must not share the panel's origin")
	}
	if header.Get("X-Frame-Options") != "SAMEORIGIN" || !strings.Contains(header.Get("Content-Security-Policy"), "frame-ancestors 'self'") {
		t.Fatalf("framing: %v", header)
	}
	if !strings.Contains(response.Body.String(), "e.source!==parent") {
		t.Fatal("the frame must only take HTML from its parent")
	}
}
