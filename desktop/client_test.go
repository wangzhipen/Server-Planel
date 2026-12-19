//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestNormalizePanelURLKeepsOnlyTheOrigin(t *testing.T) {
	cases := map[string]string{
		"1.2.3.4:8080":            "http://1.2.3.4:8080",
		" http://x.test/app/  ":   "http://x.test",
		"https://x.test:8443/a?b": "https://x.test:8443",
	}
	for input, want := range cases {
		got, err := normalizePanelURL(input)
		if err != nil || got != want {
			t.Fatalf("%q: got %q, %v", input, got, err)
		}
	}
	for _, input := range []string{"", "ftp://x.test", "file:///c:/x"} {
		if _, err := normalizePanelURL(input); err == nil {
			t.Fatalf("%q should be refused", input)
		}
	}
}

func TestDeepLinkCannotLeaveThePanel(t *testing.T) {
	origin, path, ok := parseDeepLink("serverpanel://open?panel=http://1.2.3.4:8080&path=/hosts/h1/terminal")
	if !ok || origin != "http://1.2.3.4:8080" || path != "/hosts/h1/terminal" {
		t.Fatalf("got %q %q %v", origin, path, ok)
	}
	for _, link := range []string{
		"serverpanel://open?path=//evil.test",
		"serverpanel://open?path=https://evil.test",
		`serverpanel://open?path=/\evil.test`,
		"serverpanel://other?path=/x",
		"http://open?path=/x",
	} {
		if _, _, ok := parseDeepLink(link); ok {
			t.Fatalf("%s should be refused", link)
		}
	}
}

func TestNewerVersionComparesNumbers(t *testing.T) {
	if !newerVersion("1.0.10", "1.0.9") || !newerVersion("1.1", "1.0.9") {
		t.Fatal("higher versions should count as newer")
	}
	if newerVersion("1.0.0", "1.0.0") || newerVersion("0.9.9", "1.0.0") || newerVersion("nonsense", "1.0.0") {
		t.Fatal("equal, lower and unreadable versions are not newer")
	}
}

func TestUpdateMustBeSignedForThisVersionAndFile(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	original := updatePublicKey
	updatePublicKey = base64.StdEncoding.EncodeToString(public)
	defer func() { updatePublicKey = original }()
	digest := "ab12"
	sign := func(version string) string {
		return base64.StdEncoding.EncodeToString(ed25519.Sign(private, signedMessage(version, digest)))
	}
	info := &UpdateInfo{Version: "1.2.0", SHA256: digest, Signature: sign("1.2.0")}
	if err := verifyUpdate(info, digest); err != nil {
		t.Fatalf("a good update was refused: %v", err)
	}
	if err := verifyUpdate(info, "ffff"); err == nil {
		t.Fatal("a file that does not match its checksum was accepted")
	}
	replayed := &UpdateInfo{Version: "9.0.0", SHA256: digest, Signature: sign("1.2.0")}
	if err := verifyUpdate(replayed, digest); err == nil {
		t.Fatal("an old signature was accepted for a new version")
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	forged := &UpdateInfo{Version: "1.2.0", SHA256: digest, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(other, signedMessage("1.2.0", digest)))}
	if err := verifyUpdate(forged, digest); err == nil {
		t.Fatal("a signature from another key was accepted")
	}
	// Dual-key rotation: comments and blank lines are ignored, and either key verifies.
	otherPub := other.Public().(ed25519.PublicKey)
	updatePublicKey = "# primary\n" + base64.StdEncoding.EncodeToString(public) + "\n\n# next\n" + base64.StdEncoding.EncodeToString(otherPub) + "\n"
	if err := verifyUpdate(info, digest); err != nil {
		t.Fatalf("primary key failed under dual-key rotation: %v", err)
	}
	if err := verifyUpdate(forged, digest); err != nil {
		t.Fatalf("secondary key failed under dual-key rotation: %v", err)
	}
}

func TestShipsWithAnUpdateKey(t *testing.T) {
	keys, err := parseUpdatePublicKeys(updatePublicKey)
	if err != nil || len(keys) == 0 {
		t.Fatalf("update_public_key.txt has no usable public key: %v", err)
	}
}

func trimmed(value string) string {
	for len(value) > 0 && (value[len(value)-1] == '\n' || value[len(value)-1] == '\r' || value[len(value)-1] == ' ') {
		value = value[:len(value)-1]
	}
	return value
}

func TestCreateShortcutWritesALink(t *testing.T) {
	procCoInitializeEx.Call(0, 2)
	target, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "test.lnk")
	createShortcut(path, target)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no shortcut written: %v", err)
	}
	if len(raw) < 4 || raw[0] != 0x4C {
		t.Fatal("the file is not a shell link")
	}
}

func TestDevToolsStayOffUnlessAsked(t *testing.T) {
	for _, arg := range browserArgs(0) {
		if strings.HasPrefix(arg, "--remote-debugging-port") {
			t.Fatalf("got %s", arg)
		}
	}
}

func TestRotateLogMovesOnlyAnOversizedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desktop.log")
	if err := os.WriteFile(path, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	rotateLog(path, 10)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("a small log moved: %v", err)
	}
	rotateLog(path, 3)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a large log stayed: %v", err)
	}
	if raw, err := os.ReadFile(path + ".1"); err != nil || string(raw) != "12345" {
		t.Fatalf("rotated log: %q %v", raw, err)
	}
}

func TestTrayHostPathNamesTheHostAndModule(t *testing.T) {
	hosts := []trayHost{{ID: "a"}, {ID: "b/c"}}
	for command, want := range map[int]string{
		trayHostFirst:                       "/hosts/a",
		trayHostFirst + 2:                   "/hosts/a/terminal",
		trayHostFirst + trayHostActions + 1: "/hosts/b%2Fc/monitoring",
		trayHostFirst + trayHostActions*2:   "",
		trayHostFirst + len(trayActions):    "",
		trayQuit:                            "",
	} {
		if got := trayHostPath(hosts, command); got != want {
			t.Fatalf("command %d: %q, want %q", command, got, want)
		}
	}
}

func TestTrayAddsPanelsUpAndForgetsClosedOnes(t *testing.T) {
	tray := &Tray{}
	tray.report("a").alerts = 2
	tray.report("a").hosts = []trayHost{{ID: "h1", Online: true}}
	tray.report("b").alerts = 3
	tray.report("b").hosts = []trayHost{{ID: "h2"}}
	tray.report("b").down = true
	tray.sum()
	if tray.alerts != 5 || !tray.panelDown || len(tray.hosts) != 2 || tray.onlineHosts() != 1 {
		t.Fatalf("alerts %d down %v hosts %d", tray.alerts, tray.panelDown, len(tray.hosts))
	}
	if tray.hosts[1].panel != "b" {
		t.Fatalf("host's panel: %q", tray.hosts[1].panel)
	}
	if tray.firstWithAlerts() != "a" {
		t.Fatalf("first with alerts: %q", tray.firstWithAlerts())
	}
	// A second report from a panel replaces that panel's numbers only.
	tray.report("a").alerts = 0
	tray.sum()
	if tray.alerts != 3 || tray.firstWithAlerts() != "b" {
		t.Fatalf("after a's alerts cleared: %d %q", tray.alerts, tray.firstWithAlerts())
	}
	kept := tray.reports[:0:0]
	for _, report := range tray.reports {
		if report.panel == "a" {
			kept = append(kept, report)
		}
	}
	tray.reports = kept
	tray.sum()
	if tray.alerts != 0 || tray.panelDown || len(tray.hosts) != 1 {
		t.Fatalf("after b closed: %d %v %d", tray.alerts, tray.panelDown, len(tray.hosts))
	}
}

func TestPanelLabelPrefersTheName(t *testing.T) {
	if got := (&Panel{URL: "https://a.example:8080"}).label(); got != "a.example:8080" {
		t.Fatal(got)
	}
	if got := (&Panel{Name: "office", URL: "http://a"}).label(); got != "office" {
		t.Fatal(got)
	}
}

func TestBadgeMarksTheCornerAndKeepsTheRest(t *testing.T) {
	source, err := icoPNG(appIcoData, 32)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := badgedPNG(source)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := png.Decode(bytes.NewReader(source))
	after, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, _, a := after.At(23, 23).RGBA(); r>>8 != 0xE5 || g>>8 != 0x48 || a>>8 != 0xFF {
		t.Fatalf("dot color: %v", after.At(23, 23))
	}
	if after.At(8, 8) != before.At(8, 8) {
		t.Fatal("the rest of the icon changed")
	}
	if _, err := icoPNG(appIcoData, 33); err == nil {
		t.Fatal("found a size the icon does not have")
	}
}

func TestWindowsAcceptsTheBadgedIcon(t *testing.T) {
	if loadBadgedIcon() == 0 {
		t.Fatal("no icon handle")
	}
}

func TestCleanFileNameIsSafeOnWindows(t *testing.T) {
	for name, want := range map[string]string{
		"report.tar.gz": "report.tar.gz",
		"a/b\\c:d?.txt": "a_b_c_d_.txt",
		"name. ":        "name",
		"CON.txt":       "downloadCON.txt",
		"":              "download",
		"日志 2026.log":   "日志 2026.log",
	} {
		if got := cleanFileName(name); got != want {
			t.Fatalf("%q: %q, want %q", name, got, want)
		}
	}
}

func serveDownload(handler http.HandlerFunc) (*http.Client, *http.Request, func()) {
	server := httptest.NewServer(handler)
	request, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	return server.Client(), request, server.Close
}

func TestFetchToFileMovesAFinishedFileIntoPlace(t *testing.T) {
	body := []byte("the whole file")
	sum := sha256.Sum256(body)
	client, request, stop := serveDownload(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Content-SHA256", hex.EncodeToString(sum[:]))
		w.Write(body)
	})
	defer stop()
	dest := filepath.Join(t.TempDir(), "out.bin")
	var last int64
	if err := fetchToFile(context.Background(), client, request, dest, time.Minute, func(done, _ int64) { last = done }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if string(got) != string(body) || last != int64(len(body)) {
		t.Fatalf("saved %q, progress %d", got, last)
	}
	if _, err := os.Stat(dest + ".part"); err == nil {
		t.Fatal("partial file left behind")
	}
}

func TestFetchToFileFailureKeepsTheFileAlreadyThere(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"checksum": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Content-SHA256", strings.Repeat("0", 64))
			w.Write([]byte("wrong"))
		},
		"denied": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) },
		"cut short": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			w.Write([]byte("short"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, request, stop := serveDownload(handler)
			defer stop()
			dest := filepath.Join(t.TempDir(), "out.bin")
			os.WriteFile(dest, []byte("older"), 0o600)
			if err := fetchToFile(context.Background(), client, request, dest, time.Minute, func(_, _ int64) {}); err == nil {
				t.Fatal("no error")
			}
			if got, _ := os.ReadFile(dest); string(got) != "older" {
				t.Fatalf("file replaced with %q", got)
			}
			if _, err := os.Stat(dest + ".part"); err == nil {
				t.Fatal("partial file left behind")
			}
		})
	}
}

func TestFetchToFileGivesUpOnAStalledServer(t *testing.T) {
	release := make(chan struct{})
	client, request, stop := serveDownload(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.Write([]byte("some"))
		w.(http.Flusher).Flush()
		<-release
	})
	defer stop()
	defer close(release)
	dest := filepath.Join(t.TempDir(), "out.bin")
	err := fetchToFile(context.Background(), client, request, dest, 50*time.Millisecond, func(_, _ int64) {})
	var known *downloadError
	if !errors.As(err, &known) {
		t.Fatalf("got %v", err)
	}
	if _, statErr := os.Stat(dest + ".part"); statErr == nil {
		t.Fatal("partial file left behind")
	}
}

func TestTaskbarSummaryAddsUpTransfers(t *testing.T) {
	if state, _, _ := taskbarSummary(nil, -1); state != tbpfNoProgress {
		t.Fatalf("idle: %d", state)
	}
	if state, _, _ := taskbarSummary([]*download{{total: -1}}, -1); state != tbpfIndeterminate {
		t.Fatalf("size unknown: %d", state)
	}
	state, done, total := taskbarSummary([]*download{{stage: "preparing", done: 5, total: 10}}, -1)
	if state != tbpfNormal || done*4 != total {
		t.Fatalf("preparing: %d %d %d", state, done, total)
	}
	state, done, total = taskbarSummary([]*download{{stage: "receiving", done: 5, total: 10}}, -1)
	if state != tbpfNormal || done*4 != total*3 {
		t.Fatalf("receiving: %d %d %d", state, done, total)
	}
	if state, done, total = taskbarSummary(nil, 0.5); state != tbpfNormal || done*2 != total {
		t.Fatalf("upload: %d %d %d", state, done, total)
	}
}

// fakePanel answers the ticket routes the way the panel does.
func fakePanel(t *testing.T, states []string, deleted *bool) *httptest.Server {
	t.Helper()
	body := []byte("prepared file")
	polls := 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			json.NewEncoder(w).Encode(map[string]any{"ticket": "t1"})
		case r.Method == http.MethodDelete:
			*deleted = true
		case strings.HasSuffix(r.URL.Path, "/content"):
			w.Write(body)
		default:
			state := states[min(polls, len(states)-1)]
			polls++
			if state == "gone" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if state == "down" {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			answer := map[string]any{"state": state, "received": polls}
			if state == "failed" {
				answer["status"] = http.StatusForbidden
			}
			json.NewEncoder(w).Encode(answer)
		}
	}))
}

func ticketSourceFor(server *httptest.Server) *ticketSource {
	return &ticketSource{base: server.URL + "/tickets", cookie: &http.Cookie{Name: "c", Value: "v"}, client: server.Client(), pause: time.Millisecond, patience: time.Minute}
}

func TestDownloadWaitsThroughAPanelRestartThenSaves(t *testing.T) {
	deleted := false
	server := fakePanel(t, []string{"preparing", "down", "preparing", "ready"}, &deleted)
	defer server.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	var seen int64
	err := ticketSourceFor(server).save(context.Background(), "/a", dest, func(done, _ int64) { seen = done }, func(_, _ int64) {})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dest); string(got) != "prepared file" {
		t.Fatalf("saved %q", got)
	}
	if seen == 0 || !deleted {
		t.Fatalf("progress %d, panel copy released %v", seen, deleted)
	}
}

func TestDownloadReportsWhatThePanelFound(t *testing.T) {
	for _, state := range []string{"failed", "gone"} {
		deleted := false
		server := fakePanel(t, []string{state}, &deleted)
		dest := filepath.Join(t.TempDir(), "out.bin")
		err := ticketSourceFor(server).save(context.Background(), "/a", dest, func(_, _ int64) {}, func(_, _ int64) {})
		server.Close()
		var known *downloadError
		if !errors.As(err, &known) {
			t.Fatalf("%s: %v", state, err)
		}
		if _, statErr := os.Stat(dest); statErr == nil {
			t.Fatalf("%s: file created", state)
		}
	}
}

func TestDownloadGivesUpWhenThePanelStaysAway(t *testing.T) {
	deleted := false
	server := fakePanel(t, []string{"down"}, &deleted)
	defer server.Close()
	source := ticketSourceFor(server)
	source.patience = 5 * time.Millisecond
	if err := source.save(context.Background(), "/a", filepath.Join(t.TempDir(), "o"), func(_, _ int64) {}, func(_, _ int64) {}); err == nil {
		t.Fatal("no error")
	}
}

func TestCancellingADownloadReleasesThePanelCopy(t *testing.T) {
	deleted := false
	server := fakePanel(t, []string{"preparing"}, &deleted)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	err := ticketSourceFor(server).save(ctx, "/a", filepath.Join(t.TempDir(), "o"), func(_, _ int64) { cancel() }, func(_, _ int64) {})
	if !errors.Is(err, context.Canceled) || !deleted {
		t.Fatalf("%v, released %v", err, deleted)
	}
}

func TestWindowsOffersTaskbarProgress(t *testing.T) {
	windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	if !loadTaskbar() {
		t.Fatal("no taskbar list")
	}
}

func TestPanelAnsweringNeedsHostsAndNoOutage(t *testing.T) {
	if (&trayReport{}).answering() {
		t.Fatal("a panel nothing has been heard from is not answering")
	}
	hosts := []trayHost{{ID: "a"}}
	if !(&trayReport{hosts: hosts}).answering() {
		t.Fatal("a panel that reported hosts is answering")
	}
	if (&trayReport{hosts: hosts, down: true}).answering() {
		t.Fatal("a panel that went away is not answering")
	}
}

func TestBetaChannelFollowsWhicheverIsNewer(t *testing.T) {
	stable := &UpdateInfo{Version: "2.0.300"}
	beta := &UpdateInfo{Version: "2.0.301"}
	if pickChannel(stable, beta) != beta {
		t.Fatal("a newer beta is what the beta channel gets")
	}
	if pickChannel(&UpdateInfo{Version: "2.0.302"}, beta) == beta {
		t.Fatal("a stable version past the beta takes over")
	}
	if pickChannel(nil, beta) != beta {
		t.Fatal("beta stands alone when stable can't be read")
	}
}

func TestPanelIdentityValues(t *testing.T) {
	for _, good := range []string{"", "data:image/png;base64,iVBORw0KGgo=", "data:image/webp;base64,UklGRg=="} {
		if !validPanelIcon(good) {
			t.Errorf("refused %q", good)
		}
	}
	for _, bad := range []string{"http://x/a.png", "data:image/svg+xml;base64,PHN2Zz4=", "data:text/html;base64,PGI+", "data:image/png;base64,***", "data:image/png;base64,", "data:image/png;base64," + strings.Repeat("A", maxPanelIcon)} {
		if validPanelIcon(bad) {
			t.Errorf("accepted %.60q", bad)
		}
	}
	if got := cleanPanelName("  家里\n的\t服务器 "); got != "家里 的 服务器" {
		t.Errorf("%q", got)
	}
	if got := cleanPanelName(strings.Repeat("名", 50)); len([]rune(got)) != 40 {
		t.Errorf("%q", got)
	}
}

func TestConcurrentDownloadsSameDestination(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	releaseFirst, releaseSecond := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix, suffix, release := "AAA", "111", releaseFirst
		if r.URL.Path == "/second" {
			prefix, suffix, release = "BBB", "222", releaseSecond
		}
		sum := sha256.Sum256([]byte(prefix + suffix))
		w.Header().Set("X-Content-SHA256", hex.EncodeToString(sum[:]))
		w.Header().Set("Content-Length", "6")
		_, _ = w.Write([]byte(prefix))
		w.(http.Flusher).Flush()
		select {
		case <-release:
			_, _ = w.Write([]byte(suffix))
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	dest := filepath.Join(t.TempDir(), "same.txt")
	firstStarted, secondStarted := make(chan struct{}), make(chan struct{})
	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	run := func(route string, started chan struct{}, done chan error) {
		r, _ := http.NewRequest("GET", server.URL+route, nil)
		done <- fetchToFile(ctx, server.Client(), r, dest, time.Second*5, func(n, total int64) {
			if n == 3 {
				close(started)
			}
		})
	}
	go run("/first", firstStarted, firstDone)
	select {
	case <-firstStarted:
	case <-ctx.Done():
		t.Fatal("first timeout")
	}
	go run("/second", secondStarted, secondDone)
	select {
	case <-secondStarted:
	case <-ctx.Done():
		t.Fatal("second timeout")
	}
	close(releaseSecond)
	secondErr := <-secondDone
	secondContent, secondReadErr := os.ReadFile(dest)
	if secondErr != nil || secondReadErr != nil || string(secondContent) != "BBB222" {
		t.Errorf("second download: err=%v read=%v content=%q", secondErr, secondReadErr, secondContent)
	}
	close(releaseFirst)
	firstErr := <-firstDone
	content, readErr := os.ReadFile(dest)
	t.Logf("first=%v second=%v final=%q read=%v", firstErr, secondErr, content, readErr)
	if firstErr != nil || readErr != nil || string(content) != "AAA111" {
		t.Fatalf("successful first download published another download's bytes: %q", content)
	}
	parts, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), ".panel-download-*.part"))
	if len(parts) != 0 {
		t.Fatalf("temporary downloads leaked: %v", parts)
	}
}

func TestUpdateNotesCoverTheVersionsBetween(t *testing.T) {
	all := []ReleaseNote{
		{Release: 327, Items: []NoteItem{{Area: "client", ZH: "a", EN: "a"}, {Area: "agent", ZH: "b", EN: "b"}}},
		{Release: 326, Items: []NoteItem{{Area: "agent", ZH: "c", EN: "c"}}},
		{Release: 325, Items: []NoteItem{{Area: "panel", ZH: "d", EN: "d"}}},
		{Release: 324, Items: []NoteItem{{Area: "panel", ZH: "e", EN: "e"}}},
	}
	notes := pickNotes(all, 324, 327)
	if len(notes) != 2 || notes[0].Release != 327 || len(notes[0].Items) != 1 || notes[1].Release != 325 {
		t.Fatalf("notes %+v", notes)
	}
	if releaseOf("2.0.325") != 325 || releaseOf("2.0") != 0 || releaseOf("dev") != 0 {
		t.Fatal("releaseOf")
	}
}

func TestValidForward(t *testing.T) {
	good := Forward{ID: "f1", HostID: "host-1", Port: 3306}
	if err := validForward(good); err != nil {
		t.Fatal(err)
	}
	for name, item := range map[string]Forward{
		"no host":      {ID: "f1", Port: 3306},
		"port":         {ID: "f1", HostID: "h", Port: 0},
		"high port":    {ID: "f1", HostID: "h", Port: 70000},
		"local low":    {ID: "f1", HostID: "h", Port: 22, LocalPort: 80},
		"target name":  {ID: "f1", HostID: "h", Port: 22, Target: "evil.example.com"},
		"target space": {ID: "f1", HostID: "h", Port: 22, Target: "10.0.0.1 x"},
		"id":           {ID: "../x", HostID: "h", Port: 22},
	} {
		if validForward(item) == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	if validForward(Forward{ID: "f2", HostID: "h", Port: 5432, Target: "10.0.0.8", LocalPort: 15432}) != nil {
		t.Fatal("a private target and a high local port are fine")
	}
}

func TestRDPFile(t *testing.T) {
	text := rdpFileText("127.0.0.1:13389", true, true)
	for _, want := range []string{"full address:s:127.0.0.1:13389\r\n", "use multimon:i:1", "drivestoredirect:s:*"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
	if strings.Contains(rdpFileText("10.0.0.1", false, false), "multimon") {
		t.Fatal("multimon without asking")
	}
	if _, err := writeRDPFile("evil\r\nalternate shell:s:cmd", false, false); err == nil {
		t.Fatal("an address with new lines must be refused")
	}
}

func TestTrayDutyCountsDecisionsAndKeepsTheShortestStreak(t *testing.T) {
	tray := &Tray{}
	tray.report("a").decide, tray.report("a").streak = 2, 0
	tray.report("b").decide, tray.report("b").streak = 1, 5
	tray.report("c") // has not reported its duty card
	tray.sum()
	if tray.decide != 3 || tray.streak != 0 || tray.health() != "warning" {
		t.Fatalf("decide %d streak %d health %s", tray.decide, tray.streak, tray.health())
	}
	tray.report("a").decide, tray.report("a").streak = 0, 7
	tray.report("b").decide = 0
	tray.sum()
	if tray.decide != 0 || tray.streak != 5 {
		t.Fatalf("after clearing: decide %d streak %d", tray.decide, tray.streak)
	}
	tray.reports = tray.reports[2:]
	tray.sum()
	if tray.streak != -1 {
		t.Fatalf("no panel reported: streak %d", tray.streak)
	}
}
