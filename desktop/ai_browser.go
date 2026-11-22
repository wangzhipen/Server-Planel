//go:build windows

package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

// The AI browser (DA2): a window of its own in which the assistant opens the
// pages it builds, reads them, clicks, types, takes screenshots and reads the
// console, through WebView2's DevTools protocol. It has its own profile (no
// panel session, no saved passwords), opens only the addresses
// ai_browser_rules.go allows, and stays on screen without taking the focus,
// so the person sees what it does and can close it at any time.

//go:embed assets/ai_browser_init.js
var aiBrowserInit string

//go:embed assets/ai_browser_page.js
var aiBrowserPage string

const (
	aiBrowserClass     = "ServerPanelAIBrowser"
	swShowNoActivate   = 4
	aiBrowserLogs      = 400
	aiBrowserCallLimit = 45 * time.Second
)

var aiBrowserProcCB = syscall.NewCallback(aiBrowserProc)

type aiBrowserLog struct {
	Level  string `json:"level"`
	Text   string `json:"text"`
	Source string `json:"source,omitempty"`
	At     string `json:"at"`
	seq    int
}

type aiBrowser struct {
	hwnd    uintptr
	view    *edge.Chromium
	gateway *Gateway
	closed  bool

	mu      sync.Mutex
	logs    []aiBrowserLog
	seq     int
	read    int // the last log browser_console returned
	blocked string
	device  string
	dark    *bool
}

var aiBrowserState struct {
	sync.Mutex
	browser *aiBrowser
	// closedByUser: the person closed the window; only browser_open brings it back.
	closedByUser bool
}

func init() {
	for name, op := range map[string]clientOp{
		"browser.open":       opBrowserOpen,
		"browser.snapshot":   opBrowserSnapshot,
		"browser.screenshot": opBrowserScreenshot,
		"browser.click":      opBrowserClick,
		"browser.type":       opBrowserType,
		"browser.select":     opBrowserSelect,
		"browser.scroll":     opBrowserScroll,
		"browser.wait":       opBrowserWait,
		"browser.console":    opBrowserConsole,
		"browser.resize":     opBrowserResize,
		"browser.close":      opBrowserClose,
	} {
		clientOps[name] = op
	}
}

// ---- the preview relay ----

// The relay serves the panel's workspace previews to the AI browser at a
// loopback address: through the client's pinned connection to the panel
// (so a self-signed panel certificate needs no exception), with no cookies
// or credentials either way, and nothing but /ai-preview/.
type previewRelay struct {
	once   sync.Once
	origin string
	err    error
}

func (g *Gateway) previewRelay() (string, error) {
	if !g.hasPanel {
		return "", errors.New("previews need a connected panel")
	}
	relay := &g.relay
	relay.once.Do(func() {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			relay.err = err
			return
		}
		host := listener.Addr().String()
		proxy := &httputil.ReverseProxy{
			Rewrite: func(request *httputil.ProxyRequest) {
				route := g.route.Load()
				request.SetURL(route.target)
				request.Out.Host = route.target.Host
				request.Out.Header.Del("Cookie")
				request.Out.Header.Del("Authorization")
				request.Out.Header.Del("Origin")
				request.Out.Header.Del("Referer")
			},
			Transport:     g,
			FlushInterval: -1,
			ModifyResponse: func(response *http.Response) error {
				response.Header.Del("Set-Cookie")
				response.Header.Del("Strict-Transport-Security")
				if location := response.Header.Get("Location"); location != "" {
					if parsed, err := url.Parse(location); err == nil && parsed.Host == g.route.Load().target.Host {
						parsed.Scheme, parsed.Host = "http", host
						response.Header.Set("Location", parsed.String())
					}
				}
				return nil
			},
		}
		server := &http.Server{ReadHeaderTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if request.Host != host || !strings.HasPrefix(request.URL.Path, "/ai-preview/") {
				http.Error(writer, "only workspace previews are served here", http.StatusNotFound)
				return
			}
			proxy.ServeHTTP(writer, request)
		})}
		go func() { _ = server.Serve(listener) }()
		go func() {
			<-g.relayStop
			_ = server.Close()
		}()
		relay.origin = "http://" + host
	})
	return relay.origin, relay.err
}

// ---- the window ----

// showAIBrowser brings the AI browser to the front (the AI page's side
// panel asks for it). On the UI thread.
func showAIBrowser() {
	aiBrowserState.Lock()
	b := aiBrowserState.browser
	aiBrowserState.Unlock()
	if b == nil || b.closed {
		return
	}
	procShowWindow.Call(b.hwnd, swShowNormal)
	procSetForegroundWindow.Call(b.hwnd)
}

func aiBrowserTitle(page string) string {
	label := "Server Panel · AI 浏览器（AI 正在操作）"
	if app != nil && app.config != nil {
		label = app.t("Server Panel · AI 浏览器（AI 正在操作）", "Server Panel · AI browser (the assistant is using it)")
	}
	if page = strings.TrimSpace(page); page != "" {
		return clipHead(page, 80) + " — " + label
	}
	return label
}

// openAIBrowser makes the window on the UI thread, or returns the one there is.
func openAIBrowser(ctx context.Context, g *Gateway) (*aiBrowser, error) {
	aiBrowserState.Lock()
	if b := aiBrowserState.browser; b != nil && !b.closed {
		b.gateway = g
		aiBrowserState.Unlock()
		return b, nil
	}
	aiBrowserState.closedByUser = false
	aiBrowserState.Unlock()
	if app == nil {
		return nil, errors.New("the client is starting")
	}
	done := make(chan error, 1)
	b := &aiBrowser{gateway: g}
	ui(func() { done <- b.create() })
	select {
	case err := <-done:
		if err != nil {
			return nil, err
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	aiBrowserState.Lock()
	aiBrowserState.browser = b
	aiBrowserState.Unlock()
	return b, nil
}

// currentAIBrowser is the open window, for the ops that act on a page.
func currentAIBrowser(g *Gateway) (*aiBrowser, error) {
	aiBrowserState.Lock()
	defer aiBrowserState.Unlock()
	b := aiBrowserState.browser
	if b == nil || b.closed {
		if aiBrowserState.closedByUser {
			return nil, errors.New("the person closed the AI browser; open a page with browser_open to start again")
		}
		return nil, errors.New("no page is open; call browser_open first")
	}
	b.gateway = g
	return b, nil
}

func (b *aiBrowser) create() error {
	a := app
	registerClass(aiBrowserClass, 0, aiBrowserProcCB, a.icon, a.bgBrush)
	x, y, width, height := aiBrowserBounds()
	b.hwnd = createWindow(0, aiBrowserClass, aiBrowserTitle(""), wsOverlappedWindow, x, y, width, height, 0)
	if b.hwnd == 0 {
		return errors.New("the AI browser window could not be created")
	}
	procShowWindow.Call(b.hwnd, swShowNoActivate)
	view := edge.NewChromium()
	view.DataPath = dataDir() + "\\ai-browser"
	view.AdditionalBrowserArgs = browserArgs(0)
	view.SetErrorCallback(func(err error) {
		if !a.quitting && !b.closed {
			logf("ai browser: %v\n%s", err, debug.Stack())
		}
	})
	view.MessageCallback = func(message string, _ *edge.ICoreWebView2, _ *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		b.onMessage(message)
	}
	if !view.Embed(b.hwnd) {
		procDestroyWindow.Call(b.hwnd)
		return errors.New("the AI browser's page view could not be created (is WebView2 installed?)")
	}
	view.SurviveErrors = true
	b.view = view
	if settings, err := view.GetSettings(); err == nil {
		_ = settings.PutIsStatusBarEnabled(true)
		_ = settings.PutAreDevToolsEnabled(true)
		_ = settings.PutIsZoomControlEnabled(true)
		// alert, confirm and prompt would stop the page under the assistant;
		// the page hook answers them and logs what they said.
		_ = settings.PutAreDefaultScriptDialogsEnabled(false)
	}
	_ = view.PutIsGeneralAutofillEnabled(false)
	_ = view.PutIsPasswordAutosaveEnabled(false)
	view.Init(aiBrowserInit)
	view.Init(aiBrowserPage)
	view.AddWebResourceRequestedFilter("*", edge.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_DOCUMENT)
	view.WebResourceRequestedCallback = func(request *edge.ICoreWebView2WebResourceRequest, args *edge.ICoreWebView2WebResourceRequestedEventArgs) {
		b.guard(request, args)
	}
	view.ProcessFailedCallback = func(*edge.ICoreWebView2, *edge.ICoreWebView2ProcessFailedEventArgs) {
		b.addLog("error", "the page's process ended (crashed or out of memory)", "")
	}
	followMonitorScale(view)
	b.layout()
	return nil
}

func aiBrowserBounds() (x, y, width, height int32) {
	var cursor point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	monitor, _, _ := procMonitorFromPoint.Call(uintptr(uint32(cursor.X))|uintptr(uint32(cursor.Y))<<32, monitorNearest)
	info := monitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	width = min(int32(float64(info.Work.w())*.6), info.Work.w())
	height = min(int32(float64(info.Work.h())*.8), info.Work.h())
	return info.Work.Right - width - 24, info.Work.Top + (info.Work.h()-height)/2, width, height
}

func (b *aiBrowser) layout() {
	if b.view == nil {
		return
	}
	client := clientRect(b.hwnd)
	b.view.ResizeWithBounds(&edge.Rect{Left: 0, Top: 0, Right: client.Right, Bottom: client.Bottom})
}

func aiBrowserProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	aiBrowserState.Lock()
	b := aiBrowserState.browser
	aiBrowserState.Unlock()
	if b != nil && b.hwnd == hwnd {
		switch msg {
		case wmSize:
			b.layout()
		case wmMove:
			if b.view != nil {
				_ = b.view.NotifyParentWindowPositionChanged()
			}
		case wmClose:
			aiBrowserState.Lock()
			aiBrowserState.closedByUser = true
			aiBrowserState.Unlock()
		case wmDestroy:
			b.closed = true
			aiBrowserState.Lock()
			if aiBrowserState.browser == b {
				aiBrowserState.browser = nil
			}
			aiBrowserState.Unlock()
		}
	}
	return defProc(hwnd, msg, wp, lp)
}

// guard holds every page the view loads to the address rule; a refused one
// gets a page that says why.
func (b *aiBrowser) guard(request *edge.ICoreWebView2WebResourceRequest, args *edge.ICoreWebView2WebResourceRequestedEventArgs) {
	raw, err := request.GetUri()
	if err != nil || strings.HasPrefix(raw, "about:") || strings.HasPrefix(raw, "data:") {
		return
	}
	target, _ := url.Parse(raw)
	relay := ""
	if b.gateway != nil {
		relay = strings.TrimPrefix(b.gateway.relay.origin, "http://")
	}
	if aiBrowserVerdict(target, relay, gatewayPorts()) != "" {
		return
	}
	b.mu.Lock()
	b.blocked = raw
	b.mu.Unlock()
	b.addLog("error", "refused to open "+clipHead(raw, 200)+": the AI browser only opens this computer, the local network and workspace previews; outside sites need browser_open, which asks the person", "")
	env := b.view.Environment()
	if env == nil {
		return
	}
	page := "<!doctype html><meta charset=utf-8><title>Not opened</title><body style=\"font:15px system-ui;margin:40px;color:#333\"><h2>AI 浏览器没有打开这个地址</h2><p>" + htmlEscape(clipHead(raw, 300)) + "</p><p>AI 浏览器只打开本机、局域网和工作区预览。外部网站要由 AI 用 browser_open 打开，并先经你同意。</p><p>The AI browser opens only this computer, the local network and workspace previews; an outside site needs browser_open, which asks you first.</p></body>"
	response, err := env.CreateWebResourceResponse([]byte(page), 403, "Forbidden", "Content-Type: text/html; charset=utf-8")
	if err != nil {
		return
	}
	defer response.Release()
	_ = args.PutResponse(response)
}

func htmlEscape(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(value)
}

// gatewayPorts are the client's own loopback ports, which the browser never opens.
func gatewayPorts() map[string]bool {
	ports := map[string]bool{}
	ownPorts.Range(func(key, _ any) bool {
		ports[key.(string)] = true
		return true
	})
	return ports
}

// ownPorts: the gateways' ports while they run.
var ownPorts sync.Map

func (b *aiBrowser) onMessage(message string) {
	var entry struct {
		SP, Level, Text, Source string
	}
	if json.Unmarshal([]byte(message), &entry) != nil || entry.SP != "log" {
		return
	}
	b.addLog(entry.Level, entry.Text, entry.Source)
}

func (b *aiBrowser) addLog(level, text, source string) {
	switch level {
	case "info", "warn", "error", "network":
	default:
		level = "info"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	b.logs = append(b.logs, aiBrowserLog{Level: level, Text: clipHead(text, 2000), Source: clipHead(source, 300), At: time.Now().Format("15:04:05"), seq: b.seq})
	if len(b.logs) > aiBrowserLogs {
		b.logs = b.logs[len(b.logs)-aiBrowserLogs:]
	}
}

// problemsSince counts the errors and failed requests after a log number.
func (b *aiBrowser) problemsSince(seq int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, entry := range b.logs {
		if entry.seq > seq && (entry.Level == "error" || entry.Level == "network") && len(out) < 8 {
			out = append(out, entry.Level+": "+clipHead(entry.Text, 300))
		}
	}
	return out
}

func (b *aiBrowser) lastSeq() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

// ---- calling into the page ----

// cdp runs one DevTools protocol method and returns its result.
func (b *aiBrowser) cdp(ctx context.Context, method string, params any) (json.RawMessage, error) {
	encoded := []byte("{}")
	if params != nil {
		var err error
		if encoded, err = json.Marshal(params); err != nil {
			return nil, err
		}
	}
	type answer struct {
		result string
		err    error
	}
	done := make(chan answer, 1)
	ui(func() {
		if b.closed || b.view == nil {
			done <- answer{err: errors.New("the AI browser was closed")}
			return
		}
		err := b.view.CallDevToolsProtocolMethod(method, string(encoded), func(code uintptr, result string) {
			if code != 0 {
				done <- answer{err: fmt.Errorf("%s failed (0x%x): %s", method, code, clipHead(result, 300))}
				return
			}
			done <- answer{result: result}
		})
		if err != nil {
			done <- answer{err: fmt.Errorf("%s: %w", method, err)}
		}
	})
	timer := time.NewTimer(aiBrowserCallLimit)
	defer timer.Stop()
	select {
	case got := <-done:
		return json.RawMessage(got.result), got.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errors.New(method + " got no answer from the page")
	}
}

// eval evaluates an expression in the page (promises awaited) with the
// reader available, and decodes its value into out.
func (b *aiBrowser) eval(ctx context.Context, expression string, out any) error {
	raw, err := b.cdp(ctx, "Runtime.evaluate", map[string]any{
		"expression":    aiBrowserPage + ";\n" + expression,
		"returnByValue": true,
		"awaitPromise":  true,
		"userGesture":   true,
	})
	if err != nil {
		return err
	}
	var reply struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return err
	}
	if reply.ExceptionDetails != nil {
		text := reply.ExceptionDetails.Exception.Description
		if text == "" {
			text = reply.ExceptionDetails.Text
		}
		return errors.New("the page threw: " + clipHead(text, 400))
	}
	if out == nil || len(reply.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(reply.Result.Value, out)
}

// settle waits for the page to finish loading after an action (up to the
// limit), since a click may start a navigation.
func (b *aiBrowser) settle(ctx context.Context, limit time.Duration) {
	deadline := time.Now().Add(limit)
	time.Sleep(250 * time.Millisecond)
	for time.Now().Before(deadline) {
		var state string
		if err := b.eval(ctx, "document.readyState", &state); err == nil && state == "complete" {
			time.Sleep(150 * time.Millisecond)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

type pageState struct {
	URL    string `json:"url"`
	Title  string `json:"title"`
	Status int    `json:"status,omitempty"`
}

func (b *aiBrowser) state(ctx context.Context) pageState {
	var state pageState
	_ = b.eval(ctx, `({url: location.href, title: document.title, status: (performance.getEntriesByType("navigation")[0] || {}).responseStatus || 0})`, &state)
	return state
}

// after is what every action returns: where the page is and what went wrong meanwhile.
func (b *aiBrowser) after(ctx context.Context, since int, extra map[string]any) map[string]any {
	state := b.state(ctx)
	ui(func() {
		if !b.closed {
			procSetWindowTextW.Call(b.hwnd, up(aiBrowserTitle(state.Title)))
		}
	})
	out := map[string]any{"url": state.URL, "title": state.Title}
	if state.Status >= 400 {
		out["status"] = state.Status
	}
	if problems := b.problemsSince(since); len(problems) > 0 {
		out["problems"] = problems
	}
	b.mu.Lock()
	if b.blocked != "" {
		out["refused"] = b.blocked
		b.blocked = ""
	}
	b.mu.Unlock()
	for key, value := range extra {
		out[key] = value
	}
	out["next"] = "用 browser_snapshot 看页面上有什么，或 browser_screenshot 看它的样子"
	return out
}

// ---- the operations ----

type browserArgsIn struct {
	URL       string  `json:"url"`
	Ref       string  `json:"ref"`
	Text      string  `json:"text"`
	Value     string  `json:"value"`
	Key       string  `json:"key"`
	Clear     bool    `json:"clear"`
	Submit    bool    `json:"submit"`
	Direction string  `json:"direction"`
	Amount    int     `json:"amount"`
	Seconds   float64 `json:"seconds"`
	Gone      bool    `json:"gone"`
	FullPage  bool    `json:"fullPage"`
	All       bool    `json:"all"`
	Device    string  `json:"device"`
	Dark      *bool   `json:"dark"`
	MaxChars  int     `json:"maxChars"`
}

func parseBrowserArgs(raw json.RawMessage) (browserArgsIn, error) {
	var args browserArgsIn
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &args); err != nil {
			return args, err
		}
	}
	return args, nil
}

func opBrowserOpen(ctx context.Context, g *Gateway, raw json.RawMessage) (any, error) {
	args, err := parseBrowserArgs(raw)
	if err != nil {
		return nil, err
	}
	relay := ""
	if strings.HasPrefix(strings.TrimSpace(args.URL), "/ai-preview/") {
		if relay, err = g.previewRelay(); err != nil {
			return nil, err
		}
	} else if g.hasPanel && g.relay.origin != "" {
		relay = g.relay.origin
	}
	target, err := aiBrowserTarget(args.URL, relay)
	if err != nil {
		return nil, err
	}
	if aiBrowserVerdict(target, strings.TrimPrefix(relay, "http://"), gatewayPorts()) == "" {
		if loopbackName(target.Hostname()) {
			return nil, errors.New("that address is the client's own and is never opened")
		}
		// An outside site: the person decides, once per site while the client runs.
		if app == nil || !app.consentWait(g.panel.ID, "aiBrowserSite", target.Scheme+"://"+target.Host) {
			return nil, errors.New("the person did not allow the AI browser to open " + target.Host + "; check the page with web_fetch or ask them")
		}
		allowAIBrowserSite(target.Hostname())
	}
	b, err := openAIBrowser(ctx, g)
	if err != nil {
		return nil, err
	}
	if args.Device != "" || args.Dark != nil {
		if _, err := b.emulate(ctx, args.Device, args.Dark); err != nil {
			return nil, err
		}
	}
	since := b.lastSeq()
	address := target.String()
	ui(func() {
		if b.view != nil {
			b.view.Navigate(address)
		}
	})
	b.settle(ctx, 30*time.Second)
	return b.after(ctx, since, nil), nil
}

func opBrowserSnapshot(ctx context.Context, g *Gateway, raw json.RawMessage) (any, error) {
	args, err := parseBrowserArgs(raw)
	if err != nil {
		return nil, err
	}
	b, err := currentAIBrowser(g)
	if err != nil {
		return nil, err
	}
	limit := args.MaxChars
	if limit <= 0 || limit > 40000 {
		limit = 14000
	}
	var snapshot map[string]any
	if err := b.eval(ctx, "window.__spAI.snapshot("+strconv.Itoa(limit)+")", &snapshot); err != nil {
		return nil, err
	}
	if problems := b.problemsSince(b.read); len(problems) > 0 {
		snapshot["unreadProblems"] = len(problems)
	}
	return snapshot, nil
}

func opBrowserScreenshot(ctx context.Context, g *Gateway, raw json.RawMessage) (any, error) {
	args, err := parseBrowserArgs(raw)
	if err != nil {
		return nil, err
	}
	b, err := currentAIBrowser(g)
	if err != nil {
		return nil, err
	}
	metricsRaw, err := b.cdp(ctx, "Page.getLayoutMetrics", nil)
	if err != nil {
		return nil, err
	}
	var metrics struct {
		Viewport struct {
			PageX        float64 `json:"pageX"`
			PageY        float64 `json:"pageY"`
			ClientWidth  float64 `json:"clientWidth"`
			ClientHeight float64 `json:"clientHeight"`
		} `json:"cssVisualViewport"`
		Content struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"cssContentSize"`
	}
	_ = json.Unmarshal(metricsRaw, &metrics)
	x, y, width, height := metrics.Viewport.PageX, metrics.Viewport.PageY, metrics.Viewport.ClientWidth, metrics.Viewport.ClientHeight
	if args.FullPage {
		x, y = 0, 0
		width, height = max(width, metrics.Content.Width), min(max(height, metrics.Content.Height), 8000)
	}
	if width <= 0 || height <= 0 {
		return nil, errors.New("the page has no size yet")
	}
	scale := min(1, 1600/max(width, height))
	params := map[string]any{"format": "jpeg", "quality": 72, "captureBeyondViewport": args.FullPage,
		"clip": map[string]any{"x": x, "y": y, "width": width, "height": height, "scale": scale}}
	shotRaw, err := b.cdp(ctx, "Page.captureScreenshot", params)
	if err != nil {
		return nil, err
	}
	var shot struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(shotRaw, &shot); err != nil || shot.Data == "" {
		return nil, errors.New("the page gave no picture")
	}
	state := b.state(ctx)
	return map[string]any{"url": state.URL, "title": state.Title, "width": int(width * scale), "height": int(height * scale), "fullPage": args.FullPage,
		"screenshot": "data:image/jpeg;base64," + shot.Data}, nil
}

type located struct {
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Name     string  `json:"name"`
	Role     string  `json:"role"`
	Covered  bool    `json:"covered"`
	Disabled bool    `json:"disabled"`
}

func elementArgs(args browserArgsIn) string {
	ref, _ := json.Marshal(args.Ref)
	text, _ := json.Marshal(args.Text)
	return string(ref) + "," + string(text)
}

func opBrowserClick(ctx context.Context, g *Gateway, raw json.RawMessage) (any, error) {
	args, err := parseBrowserArgs(raw)
	if err != nil {
		return nil, err
	}
	b, err := currentAIBrowser(g)
	if err != nil {
		return nil, err
	}
	if args.Ref == "" && args.Text == "" {
		return nil, errors.New("say which element: ref (the number from browser_snapshot) or text")
	}
	var spot *located
	if err := b.eval(ctx, "window.__spAI.locate("+elementArgs(args)+")", &spot); err != nil {
		return nil, err
	}
	if spot == nil {
		return nil, errors.New("no such element on the page now; take a new browser_snapshot")
	}
	since := b.lastSeq()
	for _, kind := range []string{"mouseMoved", "mousePressed", "mouseReleased"} {
		event := map[string]any{"type": kind, "x": spot.X, "y": spot.Y}
		if kind != "mouseMoved" {
			event["button"], event["clickCount"] = "left", 1
		}
		if _, err := b.cdp(ctx, "Input.dispatchMouseEvent", event); err != nil {
			return nil, err
		}
	}
	b.settle(ctx, 10*time.Second)
	extra := map[string]any{"clicked": spot.Role + " \"" + spot.Name + "\""}
	if spot.Covered {
		extra["warning"] = "something else covered that element; the click may have landed on it"
	}
	if spot.Disabled {
		extra["warning"] = "the element is disabled"
	}
	return b.after(ctx, since, extra), nil
}

var browserKeys = map[string][2]any{
	"Enter": {"\r", 13}, "Tab": {"", 9}, "Escape": {"", 27}, "Backspace": {"", 8}, "Delete": {"", 46},
	"ArrowUp": {"", 38}, "ArrowDown": {"", 40}, "ArrowLeft": {"", 37}, "ArrowRight": {"", 39},
	"Home": {"", 36}, "End": {"", 35}, "PageUp": {"", 33}, "PageDown": {"", 34}, "Space": {" ", 32},
}

func (b *aiBrowser) press(ctx context.Context, key string) error {
	spec, ok := browserKeys[key]
	if !ok {
		return errors.New("unknown key " + clipHead(key, 20) + "; use Enter, Tab, Escape, Backspace, Delete, Space, the arrows, Home, End, PageUp or PageDown")
	}
	name := key
	if key == "Space" {
		name = " "
	}
	down := map[string]any{"type": "keyDown", "key": name, "code": key, "windowsVirtualKeyCode": spec[1], "nativeVirtualKeyCode": spec[1]}
	if text := spec[0].(string); text != "" {
		down["text"], down["unmodifiedText"] = text, text
	} else {
		down["type"] = "rawKeyDown"
	}
	if _, err := b.cdp(ctx, "Input.dispatchKeyEvent", down); err != nil {
		return err
	}
	_, err := b.cdp(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": name, "code": key, "windowsVirtualKeyCode": spec[1], "nativeVirtualKeyCode": spec[1]})
	return err
}

func opBrowserType(ctx context.Context, g *Gateway, raw json.RawMessage) (any, error) {
	args, err := parseBrowserArgs(raw)
	if err != nil {
		return nil, err
	}
	b, err := currentAIBrowser(g)
	if err != nil {
		return nil, err
	}
	since := b.lastSeq()
	extra := map[string]any{}
	if args.Ref != "" || args.Text != "" {
		var focused *struct {
			Name    string `json:"name"`
			Role    string `json:"role"`
			Focused bool   `json:"focused"`
		}
		clear, _ := json.Marshal(args.Clear)
		if err := b.eval(ctx, "window.__spAI.focus("+elementArgs(args)+","+string(clear)+")", &focused); err != nil {
			return nil, err
		}
		if focused == nil {
			return nil, errors.New("no such element on the page now; take a new browser_snapshot")
		}
		extra["typedInto"] = focused.Role + " \"" + focused.Name + "\""
		if !focused.Focused {
			extra["warning"] = "the element did not take the focus"
		}
	}
	if args.Value != "" {
		if _, err := b.cdp(ctx, "Input.insertText", map[string]any{"text": args.Value}); err != nil {
			return nil, err
		}
	}
	key := args.Key
	if args.Submit && key == "" {
		key = "Enter"
	}
	if key != "" {
		if err := b.press(ctx, key); err != nil {
			return nil, err
		}
		b.settle(ctx, 10*time.Second)
	} else {
		time.Sleep(200 * time.Millisecond)
	}
	return b.after(ctx, since, extra), nil
}

func opBrowserSelect(ctx context.Context, g *Gateway, raw json.RawMessage) (any, error) {
	args, err := parseBrowserArgs(raw)
	if err != nil {
		return nil, err
	}
	b, err := currentAIBrowser(g)
	if err != nil {
		return nil, err
	}
	since := b.lastSeq()
	value, _ := json.Marshal(args.Value)
	var result map[string]any
	if err := b.eval(ctx, "window.__spAI.choose("+elementArgs(args)+","+string(value)+")", &result); err != nil {
		return nil, err
	}
	if problem, _ := result["error"].(string); problem != "" {
		return nil, fmt.Errorf("could not select: %s %v", problem, result["options"])
	}
	b.settle(ctx, 5*time.Second)
	return b.after(ctx, since, result), nil
}

func opBrowserScroll(ctx context.Context, g *Gateway, raw json.RawMessage) (any, error) {
	args, err := parseBrowserArgs(raw)
	if err != nil {
		return nil, err
	}
	b, err := currentAIBrowser(g)
	if err != nil {
		return nil, err
	}
	direction, _ := json.Marshal(args.Direction)
	var result map[string]any
	if err := b.eval(ctx, "window.__spAI.scroll("+elementArgs(args)+","+string(direction)+","+strconv.Itoa(max(0, args.Amount))+")", &result); err != nil {
		return nil, err
	}
	if problem, _ := result["error"].(string); problem != "" {
		return nil, errors.New("no such element on the page now; take a new browser_snapshot")
	}
	time.Sleep(300 * time.Millisecond)
	return result, nil
}

func opBrowserWait(ctx context.Context, g *Gateway, raw json.RawMessage) (any, error) {
	args, err := parseBrowserArgs(raw)
	if err != nil {
		return nil, err
	}
	b, err := currentAIBrowser(g)
	if err != nil {
		return nil, err
	}
	seconds := args.Seconds
	if seconds <= 0 {
		seconds = 10
	}
	seconds = min(seconds, 60)
	since := b.lastSeq()
	deadline := time.Now().Add(time.Duration(seconds * float64(time.Second)))
	if args.Text == "" {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Until(deadline)):
		}
		return b.after(ctx, since, map[string]any{"waited": seconds}), nil
	}
	text, _ := json.Marshal(args.Text)
	for {
		var present bool
		_ = b.eval(ctx, "window.__spAI.has("+string(text)+")", &present)
		if present != args.Gone {
			return b.after(ctx, since, map[string]any{"found": !args.Gone}), nil
		}
		if time.Now().After(deadline) {
			state := "did not appear"
			if args.Gone {
				state = "was still there"
			}
			return b.after(ctx, since, map[string]any{"timedOut": true, "note": fmt.Sprintf("%q %s after %gs", args.Text, state, seconds)}), nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
}

func opBrowserConsole(ctx context.Context, g *Gateway, raw json.RawMessage) (any, error) {
	args, err := parseBrowserArgs(raw)
	if err != nil {
		return nil, err
	}
	b, err := currentAIBrowser(g)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	from := b.read
	if args.All {
		from = 0
	}
	entries := []aiBrowserLog{}
	counts := map[string]int{}
	for _, entry := range b.logs {
		if entry.seq <= from {
			continue
		}
		counts[entry.Level]++
		entries = append(entries, entry)
	}
	if len(entries) > 120 {
		// The problems matter most: keep all of them and the latest of the rest.
		kept := []aiBrowserLog{}
		rest := 120
		for _, entry := range entries {
			if entry.Level == "error" || entry.Level == "network" {
				kept = append(kept, entry)
				rest--
			}
		}
		for i := len(entries) - 1; i >= 0 && rest > 0; i-- {
			if entries[i].Level != "error" && entries[i].Level != "network" {
				kept = append(kept, entries[i])
				rest--
			}
		}
		entries = kept
	}
	b.read = b.seq
	return map[string]any{"entries": entries, "counts": counts, "note": "error = 脚本错误，network = 失败或 4xx/5xx 的请求，warn/info = 页面自己的日志；默认只返回上次读取之后的新条目"}, nil
}

// emulate sets the screen the page sees: a phone, a tablet or the window
// itself, and light or dark.
func (b *aiBrowser) emulate(ctx context.Context, device string, dark *bool) (map[string]any, error) {
	out := map[string]any{}
	switch device {
	case "":
	case "desktop":
		if _, err := b.cdp(ctx, "Emulation.clearDeviceMetricsOverride", nil); err != nil {
			return nil, err
		}
		_, _ = b.cdp(ctx, "Emulation.setTouchEmulationEnabled", map[string]any{"enabled": false})
		out["device"] = "desktop (the window's size)"
	case "mobile", "tablet":
		width, height := 390, 844
		if device == "tablet" {
			width, height = 820, 1180
		}
		if _, err := b.cdp(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height, "deviceScaleFactor": 0, "mobile": true}); err != nil {
			return nil, err
		}
		_, _ = b.cdp(ctx, "Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 5})
		out["device"] = fmt.Sprintf("%s %dx%d", device, width, height)
	default:
		return nil, errors.New("device is mobile, tablet or desktop")
	}
	if dark != nil {
		scheme := "light"
		if *dark {
			scheme = "dark"
		}
		if _, err := b.cdp(ctx, "Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-color-scheme", "value": scheme}}}); err != nil {
			return nil, err
		}
		out["colorScheme"] = scheme
	}
	b.mu.Lock()
	if device != "" {
		b.device = device
	}
	if dark != nil {
		b.dark = dark
	}
	b.mu.Unlock()
	return out, nil
}

func opBrowserResize(ctx context.Context, g *Gateway, raw json.RawMessage) (any, error) {
	args, err := parseBrowserArgs(raw)
	if err != nil {
		return nil, err
	}
	b, err := currentAIBrowser(g)
	if err != nil {
		return nil, err
	}
	if args.Device == "" && args.Dark == nil {
		return nil, errors.New("give device (mobile, tablet or desktop) or dark")
	}
	out, err := b.emulate(ctx, args.Device, args.Dark)
	if err != nil {
		return nil, err
	}
	b.settle(ctx, 3*time.Second)
	out["next"] = "browser_screenshot 看看这个尺寸下的样子"
	return out, nil
}

func opBrowserClose(ctx context.Context, g *Gateway, _ json.RawMessage) (any, error) {
	aiBrowserState.Lock()
	b := aiBrowserState.browser
	aiBrowserState.Unlock()
	if b == nil || b.closed {
		return map[string]any{"closed": true}, nil
	}
	done := make(chan struct{})
	ui(func() {
		procDestroyWindow.Call(b.hwnd)
		close(done)
	})
	select {
	case <-done:
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
	}
	return map[string]any{"closed": true}, nil
}
