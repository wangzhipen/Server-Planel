//go:build windows

package main

import (
	"archive/zip"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBareAddressPrefersHTTPSAndFallsBack(t *testing.T) {
	const secure, plain = "https://p", "http://p"
	answers := func(ofSecure, ofPlain string, delaySecure time.Duration) func(string, string) (string, string) {
		return func(origin, _ string) (string, string) {
			if origin == secure {
				time.Sleep(delaySecure)
				return ofSecure, "fp"
			}
			return ofPlain, ""
		}
	}
	cases := []struct {
		name, ofSecure, ofPlain string
		delay                   time.Duration
		origin, code, plain     string
	}{
		{"https works", "", "", 0, secure, "", ""},
		{"http only", "unreachable", "", 0, plain, "", ""},
		{"https is something else", "notPanel", "", 0, plain, "", ""},
		{"untrusted certificate offers http", "certificate", "", 0, secure, "certificate", plain},
		{"untrusted certificate alone", "certificate", "unreachable", 0, secure, "certificate", ""},
		{"nothing answers", "unreachable", "unreachable", 0, plain, "unreachable", ""},
		{"silent https port does not hold up http", "", "", time.Second, plain, "", ""},
	}
	for _, c := range cases {
		got := bestOfProbes(secure, plain, 50*time.Millisecond, answers(c.ofSecure, c.ofPlain, c.delay))
		if got.origin != c.origin || got.code != c.code || got.plain != c.plain {
			t.Errorf("%s: got %+v", c.name, got)
		}
	}
}

func TestFindPanelHonoursATypedScheme(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { writer.Header().Set("X-Api-Version", "v8") }))
	defer server.Close()
	if got := findPanel(server.URL, "", false); got.origin != server.URL || got.code != "" {
		t.Fatalf("typed http: %+v", got)
	}
	if got := findPanel(strings.TrimPrefix(server.URL, "http://"), "", false); got.origin != server.URL || got.code != "" {
		t.Fatalf("bare address on an http port: %+v", got)
	}
}

func TestAddressListKeepsTheOneInUse(t *testing.T) {
	panel := Panel{URL: "http://a", CertPin: "pa"}
	if list := panel.addressList(); len(list) != 1 || list[0].CertPin != "pa" {
		t.Fatalf("an old panel has its one address: %+v", list)
	}
	panel.useAddress("https://b", "pb")
	if panel.URL != "https://b" || panel.CertPin != "pb" || len(panel.Addresses) != 2 || !panel.hasAddress("http://a") {
		t.Fatalf("after moving: %+v", panel)
	}
	panel.useAddress("http://a", "pa2")
	if panel.URL != "http://a" || panel.CertPin != "pa2" || len(panel.Addresses) != 2 || panel.Addresses[0].CertPin != "pa2" {
		t.Fatalf("after moving back: %+v", panel)
	}
}

func TestDroppingTheAddressInUseMovesOnWithoutIt(t *testing.T) {
	panel := Panel{URL: "http://a", Addresses: []PanelAddress{{URL: "http://a"}, {URL: "https://b", CertPin: "pb"}}}
	if !panel.dropAddress("http://a") {
		t.Fatal("refused")
	}
	panel.useAddress(panel.URL, panel.CertPin)
	if panel.URL != "https://b" || panel.CertPin != "pb" || len(panel.Addresses) != 1 || panel.hasAddress("http://a") {
		t.Fatalf("got %+v", panel)
	}
	if panel.dropAddress("https://b") {
		t.Fatal("the last address went")
	}
	if panel.dropAddress("http://nowhere") {
		t.Fatal("an unknown address was dropped")
	}
}

func TestFailoverNeverLeavesHTTPSForPlainHTTP(t *testing.T) {
	list := []PanelAddress{{URL: "https://a"}, {URL: "http://b"}, {URL: "https://c"}}
	got := failoverCandidates(list, "https://a")
	if len(got) != 1 || got[0].URL != "https://c" {
		t.Fatalf("from https: %+v", got)
	}
	got = failoverCandidates(list, "http://b")
	if len(got) != 2 {
		t.Fatalf("from http: %+v", got)
	}
}

func TestFirstAnsweringGoesByListOrder(t *testing.T) {
	list := []PanelAddress{{URL: "a"}, {URL: "b"}, {URL: "c"}}
	found := firstAnswering(list, func(origin, _ string) (string, string) {
		if origin == "a" {
			return "unreachable", ""
		}
		if origin == "b" {
			time.Sleep(20 * time.Millisecond)
		}
		return "", ""
	})
	if found == nil || found.URL != "b" {
		t.Fatalf("got %+v", found)
	}
	if firstAnswering(list, func(string, string) (string, string) { return "unreachable", "" }) != nil {
		t.Fatal("nothing answers")
	}
}

// Moving address keeps the gateway, its login and its port.
func TestGatewayMovesAddressKeepingTheLogin(t *testing.T) {
	seen := make(chan string, 4)
	serve := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			seen <- name + " " + request.Header.Get("Cookie")
			_, _ = io.WriteString(writer, name)
		}))
	}
	first, second := serve("first"), serve("second")
	defer first.Close()
	defer second.Close()
	gateway, err := startGateway(&Panel{ID: "p-move", URL: first.URL}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.close()
	gateway.cookies["sid"] = sessionCookie{Value: "abc"}
	ask := func() string {
		request := httptest.NewRequest(http.MethodGet, "http://"+gateway.host+"/api/x", nil)
		request.Host = gateway.host
		request.AddCookie(&http.Cookie{Name: gateway.cookieName, Value: gateway.secret})
		recorder := httptest.NewRecorder()
		gateway.ServeHTTP(recorder, request)
		return <-seen
	}
	if got := ask(); got != "first sid=abc" {
		t.Fatalf("before: %q", got)
	}
	if err := gateway.setRoute(second.URL, ""); err != nil {
		t.Fatal(err)
	}
	if got := ask(); got != "second sid=abc" {
		t.Fatalf("after: %q", got)
	}
}

// Several windows asking at once is one check, so one outage is one miss.
func TestPanelCheckIsSharedBetweenWindows(t *testing.T) {
	var asked atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		asked.Add(1)
		<-release
	}))
	defer server.Close()
	gateway, err := startGateway(&Panel{ID: "p-shared", URL: server.URL}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.close()
	first, second := gateway.checkPanel(), gateway.checkPanel()
	if first != second {
		t.Fatal("two checks under way")
	}
	close(release)
	<-first.done
	if asked.Load() != 1 || first.result["online"] != true {
		t.Fatalf("asked %d times, result %v", asked.Load(), first.result)
	}
	if gateway.checkPanel() == first {
		t.Fatal("a finished check was reused")
	}
}

func TestProxySettingsAccepted(t *testing.T) {
	for _, ok := range []string{"", "system", "http://10.0.0.1:3128", "socks5://proxy.lan:1080", "https://p.lan"} {
		if !validProxySetting(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"http://user:pass@p:1", "ftp://p:1", "p:3128", "http://p:1/path", "http://", "direct"} {
		if validProxySetting(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestWindowsProxySettingIsRead(t *testing.T) {
	at := func(raw string) *url.URL { parsed, _ := url.Parse(raw); return parsed }
	cases := []struct{ server, bypass, target, want string }{
		{"10.0.0.1:3128", "", "http://panel.example.com", "http://10.0.0.1:3128"},
		{"", "", "http://panel.example.com", ""},
		{"10.0.0.1:3128", "*.corp.lan;<local>", "https://panel.corp.lan", ""},
		{"10.0.0.1:3128", "*.corp.lan;<local>", "http://panel:8080", ""},
		{"10.0.0.1:3128", "10.1.*", "http://10.1.2.3:8080", ""},
		{"10.0.0.1:3128", "", "http://127.0.0.1:8080", ""},
		{"http=h:1;https=s:2", "", "https://x.com", "http://s:2"},
		{"http=h:1;https=s:2", "", "ws://x.com", "http://h:1"},
		{"socks=k:9", "", "https://x.com", "socks5://k:9"},
	}
	for _, c := range cases {
		got := ""
		if proxy := pickWindowsProxy(c.server, c.bypass, at(c.target)); proxy != nil {
			got = proxy.String()
		}
		if got != c.want {
			t.Errorf("%s with %q/%q: got %q", c.target, c.server, c.bypass, got)
		}
	}
}

// A chosen proxy carries the panel's requests, and the certificate is read through it.
func TestPanelRequestsGoThroughTheChosenProxy(t *testing.T) {
	panel := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { writer.Header().Set("X-Api-Version", "v8") }))
	defer panel.Close()
	var tunnels atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodConnect {
			http.Error(writer, "only CONNECT", http.StatusMethodNotAllowed)
			return
		}
		tunnels.Add(1)
		upstream, err := net.Dial("tcp", request.Host)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusBadGateway)
			return
		}
		client, _, _ := writer.(http.Hijacker).Hijack()
		_, _ = client.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
		go func() { _, _ = io.Copy(upstream, client) }()
		_, _ = io.Copy(client, upstream)
	}))
	defer proxy.Close()
	setProxySetting(proxy.URL)
	defer setProxySetting("")
	code, fingerprint := probePanel(panel.URL, "")
	if code != "certificate" || fingerprint == "" {
		t.Fatalf("got %q %q", code, fingerprint)
	}
	if code, _ := probePanel(panel.URL, fingerprint); code != "" {
		t.Fatalf("with the pin: %q", code)
	}
	if tunnels.Load() < 3 {
		t.Fatalf("only %d connections went through the proxy", tunnels.Load())
	}
}

func TestDiagnosticsTakeOutWhatShouldNotLeave(t *testing.T) {
	names := map[string]string{"http://10.1.2.3:8080": "panel-1-address-1", "10.1.2.3:8080": "panel-1-address-1"}
	input := strings.Join([]string{
		`update check: Get "http://10.1.2.3:8080/desktop/update.json": dial tcp 10.1.2.3:8080: connection refused`,
		`dial https://panel.example.com/x from 192.168.1.9 and 127.0.0.1:17800`,
		`token=abcdef password: hunter2 Authorization: Bearer zzz cookie="sp=1"`,
		`hash 0123456789abcdef0123456789abcdef01234567 base64 QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVphYmNkZWZnaGlqa2w=`,
		`open C:\Users\alice\AppData\Local\ServerPanel\config.json`,
		`	github.com/dapenginfo/server-panel-v4/desktop/main.go:146 +0x4f7`,
	}, "\n")
	got := redactLog(input, names)
	for _, leak := range []string{"10.1.2.3", "panel.example.com", "192.168.1.9", "abcdef,", "hunter2", "zzz", "sp=1", "0123456789abcdef", "QUJDREVG", "alice"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q survived:\n%s", leak, got)
		}
	}
	for _, kept := range []string{"panel-1-address-1", "connection refused", "127.0.0.1:17800", `C:\Users\[user]\AppData`, "github.com/dapenginfo/server-panel-v4/desktop/main.go:146"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q is gone:\n%s", kept, got)
		}
	}
}

func TestAddressKindSaysNoAddress(t *testing.T) {
	cases := map[string]string{"http://10.0.0.1:8080": "http, private", "https://8.8.8.8": "https, public", "https://x.lan": "https, name", "http://127.0.0.1": "http, loopback"}
	for origin, want := range cases {
		if got := addressKind(origin); got != want {
			t.Errorf("%s: %s", origin, got)
		}
	}
}

func TestDiagnosticsFileHoldsRedactedLogsOnly(t *testing.T) {
	dir := t.TempDir()
	previous := dataDirVal
	dataDirVal = dir
	defer func() { dataDirVal = previous }()
	_ = os.WriteFile(filepath.Join(dir, "desktop.log"), []byte("update check: dial tcp 10.9.8.7:8080: refused token=s3cret\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"certPin":"never"}`), 0o600)
	dest := filepath.Join(dir, "out.zip")
	if err := writeDiagnostics(dest, "summary line\n", map[string]string{"10.9.8.7:8080": "panel-1-address-1"}); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	names := []string{}
	all := ""
	for _, file := range archive.File {
		names = append(names, file.Name)
		reader, _ := file.Open()
		raw, _ := io.ReadAll(reader)
		reader.Close()
		all += string(raw)
	}
	if strings.Join(names, ",") != "summary.txt,desktop.log" {
		t.Fatalf("files: %v", names)
	}
	if strings.Contains(all, "10.9.8.7") || strings.Contains(all, "s3cret") || strings.Contains(all, "never") || !strings.Contains(all, "panel-1-address-1") {
		t.Fatalf("content:\n%s", all)
	}
	if _, err := os.Stat(dest + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("temporary file left behind")
	}
}
