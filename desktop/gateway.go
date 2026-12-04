//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"hash/fnv"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The interface is part of the program: it is built into ui/app.zip and served
// from memory, so opening the client never depends on the panel being reachable.
//
//go:embed all:ui
var uiFiles embed.FS

const (
	gatewayPortBase  = 17800
	gatewayPortRange = 1000
	bootKeyLifetime  = 2 * time.Minute
)

// Gateway is the client's local half. One runs per panel on its own loopback
// port, so each panel's preferences stay apart, and one more (no panel) serves
// the connect screen. The page only ever talks to its gateway: the gateway holds
// the login, adds it to what it forwards and keeps it out of the WebView.
type Gateway struct {
	panel      Panel
	hasPanel   bool
	port       int
	host       string
	origin     string
	secret     string
	cookieName string
	route      atomic.Pointer[panelRoute]
	proxy      *httputil.ReverseProxy
	// onDown is told when the panel stops answering at the address in use:
	// after missedChecksToMove checks in a row, so a slow network doesn't move it.
	onDown func()
	// onBack is told when the panel answers again after missing a check:
	// often a panel release, which brings a new client version with it.
	onBack func()
	// allow asks the user before a page uses a sensitive local ability (see
	// consent.go); nil on the client's own connect screen, which may.
	allow func(capability, detail string) bool
	// quiet is how long a refused ability is still refused without asking.
	quiet    func(capability string) time.Duration
	missed   atomic.Int32
	server   *http.Server
	listener net.Listener

	mu      sync.Mutex
	keys    map[string]time.Time
	cookies map[string]sessionCookie
	relays  map[string]*termRelay
	// checking is the panel check under way, which every window asking meanwhile shares.
	checking *panelCheck
	// diagnostics gathers the client's redacted diagnostics for an upload to this panel (C10).
	diagnostics func() (string, map[string]string)
	// offline keeps the last answers of the main pages for when the panel is down (C7).
	offline *offlineCache
	// execStop ends the assistant channel (clientexec.go) when the gateway closes.
	execStop     chan struct{}
	execStopOnce sync.Once
	// relay serves workspace previews to the AI browser (ai_browser.go);
	// relayStop ends it with the gateway.
	relay         previewRelay
	relayStop     chan struct{}
	relayStopOnce sync.Once
}

// startGateway listens on the preferred port, or on the first free one this
// panel maps to.
// quietProxyLog drops the proxy's "read error during body copy" lines for
// streams the page closed itself (an event stream or long poll left on
// navigation): ~160 of them a day filled desktop.log and hid real errors
// (B9-02). Anything else still goes to the log.
type quietProxyLog struct{}

func (quietProxyLog) Write(line []byte) (int, error) {
	text := string(line)
	if strings.Contains(text, "use of closed network connection") || strings.Contains(text, "context canceled") {
		return len(line), nil
	}
	logf("%s", strings.TrimRight(text, "\n"))
	return len(line), nil
}

func startGateway(panel *Panel, preferred int) (*Gateway, error) {
	g := &Gateway{keys: map[string]time.Time{}, cookies: map[string]sessionCookie{}}
	seed := "home"
	if panel != nil {
		g.panel, g.hasPanel = *panel, true
		seed = panel.ID
		g.offline = newOfflineCache(filepath.Join(dataDir(), "offline", panel.ID+".bin"))
		if err := g.setRoute(panel.URL, panel.CertPin); err != nil {
			return nil, err
		}
		g.proxy = &httputil.ReverseProxy{
			Rewrite:        g.rewrite,
			Transport:      g,
			FlushInterval:  -1,
			ModifyResponse: g.modifyResponse,
			ErrorHandler:   g.proxyError,
			ErrorLog:       log.New(quietProxyLog{}, "", 0),
		}
	}
	listener, err := listenLoopback(preferred, seed)
	if err != nil {
		return nil, err
	}
	g.listener = listener
	g.port = listener.Addr().(*net.TCPAddr).Port
	g.host = "127.0.0.1:" + strconv.Itoa(g.port)
	g.origin = "http://" + g.host
	g.relayStop = make(chan struct{})
	ownPorts.Store(strconv.Itoa(g.port), true)
	// Cookies ignore ports, so the name has to tell the gateways apart.
	g.cookieName = "sp_gateway_" + strconv.Itoa(g.port)
	g.secret = randomToken()
	g.loadSession()
	g.server = &http.Server{Handler: g, ReadHeaderTimeout: 30 * time.Second}
	go func() {
		if err := g.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logf("gateway %d: %v", g.port, err)
		}
	}()
	return g, nil
}

func listenLoopback(preferred int, seed string) (net.Listener, error) {
	if preferred > 0 {
		if listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(preferred)); err == nil {
			return listener, nil
		}
		logf("gateway port %d is taken", preferred)
	}
	hash := fnv.New32a()
	hash.Write([]byte(seed))
	start := int(hash.Sum32() % gatewayPortRange)
	var last error
	for offset := 0; offset < gatewayPortRange; offset++ {
		port := gatewayPortBase + (start+offset)%gatewayPortRange
		listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
		if err == nil {
			return listener, nil
		}
		last = err
	}
	return nil, last
}

func (g *Gateway) close() {
	ownPorts.Delete(strconv.Itoa(g.port))
	if g.relayStop != nil {
		g.relayStopOnce.Do(func() { close(g.relayStop) })
	}
	if g.execStop != nil {
		g.execStopOnce.Do(func() { close(g.execStop) })
	}
	g.closeRelays()
	if g.offline != nil {
		g.offline.flush()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = g.server.Shutdown(ctx)
	_ = g.server.Close()
}

func randomToken() string {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	return hex.EncodeToString(raw)
}

// newPanelTransport talks to the panel, through the proxy the person chose if any. A panel with a certificate the
// system does not trust works only once its fingerprint was accepted on the
// connect screen; the pin then replaces, and only then replaces, normal checks.
func newPanelTransport(pin string) *http.Transport {
	transport := &http.Transport{
		Proxy:                 panelProxy,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		DisableCompression:    true,
	}
	if pin != "" {
		transport.TLSClientConfig = &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, // Replaced by the pin check below.
			VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.PeerCertificates) == 0 || certFingerprint(state.PeerCertificates[0]) != pin {
					return errCertChanged
				}
				return nil
			},
		}
	}
	return transport
}

var errCertChanged = errors.New("the panel's certificate changed")

func certFingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}

// panelRoute is how this gateway reaches the panel right now.
type panelRoute struct {
	url       string
	target    *url.URL
	transport *http.Transport
}

// setRoute moves the gateway to another address. Pages, the login and running
// terminals stay as they are: only new connections go the new way.
func (g *Gateway) setRoute(origin, pin string) error {
	target, err := url.Parse(origin)
	if err != nil {
		return err
	}
	previous := g.route.Swap(&panelRoute{url: origin, target: target, transport: newPanelTransport(pin)})
	if previous != nil {
		previous.transport.CloseIdleConnections()
	}
	g.missed.Store(0)
	return nil
}

const missedChecksToMove = 2

func (g *Gateway) RoundTrip(request *http.Request) (*http.Response, error) {
	return g.route.Load().transport.RoundTrip(request)
}

// ---- requests ----

func (g *Gateway) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	// A page on another site can reach a loopback port; a rebound name or a
	// forged origin gets no further than this.
	if request.Host != g.host {
		http.Error(writer, "wrong host", http.StatusMisdirectedRequest)
		return
	}
	if request.URL.Path == "/__gateway/open" {
		g.open(writer, request)
		return
	}
	if !g.authorized(request) {
		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		writer.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(writer, "This address only works inside the Server Panel client.\n")
		return
	}
	if origin := request.Header.Get("Origin"); origin != "" && origin != g.origin {
		http.Error(writer, "cross-origin request refused", http.StatusForbidden)
		return
	}
	requestPath := request.URL.Path
	if appLocked.Load() && !allowedPathWhileLocked(requestPath, request.Method) {
		http.Error(writer, "client is locked", http.StatusLocked)
		return
	}
	switch {
	case requestPath == "/__gateway/boot.js":
		g.serveBoot(writer)
	case requestPath == "/__gateway/health":
		g.serveHealth(writer, request)
	case strings.HasPrefix(requestPath, "/ui/"):
		g.serveAsset(writer, request, strings.TrimPrefix(requestPath, "/ui/"))
	case requestPath == "/":
		http.Redirect(writer, request, "/app/", http.StatusFound)
	case requestPath == "/app" || strings.HasPrefix(requestPath, "/app/"):
		g.serveIndex(writer)
	case requestPath == "/login" && (request.Method == http.MethodGet || request.Method == http.MethodHead):
		g.serveIndex(writer)
	case requestPath == "/static/react/frontend-manifest.json":
		// The page runs the bundle inside this program, not the panel's: say
		// so, so About shows the client's interface rather than development mode.
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(writer, `{"frontendHash":"client"}`)
	case requestPath == "/__local/ai-folders":
		g.serveAIFolders(writer)
	case strings.HasPrefix(requestPath, "/__local/picked/"):
		g.servePickedFile(writer, request, strings.TrimPrefix(requestPath, "/__local/picked/"))
	case requestPath == "/__local/shells":
		g.serveLocalShells(writer)
	case requestPath == "/__local/files" || requestPath == "/__local/file" || requestPath == "/__local/manifest":
		if len(listGrantedRoots()) > 0 && !g.permit(writer, "files", "") {
			return
		}
		switch requestPath {
		case "/__local/files":
			g.serveLocalFiles(writer, request)
		case "/__local/manifest":
			g.serveLocalManifest(writer, request)
		default:
			g.serveLocalFile(writer, request)
		}
	case requestPath == "/__local/diagnostics":
		// Asked every time: the logs leave this computer, for this panel only.
		if g.diagnostics == nil {
			http.Error(writer, "refused on this computer", http.StatusForbidden)
			return
		}
		if !g.permit(writer, "diagnostics", "") {
			return
		}
		g.serveDiagnostics(writer)
	case requestPath == "/__local/import":
		// Asked every time: it reads other programs' settings on this computer.
		if !g.permit(writer, "import", request.URL.Query().Get("source")) {
			return
		}
		g.serveHostImport(writer, request)
	case requestPath == "/__local/panel-copies" && g.hasPanel:
		g.serveCopies(writer, request)
	case strings.HasPrefix(requestPath, labPrefix):
		if !g.permit(writer, "lab", "") {
			return
		}
		g.serveLab(writer, request)
	case requestPath == "/__local/emergency-ssh":
		g.serveEmergencySSH(writer, request)
	case requestPath == "/ws/v8/terminal" && strings.HasPrefix(request.URL.Query().Get("hostId"), emergencyPrefix):
		id := strings.TrimPrefix(request.URL.Query().Get("hostId"), emergencyPrefix)
		if !emergencyIDPattern.MatchString(id) {
			http.Error(writer, "no such host", http.StatusNotFound)
			return
		}
		if !g.permit(writer, "shell", "ssh") {
			return
		}
		g.serveEmergencyTerminal(writer, request, id)
	case requestPath == "/ws/v8/terminal" && strings.HasPrefix(request.URL.Query().Get("hostId"), localShellPrefix):
		if !g.permit(writer, "shell", strings.TrimPrefix(request.URL.Query().Get("hostId"), localShellPrefix)) {
			return
		}
		g.serveLocalShell(writer, request)
	case !g.hasPanel:
		g.proxyError(writer, request, errors.New("no panel"))
	case requestPath == "/ws/v8/terminal" && request.URL.Query().Has("relay"):
		g.serveRelay(writer, request)
	default:
		g.proxy.ServeHTTP(writer, request)
	}
}

// open turns a one-time key from the client into the cookie every later request
// needs, so no other program on this computer can use the login held here.
func (g *Gateway) open(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	next := query.Get("next")
	if !validPanelPath(next) {
		next = "/app/"
	}
	if !g.authorized(request) && !g.takeKey(query.Get("key")) {
		http.Error(writer, "this link has expired", http.StatusForbidden)
		return
	}
	http.SetCookie(writer, &http.Cookie{Name: g.cookieName, Value: g.secret, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	writer.Header().Set("Cache-Control", "no-store")
	http.Redirect(writer, request, next, http.StatusFound)
}

// bootURL is what a window navigates to; next is a path on this gateway.
func (g *Gateway) bootURL(next string) string {
	key := randomToken()
	g.mu.Lock()
	now := time.Now()
	for existing, expires := range g.keys {
		if now.After(expires) {
			delete(g.keys, existing)
		}
	}
	g.keys[key] = now.Add(bootKeyLifetime)
	g.mu.Unlock()
	return g.origin + "/__gateway/open?key=" + key + "&next=" + url.QueryEscape(next)
}

func (g *Gateway) takeKey(key string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	expires, ok := g.keys[key]
	delete(g.keys, key)
	return ok && time.Now().Before(expires)
}

func (g *Gateway) authorized(request *http.Request) bool {
	cookie, err := request.Cookie(g.cookieName)
	return err == nil && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(g.secret)) == 1
}

// ---- the panel ----

func (g *Gateway) rewrite(proxy *httputil.ProxyRequest) {
	route := g.route.Load()
	proxy.SetURL(route.target)
	out := proxy.Out
	out.Host = route.target.Host
	// The login page's own HTML is read from here, since /login is the client's page.
	if rest, ok := strings.CutPrefix(out.URL.Path, "/__panel/"); ok {
		out.URL.Path = "/" + rest
		out.URL.RawPath = ""
	}
	// To the panel this is its own page: origin checks and every URL it builds
	// from the request come out as they do in a browser.
	if out.Header.Get("Origin") != "" {
		out.Header.Set("Origin", route.url)
	}
	out.Header.Del("Referer")
	out.Header.Del("Cookie")
	g.addPanelCookies(out)
}

// addPanelCookies puts the login this gateway holds on a request to the panel.
func (g *Gateway) addPanelCookies(out *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	for name, cookie := range g.cookies {
		if cookie.Expires.IsZero() || now.Before(cookie.Expires) {
			out.AddCookie(&http.Cookie{Name: name, Value: cookie.Value})
		}
	}
}

func (g *Gateway) modifyResponse(response *http.Response) error {
	g.absorbCookies(response)
	g.keepForOffline(response)
	header := response.Header
	// These describe the panel's address, and would bind or break the loopback one.
	header.Del("Strict-Transport-Security")
	header.Del("Alt-Svc")
	if location := header.Get("Location"); location != "" {
		header.Set("Location", g.localLocation(location))
	}
	header.Set("X-Content-Type-Options", "nosniff")
	// Anything the panel renders as a page or XML is content, never the client:
	// it gets no access to this origin's storage, gateway or native bridge.
	contentType := strings.ToLower(strings.TrimSpace(header.Get("Content-Type")))
	if contentType == "" ||
		strings.HasPrefix(contentType, "text/html") ||
		strings.HasPrefix(contentType, "application/xhtml") ||
		strings.HasPrefix(contentType, "image/svg") ||
		strings.HasPrefix(contentType, "text/xml") ||
		strings.HasPrefix(contentType, "application/xml") ||
		strings.Contains(contentType, "+xml") {
		header.Add("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-downloads")
	}
	return nil
}

func allowedPathWhileLocked(requestPath, method string) bool {
	if requestPath == "/__gateway/boot.js" ||
		requestPath == "/__gateway/health" ||
		strings.HasPrefix(requestPath, "/ui/") ||
		requestPath == "/" ||
		requestPath == "/app" ||
		strings.HasPrefix(requestPath, "/app/") ||
		requestPath == "/static/react/frontend-manifest.json" {
		return true
	}
	return requestPath == "/login" && (method == http.MethodGet || method == http.MethodHead)
}

func (g *Gateway) localLocation(location string) string {
	parsed, err := url.Parse(location)
	if err != nil || parsed.Host == "" {
		return location
	}
	if parsed.Scheme+"://"+parsed.Host != g.route.Load().url {
		return location
	}
	parsed.Scheme, parsed.Host = "", ""
	return parsed.String()
}

func (g *Gateway) absorbCookies(response *http.Response) {
	cookies := response.Cookies()
	if len(cookies) == 0 {
		return
	}
	response.Header.Del("Set-Cookie")
	g.mu.Lock()
	for _, cookie := range cookies {
		if cookie.MaxAge < 0 || cookie.Value == "" {
			delete(g.cookies, cookie.Name)
			continue
		}
		stored := sessionCookie{Value: cookie.Value, Expires: cookie.Expires}
		if cookie.MaxAge > 0 {
			stored.Expires = time.Now().Add(time.Duration(cookie.MaxAge) * time.Second)
		}
		g.cookies[cookie.Name] = stored
	}
	signedOut := len(g.cookies) == 0
	g.mu.Unlock()
	g.saveSession()
	if signedOut && g.offline != nil {
		g.offline.forget()
	}
}

func (g *Gateway) hasSession() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	for _, cookie := range g.cookies {
		if cookie.Expires.IsZero() || now.Before(cookie.Expires) {
			return true
		}
	}
	return false
}

func (g *Gateway) proxyError(writer http.ResponseWriter, request *http.Request, err error) {
	if request.Context().Err() != nil {
		return
	}
	code := "unreachable"
	if isCertError(err) {
		code = "certificate"
	}
	if g.serveOffline(writer, request, code) {
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Gateway-Error", code)
	writer.WriteHeader(http.StatusBadGateway)
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": false, "code": "panel_" + code, "message": "the panel cannot be reached"})
}

func isCertError(err error) bool {
	var verification *tls.CertificateVerificationError
	return errors.As(err, &verification) || errors.Is(err, errCertChanged) || strings.Contains(fmt.Sprint(err), "certificate")
}

func (g *Gateway) serveHealth(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	result := map[string]any{"online": false, "session": g.hasSession()}
	if g.hasPanel {
		check := g.checkPanel()
		select {
		case <-check.done:
			maps.Copy(result, check.result)
		case <-request.Context().Done():
			return
		}
	}
	_ = json.NewEncoder(writer).Encode(result)
}

type panelCheck struct {
	done   chan struct{}
	result map[string]any
	err    error
}

// panelHealthTimeout is how long the panel gets to answer before it counts as
// down. Slow links (a phone's hotspot) take several seconds and still work.
const panelHealthTimeout = 10 * time.Second

// checkPanel asks the panel once for every window: each window polls, and
// separate checks would count one outage several times over.
func (g *Gateway) checkPanel() *panelCheck {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.checking != nil {
		return g.checking
	}
	check := &panelCheck{done: make(chan struct{}), result: map[string]any{}}
	g.checking = check
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), panelHealthTimeout)
		defer cancel()
		route := g.route.Load()
		probe, _ := http.NewRequestWithContext(ctx, http.MethodGet, route.url+"/health", nil)
		started := time.Now()
		response, err := route.transport.RoundTrip(probe)
		check.err = err
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
			response.Body.Close()
			check.result["online"] = response.StatusCode < 500
			check.result["latencyMs"] = time.Since(started).Milliseconds()
			if g.missed.Swap(0) > 0 && g.onBack != nil {
				g.onBack()
			}
		} else if isCertError(err) {
			check.result["code"] = "certificate"
		} else if g.missed.Add(1) >= missedChecksToMove && g.onDown != nil {
			g.onDown()
		}
		g.mu.Lock()
		g.checking = nil
		g.mu.Unlock()
		close(check.done)
	}()
	return check
}

// ---- the interface ----

var (
	uiOnce  sync.Once
	uiZip   *zip.Reader
	uiCache sync.Map
)

func uiBundle() *zip.Reader {
	uiOnce.Do(func() {
		raw, err := uiFiles.ReadFile("ui/app.zip")
		if err != nil {
			logf("no interface bundle: %v", err)
			return
		}
		reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			logf("interface bundle unreadable: %v", err)
			return
		}
		uiZip = reader
	})
	return uiZip
}

func uiFile(name string) ([]byte, bool) {
	if cached, ok := uiCache.Load(name); ok {
		return cached.([]byte), true
	}
	bundle := uiBundle()
	if bundle == nil {
		return nil, false
	}
	file, err := bundle.Open(name)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		return nil, false
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		return nil, false
	}
	uiCache.Store(name, raw)
	return raw, true
}

var uiTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".json": "application/json", ".svg": "image/svg+xml", ".png": "image/png",
	".ico": "image/x-icon", ".woff2": "font/woff2", ".woff": "font/woff", ".wasm": "application/wasm", ".map": "application/json",
}

func (g *Gateway) serveAsset(writer http.ResponseWriter, request *http.Request, name string) {
	clean := path.Clean(name)
	raw, ok := uiFile(clean)
	if !ok || strings.HasPrefix(clean, ".") {
		http.NotFound(writer, request)
		return
	}
	// Files keep their names between versions, so their content validates them.
	tag := fmt.Sprintf(`"%08x"`, crc32.ChecksumIEEE(raw))
	writer.Header().Set("ETag", tag)
	writer.Header().Set("Cache-Control", "no-cache")
	if request.Header.Get("If-None-Match") == tag {
		writer.WriteHeader(http.StatusNotModified)
		return
	}
	if contentType := uiTypes[strings.ToLower(path.Ext(clean))]; contentType != "" {
		writer.Header().Set("Content-Type", contentType)
	}
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = writer.Write(raw)
}

func (g *Gateway) contentSecurityPolicy() string {
	return "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; media-src 'self' blob:; " +
		"connect-src 'self' ws://" + g.host + "; worker-src 'self' blob:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
}

func (g *Gateway) serveIndex(writer http.ResponseWriter) {
	header := writer.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("Content-Security-Policy", g.contentSecurityPolicy())
	header.Set("Referrer-Policy", "same-origin")
	header.Set("X-Content-Type-Options", "nosniff")
	raw, ok := uiFile("desktop.html")
	if !ok {
		_, _ = io.WriteString(writer, "<!doctype html><meta charset=utf-8><title>Server Panel</title><p>This build has no interface bundle.</p>")
		return
	}
	_, _ = writer.Write(raw)
}

// serveBoot runs before the bundle: what the page has to know while it loads,
// and the theme, so the first paint is already right.
func (g *Gateway) serveBoot(writer http.ResponseWriter) {
	writer.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	boot := map[string]any{"version": Version, "productVersion": displayVersion(), "platform": "windows", "session": g.hasSession(), "capabilities": map[string]bool{"clipboardFiles": true, "saveAck": true, "ack": true, "pickImages": true}}
	if g.hasPanel {
		boot["panel"] = map[string]string{"id": g.panel.ID, "name": g.panel.Name, "url": g.route.Load().url}
	}
	if look := clientLook.Load(); look != nil && look.Set {
		boot["look"] = look
	}
	// Started with --debug-port (DevTools already controls the page): the
	// shell exposes its tab actions for the reliability smoke test.
	if debugPortVal > 0 {
		boot["debug"] = true
	}
	raw, _ := json.Marshal(boot)
	fmt.Fprintf(writer, `window.__SP_DESKTOP__=Object.assign(%s,{windowId:window.__SP_WINDOW_ID__||"main"});
document.documentElement.setAttribute("data-desktop","windows");
try{var m=localStorage.getItem("server-panel-theme");if(m==="dark"||((!m||m==="system")&&matchMedia("(prefers-color-scheme: dark)").matches))document.documentElement.classList.add("dark")}catch(e){}
`, raw)
}

// ---- the login on disk ----

// sessionCookie is one cookie the panel set. Only those meant to outlast the
// program (a "keep me signed in" login) are written to disk.
type sessionCookie struct {
	Value   string    `json:"value"`
	Expires time.Time `json:"expires"`
}

func (g *Gateway) sessionPath() string {
	return filepath.Join(dataDir(), "sessions", g.panel.ID+".bin")
}

func (g *Gateway) loadSession() {
	if !g.hasPanel {
		return
	}
	sealed, err := os.ReadFile(g.sessionPath())
	if err != nil {
		return
	}
	raw, err := unprotectData(sealed)
	if err != nil {
		logf("saved login unreadable, signing in again: %v", err)
		_ = os.Remove(g.sessionPath())
		return
	}
	stored := map[string]sessionCookie{}
	if json.Unmarshal(raw, &stored) != nil {
		return
	}
	now := time.Now()
	g.mu.Lock()
	for name, cookie := range stored {
		if cookie.Expires.After(now) {
			g.cookies[name] = cookie
		}
	}
	g.mu.Unlock()
}

func (g *Gateway) saveSession() {
	g.mu.Lock()
	lasting := map[string]sessionCookie{}
	for name, cookie := range g.cookies {
		if !cookie.Expires.IsZero() {
			lasting[name] = cookie
		}
	}
	g.mu.Unlock()
	file := g.sessionPath()
	if len(lasting) == 0 {
		_ = os.Remove(file)
		return
	}
	raw, err := json.Marshal(lasting)
	if err != nil {
		return
	}
	sealed, err := protectData(raw)
	if err != nil {
		logf("protect login: %v", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return
	}
	temporary := file + ".tmp"
	if err := os.WriteFile(temporary, sealed, 0o600); err != nil {
		return
	}
	if err := os.Rename(temporary, file); err != nil {
		logf("save login: %v", err)
	}
}

func (g *Gateway) forgetSession() {
	g.mu.Lock()
	g.cookies = map[string]sessionCookie{}
	g.mu.Unlock()
	_ = os.Remove(g.sessionPath())
	if g.offline != nil {
		g.offline.forget()
	}
}

const cryptProtectUIForbidden = 1

// protectData seals bytes to this Windows account: another account, or the file
// copied to another computer, cannot read them.
func protectData(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("nothing to protect")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, cryptProtectUIForbidden, &out); err != nil {
		return nil, err
	}
	return takeBlob(&out), nil
}

func unprotectData(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("nothing to read")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, cryptProtectUIForbidden, &out); err != nil {
		return nil, err
	}
	return takeBlob(&out), nil
}

func takeBlob(blob *windows.DataBlob) []byte {
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(blob.Data))))
	if blob.Size == 0 {
		return nil
	}
	return append([]byte(nil), unsafe.Slice(blob.Data, blob.Size)...)
}

// permit asks for a local ability and answers the page itself when it is
// refused. A refusal inside the quiet period after a "No" was decided without
// asking anyone, so the answer says so (X-Gateway-Refusal: recent with
// Retry-After) and the page does not claim the user just refused.
func (g *Gateway) permit(writer http.ResponseWriter, capability, detail string) bool {
	var quiet time.Duration
	if g.hasPanel && g.quiet != nil {
		quiet = g.quiet(capability)
	}
	if g.allowed(capability, detail) {
		return true
	}
	if quiet > 0 {
		writer.Header().Set("X-Gateway-Refusal", "recent")
		writer.Header().Set("Retry-After", strconv.Itoa(int((quiet+time.Second-1)/time.Second)))
	}
	http.Error(writer, "refused on this computer", http.StatusForbidden)
	return false
}

// allowed asks before a sensitive local ability is used from a panel's page.
func (g *Gateway) allowed(capability, detail string) bool {
	if !g.hasPanel || g.allow == nil {
		return !g.hasPanel
	}
	return g.allow(capability, detail)
}

// servePickedFile streams a file the user explicitly chose in our native
// file dialog, once, scoped strictly to the requesting panel.
func (g *Gateway) servePickedFile(writer http.ResponseWriter, request *http.Request, token string) {
	if request.Method != http.MethodGet {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	panelID := ""
	if g.hasPanel {
		panelID = g.panel.ID
	}
	entry, ok := pickedFiles.take(panelID, strings.TrimSpace(token))
	if !ok {
		http.NotFound(writer, request)
		return
	}
	f, err := os.Open(entry.path)
	if err != nil {
		http.NotFound(writer, request)
		return
	}
	defer f.Close()
	writer.Header().Set("Content-Type", entry.mime)
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Length", strconv.FormatInt(entry.size, 10))
	_, _ = io.Copy(writer, f)
}
