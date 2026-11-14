//go:build windows

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// gatewayFixture is a gateway in front of a fake panel, with a client already
// past the one-time key.
func gatewayFixture(t *testing.T, panel http.Handler) (*Gateway, *http.Client, *httptest.Server) {
	t.Helper()
	dataDirVal = t.TempDir()
	server := httptest.NewServer(panel)
	t.Cleanup(server.Close)
	gateway, err := startGateway(&Panel{ID: "p-test", URL: server.URL}, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gateway.close)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Get(gateway.bootURL("/app/"))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusFound || response.Header.Get("Location") != "/app/" {
		t.Fatalf("open: %d %q", response.StatusCode, response.Header.Get("Location"))
	}
	cookies := response.Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("gateway cookie: %+v", cookies)
	}
	client.Transport = cookieTransport{cookie: cookies[0]}
	return gateway, client, server
}

type cookieTransport struct{ cookie *http.Cookie }

func (c cookieTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request.AddCookie(c.cookie)
	return http.DefaultTransport.RoundTrip(request)
}

func TestGatewayRefusesWhatDidNotComeFromTheClient(t *testing.T) {
	reached := false
	gateway, client, _ := gatewayFixture(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))

	// No cookie: another program on this computer.
	response, err := http.Get(gateway.origin + "/api/v8/hosts")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("no cookie: %d", response.StatusCode)
	}
	// A key only works once.
	key := gateway.bootURL("/app/")
	first, _ := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Get(key)
	first.Body.Close()
	second, _ := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Get(key)
	second.Body.Close()
	if first.StatusCode != http.StatusFound || second.StatusCode != http.StatusForbidden {
		t.Fatalf("key reuse: %d then %d", first.StatusCode, second.StatusCode)
	}
	// A rebound name.
	rebound, _ := http.NewRequest(http.MethodGet, gateway.origin+"/api/v8/hosts", nil)
	rebound.Host = "evil.test"
	response, err = client.Do(rebound)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("wrong host: %d", response.StatusCode)
	}
	// Another site's page, even with the cookie.
	forged, _ := http.NewRequest(http.MethodPost, gateway.origin+"/api/v8/hosts", nil)
	forged.Header.Set("Origin", "https://evil.test")
	response, err = client.Do(forged)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign origin: %d", response.StatusCode)
	}
	if reached {
		t.Fatal("a refused request reached the panel")
	}
}

func TestGatewayKeepsTheLoginAwayFromThePage(t *testing.T) {
	var sawCookie, sawOrigin, sawHost string
	gateway, client, server := gatewayFixture(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		sawCookie, sawOrigin, sawHost = request.Header.Get("Cookie"), request.Header.Get("Origin"), request.Host
		switch request.URL.Path {
		case "/login":
			http.SetCookie(writer, &http.Cookie{Name: "panel_session", Value: "s3cret", Path: "/", HttpOnly: true, Expires: time.Now().Add(time.Hour)})
			writer.Header().Set("Strict-Transport-Security", "max-age=31536000")
			http.Redirect(writer, request, "http://"+request.Host+"/servers", http.StatusFound)
		case "/logout":
			http.SetCookie(writer, &http.Cookie{Name: "panel_session", Value: "", Path: "/", MaxAge: -1})
			http.Redirect(writer, request, "/login", http.StatusFound)
		case "/status/x":
			writer.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(writer, "<p>page</p>")
		default:
			_, _ = io.WriteString(writer, "{}")
		}
	}))
	target, _ := url.Parse(server.URL)

	post, _ := http.NewRequest(http.MethodPost, gateway.origin+"/login", strings.NewReader("username=a"))
	post.Header.Set("Origin", gateway.origin)
	response, err := client.Do(post)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if len(response.Cookies()) != 0 {
		t.Fatalf("the session cookie reached the page: %v", response.Cookies())
	}
	if response.Header.Get("Location") != "/servers" {
		t.Fatalf("redirect not made local: %q", response.Header.Get("Location"))
	}
	if response.Header.Get("Strict-Transport-Security") != "" {
		t.Fatal("HSTS would stick to the loopback origin")
	}
	if sawOrigin != server.URL || sawHost != target.Host {
		t.Fatalf("panel saw origin %q host %q", sawOrigin, sawHost)
	}

	// Later requests carry the login, and never the gateway's own cookie.
	response, err = client.Get(gateway.origin + "/api/v8/hosts")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if sawCookie != "panel_session=s3cret" {
		t.Fatalf("panel saw cookies %q", sawCookie)
	}

	// On disk it is sealed, and comes back for the next start.
	sealed, err := os.ReadFile(gateway.sessionPath())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("s3cret")) {
		t.Fatal("the login is on disk in the clear")
	}
	again := &Gateway{hasPanel: true, panel: gateway.panel, cookies: map[string]sessionCookie{}}
	again.loadSession()
	if again.cookies["panel_session"].Value != "s3cret" {
		t.Fatalf("login not restored: %+v", again.cookies)
	}

	// A page the panel renders cannot act as the client.
	response, err = client.Get(gateway.origin + "/status/x")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if !strings.Contains(response.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("panel page not sandboxed: %q", response.Header.Get("Content-Security-Policy"))
	}

	// Signing out forgets it everywhere.
	response, err = client.Get(gateway.origin + "/logout")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if gateway.hasSession() {
		t.Fatal("still signed in after logout")
	}
	if _, err := os.Stat(gateway.sessionPath()); !os.IsNotExist(err) {
		t.Fatalf("login file left behind: %v", err)
	}
}

func TestGatewayKeepsASessionLoginOffTheDisk(t *testing.T) {
	gateway, client, _ := gatewayFixture(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.SetCookie(writer, &http.Cookie{Name: "panel_session", Value: "s3cret", Path: "/"})
	}))
	response, err := client.Post(gateway.origin+"/login", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if !gateway.hasSession() {
		t.Fatal("not signed in")
	}
	if _, err := os.Stat(gateway.sessionPath()); !os.IsNotExist(err) {
		t.Fatal("a login without 'keep me signed in' must not be saved")
	}
}

func TestGatewayServesItsOwnPagesAndReportsAnUnreachablePanel(t *testing.T) {
	gateway, client, server := gatewayFixture(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(writer, "panel:"+request.URL.Path)
	}))
	read := func(path string) (*http.Response, string) {
		t.Helper()
		response, err := client.Get(gateway.origin + path)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		return response, string(body)
	}
	for _, path := range []string{"/app/", "/app/hosts/x/terminal", "/login"} {
		response, body := read(path)
		if strings.HasPrefix(body, "panel:") || !strings.Contains(response.Header.Get("Content-Type"), "text/html") {
			t.Fatalf("%s came from the panel: %q", path, body)
		}
		if !strings.Contains(response.Header.Get("Content-Security-Policy"), "ws://"+gateway.host) {
			t.Fatalf("%s policy: %q", path, response.Header.Get("Content-Security-Policy"))
		}
	}
	if _, body := read("/__panel/login"); body != "panel:/login" {
		t.Fatalf("panel login page: %q", body)
	}
	if _, body := read("/api/v8/hosts"); body != "panel:/api/v8/hosts" {
		t.Fatalf("api: %q", body)
	}
	if _, body := read("/__gateway/boot.js"); !strings.Contains(body, "__SP_DESKTOP__") || !strings.Contains(body, server.URL) {
		t.Fatalf("boot: %q", body)
	}
	server.Close()
	response, body := read("/api/v8/hosts")
	if response.StatusCode != http.StatusBadGateway || !strings.Contains(body, "panel_unreachable") {
		t.Fatalf("down: %d %q", response.StatusCode, body)
	}
	if _, body := read("/__gateway/health"); !strings.Contains(body, `"online":false`) {
		t.Fatalf("health: %q", body)
	}
}

func TestSealedDataOpensOnlyUnchanged(t *testing.T) {
	sealed, err := protectData([]byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	opened, err := unprotectData(sealed)
	if err != nil || string(opened) != "hello" {
		t.Fatalf("got %q, %v", opened, err)
	}
	sealed[len(sealed)/2] ^= 0xFF
	if _, err := unprotectData(sealed); err == nil {
		t.Fatal("tampered data opened")
	}
}

func TestNativeRequestsOnlyCountFromTheClientsOwnPages(t *testing.T) {
	gateway := &Gateway{origin: "http://127.0.0.1:17800"}
	w := &Window{gateway: gateway}
	for source, want := range map[string]bool{
		"http://127.0.0.1:17800/app/":          true,
		"http://127.0.0.1:17800/app/hosts/a/b": true,
		"http://127.0.0.1:17800/login":         true,
		"http://127.0.0.1:17800/status/x":      false, // rendered by the panel
		"http://127.0.0.1:17800/applesauce":    false,
		"http://127.0.0.1:17801/app/":          false, // another panel's gateway
		"https://evil.test/app/":               false,
		"data:text/html,x":                     false,
	} {
		if got := w.trustedSource(source); got != want {
			t.Errorf("%s: got %v", source, got)
		}
	}
}

// Only a client started with --debug-port tells its pages to expose the
// shell's tab actions for the smoke test.
func TestBootAnnouncesDebugOnlyWithADebugPort(t *testing.T) {
	saved := debugPortVal
	defer func() { debugPortVal = saved }()
	boot := func() string {
		recorder := httptest.NewRecorder()
		(&Gateway{}).serveBoot(recorder)
		return recorder.Body.String()
	}
	debugPortVal = 0
	if strings.Contains(boot(), `"debug"`) {
		t.Fatal("a normal start must not announce debug")
	}
	debugPortVal = 9333
	if !strings.Contains(boot(), `"debug":true`) {
		t.Fatal("a --debug-port start should announce debug")
	}
}
