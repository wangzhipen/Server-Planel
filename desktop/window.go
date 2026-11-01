//go:build windows

package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

//go:embed assets/chrome.html
var chromeHTML string

//go:embed assets/page.html
var pageHTML string

//go:embed assets/popup.html
var popupHTML string

//go:embed assets/content.js
var contentScript string

// chromeBarDIP is the title bar's height at 100% scale. It matches the tab
// strip in assets/chrome.html.
const (
	chromeBarDIP = 40
	minWidthDIP  = 1024
	minHeightDIP = 640
)

// TabInfo is one tab as the panel reports it.
type TabInfo struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Host    string `json:"host,omitempty"`
	Offline bool   `json:"offline,omitempty"`
}

// PanelState is what the panel's bridge publishes for this window.
type PanelState struct {
	Tabs   []TabInfo `json:"tabs"`
	Active string    `json:"active"`
	Split  string    `json:"split"`
}

// Window is one top-level window: a title-bar WebView above a content WebView.
type Window struct {
	app        *App
	id         string
	hwnd       uintptr
	chrome     *edge.Chromium
	content    *edge.Chromium
	panel      *Panel
	startPath  string
	show       bool
	state      PanelState
	hasBridge  bool
	pageTitle  string
	mode       string // panel, connect or offline
	inTerminal bool
	fullscreen bool
	saved      windowPlacement
	savedStyle uintptr
	chromeLive bool
	retry      *time.Timer
	closing    bool
	closeAck   bool
	lastURL    string
	quitAll    bool
}

func newWindow(a *App, panel *Panel, path, id string, show bool) *Window {
	w := &Window{app: a, id: id, panel: panel, startPath: path, show: show}
	x, y, width, height := defaultBounds()
	placement := a.config.Window
	if id == "main" && placement != nil && placement.W >= 400 && placement.H >= 300 {
		x, y, width, height = placement.X, placement.Y, placement.W, placement.H
	} else if id != "main" {
		if primary := a.primary(); primary != nil {
			r := windowRect(primary.hwnd)
			x, y, width, height = r.Left+36, r.Top+36, r.w(), r.h()
		}
	}
	w.hwnd = createWindow(0, windowClass, "Server Panel", wsOverlappedWindow, x, y, width, height, 0)
	// Recompute the frame now that the proc is in charge of WM_NCCALCSIZE.
	procSetWindowPos.Call(w.hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpFrameChanged)
	return w
}

// defaultBounds is the first-run window: most of the screen, centered.
func defaultBounds() (x, y, width, height int32) {
	var cursor point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	monitor, _, _ := procMonitorFromPoint.Call(uintptr(uint32(cursor.X))|uintptr(uint32(cursor.Y))<<32, monitorNearest)
	info := monitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	width = int32(float64(info.Work.w()) * .86)
	height = int32(float64(info.Work.h()) * .88)
	return info.Work.Left + (info.Work.w()-width)/2, info.Work.Top + (info.Work.h()-height)/2, width, height
}

func (w *Window) start() {
	a := w.app
	if w.show {
		if w.id == "main" && a.config.Window != nil && a.config.Window.Max {
			procShowWindow.Call(w.hwnd, swMaximize)
		} else {
			procShowWindow.Call(w.hwnd, swShowNormal)
		}
		procSetForegroundWindow.Call(w.hwnd)
	}
	w.chrome = w.newWebView(func(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		w.onChromeMessage(message)
	})
	configureLocal(w.chrome)
	w.chrome.NavigateToString(chromeBoot(chromeHTML))

	w.content = w.newWebView(func(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		source, _ := args.GetSource()
		w.onContentMessage(message, source)
	})
	w.content.NavigationCompletedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2NavigationCompletedEventArgs) {
		w.onNavigationCompleted(args)
	}
	w.content.ProcessFailedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
		logf("content process failed, reloading")
		ui(func() { w.loadPanel(w.lastURL) })
	}
	w.content.ContainsFullScreenElementChangedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2ContainsFullScreenElementChangedEventArgs) {
		on, err := sender.GetContainsFullScreenElement()
		if err == nil {
			ui(func() { w.setFullscreen(on) })
		}
	}
	settings, err := w.content.GetSettings()
	if err == nil {
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutAreDevToolsEnabled(a.debugPort > 0)
		_ = settings.PutIsZoomControlEnabled(true)
		_ = settings.PutIsBuiltInErrorPageEnabled(false)
	}
	_ = w.content.PutIsSwipeNavigationEnabled(false)
	w.content.PutZoomFactor(a.config.Zoom)
	w.content.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateAllow)
	w.content.Init(strings.NewReplacer("__VERSION__", Version, "__WINDOW_ID__", w.id).Replace(contentScript))
	w.content.AcceleratorKeyCallback = w.onAccelerator
	w.chrome.AcceleratorKeyCallback = w.onAccelerator

	followMonitorScale(w.chrome)
	followMonitorScale(w.content)
	w.layout()
	if w.panel == nil {
		w.showConnect()
	} else {
		w.loadPanel(w.panelURL(w.startPath))
	}
}

// newWebView creates a WebView in this window. Both share one browser profile
// and the same browser arguments, as WebView2 requires.
func (w *Window) newWebView(onMessage func(string, *edge.ICoreWebView2, *edge.ICoreWebView2WebMessageReceivedEventArgs)) *edge.Chromium {
	view := edge.NewChromium()
	view.DataPath = dataDir() + "\\webview"
	view.AdditionalBrowserArgs = w.app.config.browserArgs(w.app.debugPort)
	view.SetErrorCallback(func(err error) { logf("webview: %v", err) })
	view.MessageCallback = onMessage
	view.Embed(w.hwnd)
	bg := w.app.config.Theme.BgRGB
	view.SetBackgroundColour(bg[0], bg[1], bg[2], 255)
	return view
}

// configureLocal locks down a WebView that only ever shows the client's own pages.
func configureLocal(view *edge.Chromium) {
	if settings, err := view.GetSettings(); err == nil {
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutAreDefaultContextMenusEnabled(false)
		_ = settings.PutIsZoomControlEnabled(false)
		_ = settings.PutAreDevToolsEnabled(app.debugPort > 0)
		_ = settings.PutIsScriptEnabled(true)
		_ = settings.PutAreBrowserAcceleratorKeysEnabled(false)
	}
	_ = view.PutIsSwipeNavigationEnabled(false)
	_ = view.AllowExternalDrag(false)
}

// chromeBoot puts the live theme and language into a local page before it is
// shown, so it paints right the first time.
func chromeBoot(page string) string {
	boot := map[string]any{"theme": app.config.Theme, "lang": app.config.Lang, "version": Version, "hasPanel": len(app.config.Panels) > 0}
	raw, _ := json.Marshal(boot)
	return strings.Replace(page, "/*__BOOT__*/", "window.__BOOT__="+string(raw)+";", 1)
}

func (w *Window) panelURL(path string) string {
	if w.panel == nil {
		return ""
	}
	if path == "" {
		return w.panel.URL + "/"
	}
	return w.panel.URL + path
}

func (w *Window) loadPanel(url string) {
	if url == "" {
		url = w.panelURL("")
	}
	if w.retry != nil {
		w.retry.Stop()
		w.retry = nil
	}
	w.lastURL = url
	w.mode = "panel"
	w.pushChrome()
	w.content.Navigate(url)
}

func (w *Window) showConnect() {
	w.mode = "connect"
	w.hasBridge = false
	w.state = PanelState{}
	w.pushChrome()
	w.content.NavigateToString(chromeBoot(strings.Replace(pageHTML, "__MODE__", "connect", 1)))
}

func (w *Window) showOffline() {
	if w.mode == "offline" {
		return
	}
	w.mode = "offline"
	w.hasBridge = false
	w.state = PanelState{}
	w.pushChrome()
	page := strings.Replace(pageHTML, "__MODE__", "offline", 1)
	page = strings.Replace(page, "__PANEL__", jsEscape(w.panelLabel()), 1)
	w.content.NavigateToString(chromeBoot(page))
	w.scheduleRetry()
}

// scheduleRetry watches for the panel to come back and returns to where the
// person was, without their having to do anything.
func (w *Window) scheduleRetry() {
	if w.panel == nil {
		return
	}
	target := w.panel.URL + "/login"
	var attempt func()
	attempt = func() {
		client := http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true}}
		response, err := client.Get(target)
		if err == nil {
			response.Body.Close()
		}
		up := err == nil && response.StatusCode < 500
		ui(func() {
			if w.mode != "offline" {
				return
			}
			if up {
				w.loadPanel(w.lastURL)
				return
			}
			w.retry = time.AfterFunc(5*time.Second, attempt)
		})
	}
	w.retry = time.AfterFunc(3*time.Second, attempt)
}

func (w *Window) panelLabel() string {
	if w.panel == nil {
		return ""
	}
	if w.panel.Name != "" {
		return w.panel.Name
	}
	return strings.TrimPrefix(strings.TrimPrefix(w.panel.URL, "http://"), "https://")
}

// onNavigationCompleted: the library has no wrapper for IsSuccess, so it is
// read by its slot right after IUnknown.
func (w *Window) onNavigationCompleted(args *edge.ICoreWebView2NavigationCompletedEventArgs) {
	var success int32 = 1
	comCall(uintptr(unsafe.Pointer(args)), 3, uintptr(unsafe.Pointer(&success)))
	if success == 0 && w.mode == "panel" {
		var status int32
		comCall(uintptr(unsafe.Pointer(args)), 4, uintptr(unsafe.Pointer(&status)))
		// 15 is "operation canceled": another navigation replaced this one.
		if status != 15 {
			logf("navigation failed, status %d", status)
			ui(w.showOffline)
		}
	}
}

func (w *Window) layout() {
	if w.content == nil {
		return
	}
	client := clientRect(w.hwnd)
	bar := w.barHeight()
	if w.chrome != nil {
		w.chrome.ResizeWithBounds(&edge.Rect{Left: 0, Top: 0, Right: client.Right, Bottom: bar})
	}
	w.content.ResizeWithBounds(&edge.Rect{Left: 0, Top: bar, Right: client.Right, Bottom: client.Bottom})
}

func (w *Window) barHeight() int32 {
	if w.fullscreen {
		return 0
	}
	return int32(chromeBarDIP * dpiOf(w.hwnd) / 96)
}

// followMonitorScale undoes the library's default of a fixed scale, so pages are
// drawn for the monitor the window is on and follow it across monitors.
func followMonitorScale(view *edge.Chromium) {
	if view == nil {
		return
	}
	if controller := view.GetController().GetICoreWebView2Controller3(); controller != nil {
		_ = controller.PutShouldDetectMonitorScaleChanges(true)
	}
}

func (w *Window) focusContent() {
	if w.content != nil {
		w.content.Focus()
	}
}

func (w *Window) bringToFront() {
	if isIconic(w.hwnd) {
		procShowWindow.Call(w.hwnd, swRestore)
	} else {
		procShowWindow.Call(w.hwnd, swShow)
	}
	procSetForegroundWindow.Call(w.hwnd)
	// A client started in the tray created its WebViews while hidden.
	if w.chrome != nil {
		_ = w.chrome.Show()
	}
	if w.content != nil {
		_ = w.content.Show()
	}
	w.focusContent()
}

func (w *Window) hide() {
	w.savePlacement()
	procShowWindow.Call(w.hwnd, swHide)
}

func (w *Window) savePlacement() {
	if w.id != "main" || w.fullscreen {
		return
	}
	placement := windowPlacement{}
	placement.Length = uint32(unsafe.Sizeof(placement))
	procGetWindowPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&placement)))
	normal := placement.Normal
	if normal.w() <= 0 || normal.h() <= 0 {
		return
	}
	w.app.config.Window = &Placement{X: normal.Left, Y: normal.Top, W: normal.w(), H: normal.h(), Max: isZoomed(w.hwnd)}
	w.app.config.save()
}

func (w *Window) setFullscreen(on bool) {
	if on == w.fullscreen {
		return
	}
	w.fullscreen = on
	if on {
		w.saved = windowPlacement{}
		w.saved.Length = uint32(unsafe.Sizeof(w.saved))
		procGetWindowPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&w.saved)))
		style := int32(gwlStyle)
		w.savedStyle, _, _ = procGetWindowLongPtrW.Call(w.hwnd, uintptr(style))
		procSetWindowLongPtrW.Call(w.hwnd, uintptr(style), w.savedStyle&^uintptr(wsCaption|wsThickFrame))
		monitor := monitorWork(w.hwnd).Monitor
		procSetWindowPos.Call(w.hwnd, 0, uintptr(monitor.Left), uintptr(monitor.Top), uintptr(monitor.w()), uintptr(monitor.h()), swpNoZOrder|swpFrameChanged)
	} else {
		style := int32(gwlStyle)
		procSetWindowLongPtrW.Call(w.hwnd, uintptr(style), w.savedStyle)
		procSetWindowPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&w.saved)))
		procSetWindowPos.Call(w.hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpFrameChanged)
	}
	w.layout()
}

// pushChrome sends the title bar everything it renders.
func (w *Window) pushChrome() {
	if w.chrome == nil || !w.chromeLive {
		return
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	payload := map[string]any{
		"tabs":      w.state.Tabs,
		"active":    w.state.Active,
		"split":     w.state.Split,
		"bridge":    w.hasBridge,
		"title":     w.pageTitle,
		"mode":      w.mode,
		"panel":     w.panelLabel(),
		"maximized": isZoomed(w.hwnd),
		"focused":   foreground == w.hwnd,
		"theme":     w.app.config.Theme,
		"lang":      w.app.config.Lang,
		"update":    w.app.updater.readyVersion(),
		"multi":     len(w.app.config.Panels) > 1,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	w.chrome.Eval("window.sp&&window.sp.update(" + string(raw) + ")")
}

func (w *Window) syncWindowTitle() {
	title := "Server Panel"
	for _, tab := range w.state.Tabs {
		if tab.Path == w.state.Active && tab.Title != "" {
			title = tab.Title + " - " + title
		}
	}
	procSetWindowTextW.Call(w.hwnd, up(title))
}

func jsEscape(value string) string {
	raw, _ := json.Marshal(value)
	return strings.Trim(string(raw), `"`)
}

// callBridge runs one method of the panel's desktop bridge, when the page has it.
func (w *Window) callBridge(method string, args ...any) {
	if w.content == nil || !w.hasBridge {
		return
	}
	encoded := make([]string, 0, len(args))
	for _, arg := range args {
		raw, _ := json.Marshal(arg)
		encoded = append(encoded, string(raw))
	}
	w.content.Eval(fmt.Sprintf("window.__spDesktopBridge&&window.__spDesktopBridge.%s(%s)", method, strings.Join(encoded, ",")))
}

func (w *Window) navigate(path string) {
	if w.hasBridge {
		w.callBridge("navigate", path)
		w.focusContent()
		return
	}
	w.loadPanel(w.panelURL(path))
}

// ---- messages from the title bar ----

func (w *Window) onChromeMessage(message string) {
	var m struct {
		T      string  `json:"t"`
		Path   string  `json:"path"`
		Target string  `json:"target"`
		Edge   string  `json:"edge"`
		X      float64 `json:"x"`
		Y      float64 `json:"y"`
		W      float64 `json:"w"`
		H      float64 `json:"h"`
	}
	if json.Unmarshal([]byte(message), &m) != nil {
		return
	}
	switch m.T {
	case "ready":
		w.chromeLive = true
		w.pushChrome()
	case "drag":
		procReleaseCapture.Call()
		procPostMessageW.Call(w.hwnd, wmNCLButtonDown, htCaption, 0)
	case "resize":
		hit := uintptr(htTop)
		if m.Edge == "left" {
			hit = htTopLeft
		} else if m.Edge == "right" {
			hit = htTopRight
		}
		procReleaseCapture.Call()
		procPostMessageW.Call(w.hwnd, wmNCLButtonDown, hit, 0)
	case "min":
		procShowWindow.Call(w.hwnd, swMinimize)
	case "max":
		if isZoomed(w.hwnd) {
			procShowWindow.Call(w.hwnd, swRestore)
		} else {
			procShowWindow.Call(w.hwnd, swMaximize)
		}
	case "close":
		w.requestClose()
	case "sysmenu":
		w.showSystemMenu(m.X, m.Y)
	case "activate":
		w.callBridge("activate", m.Path)
		w.focusContent()
	case "closeTab":
		w.callBridge("close", m.Path)
		w.focusContent()
	case "reorder":
		w.callBridge("reorder", m.Path, m.Target)
	case "newTab":
		w.callBridge("newTab")
		w.focusContent()
	case "split":
		w.callBridge("toggleSplit")
		w.focusContent()
	case "popout":
		w.popOut(m.Path)
	case "tabMenu":
		w.showTabMenu(m.Path, m.X, m.Y)
	case "panelMenu":
		w.showPanelMenu(m.X, m.Y)
	case "applyUpdate":
		w.app.updater.apply()
	case "reload":
		w.reload()
	}
}

func (w *Window) reload() {
	switch w.mode {
	case "panel":
		w.content.Eval("location.reload()")
	case "offline":
		w.loadPanel(w.lastURL)
	}
}

func (w *Window) popOut(path string) {
	if w.panel == nil || !validPanelPath(path) {
		return
	}
	w.app.openWindow(w.panel, path, newWindowID(), true)
	w.callBridge("close", path)
}

func (w *Window) showSystemMenu(x, y float64) {
	menu, _, _ := procGetSystemMenu.Call(w.hwnd, 0)
	if menu == 0 {
		return
	}
	screen := w.toScreen(x, y)
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton, uintptr(screen.X), uintptr(screen.Y), 0, w.hwnd, 0)
	if cmd != 0 {
		procPostMessageW.Call(w.hwnd, wmSysCommand, cmd, 0)
	}
}

// toScreen converts a title-bar CSS position to screen pixels.
func (w *Window) toScreen(x, y float64) point {
	r := point{}
	procClientToScreen.Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	scale := float64(dpiOf(w.hwnd)) / 96
	return point{X: r.X + int32(x*scale), Y: r.Y + int32(y*scale)}
}

// ---- messages from the panel page ----

var mstscTarget = regexp.MustCompile(`^[A-Za-z0-9.\-:\[\]]{1,128}$`)

func validPanelPath(path string) bool {
	return strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") && !strings.Contains(path, "\\") && len(path) < 2048
}

func (w *Window) onContentMessage(message, source string) {
	var m struct {
		T        string     `json:"t"`
		Path     string     `json:"path"`
		URL      string     `json:"url"`
		Title    string     `json:"title"`
		Body     string     `json:"body"`
		Severity string     `json:"severity"`
		Terminal bool       `json:"terminal"`
		Bad      bool       `json:"badGateway"`
		Lang     string     `json:"lang"`
		Count    int        `json:"count"`
		Address  string     `json:"address"`
		State    PanelState `json:"state"`
		Theme    *Theme     `json:"theme"`
		Name     string     `json:"name"`
		Force    bool       `json:"force"`
		W        float64    `json:"w"`
	}
	if json.Unmarshal([]byte(message), &m) != nil {
		return
	}
	// The client's own connect and offline pages have no real origin. They are
	// only trusted while the client itself is showing one of them.
	if w.mode != "panel" && (strings.HasPrefix(source, "data:") || strings.HasPrefix(source, "about:")) {
		w.onLocalPageMessage(message)
		return
	}
	// Everything else must come from the panel this window is connected to. A
	// page that got here any other way can do nothing with the bridge.
	if w.panel == nil || originOf(source) != w.panel.URL {
		return
	}
	switch m.T {
	case "doc":
		w.hasBridge = false
		w.state = PanelState{}
		w.inTerminal = false
		w.pushChrome()
	case "page":
		w.pageTitle = m.Title
		if m.Bad {
			ui(w.showOffline)
			return
		}
		w.pushChrome()
	case "bridge":
		w.hasBridge = true
		w.pushChrome()
	case "state":
		w.hasBridge = true
		w.state = m.State
		w.pushChrome()
		w.syncWindowTitle()
	case "theme":
		if m.Theme != nil {
			// A page without the workbench's tokens (the login page) keeps the accent.
			if m.Theme.Primary == "" {
				m.Theme.Primary = w.app.config.Theme.Primary
			}
			if *m.Theme != w.app.config.Theme {
				w.app.setTheme(*m.Theme)
			}
		}
	case "lang":
		if m.Lang != "" && m.Lang != w.app.config.Lang {
			w.app.config.Lang = m.Lang
			w.app.config.save()
			w.app.tray.refresh()
			w.app.broadcastChrome()
		}
	case "focus":
		w.inTerminal = m.Terminal
	case "notify":
		w.app.notify(w, m.Title, m.Body, m.Severity, m.Path)
	case "alerts":
		w.app.tray.setAlerts(m.Count)
	case "external":
		if strings.HasPrefix(m.URL, "http://") || strings.HasPrefix(m.URL, "https://") {
			shellOpen(m.URL)
		}
	case "window":
		if validPanelPath(m.Path) {
			w.app.openWindow(w.panel, m.Path, newWindowID(), true)
		}
	case "newWindow":
		w.app.openWindow(w.panel, "", newWindowID(), true)
	case "mstsc":
		if mstscTarget.MatchString(m.Address) {
			if err := exec.Command("mstsc.exe", "/v:"+m.Address).Start(); err != nil {
				logf("mstsc: %v", err)
			}
		}
	case "closeAck":
		w.closeAck = true
	case "closeOK":
		w.finishClose()
	case "closeCancel":
		w.closing = false
	case "fullscreen":
		w.setFullscreen(m.Force)
	}
}

func (a *App) setTheme(theme Theme) {
	a.config.Theme = theme
	a.config.save()
	if a.bgBrush != 0 {
		procDeleteObject.Call(a.bgBrush)
	}
	a.bgBrush, _, _ = procCreateSolidBrush.Call(colorRef(theme.BgRGB[0], theme.BgRGB[1], theme.BgRGB[2]))
	a.broadcastChrome()
}

// onLocalPageMessage handles the connect and offline pages.
func (w *Window) onLocalPageMessage(message string) {
	var m struct {
		T     string `json:"t"`
		URL   string `json:"url"`
		Name  string `json:"name"`
		Force bool   `json:"force"`
	}
	if json.Unmarshal([]byte(message), &m) != nil {
		return
	}
	switch m.T {
	case "retry":
		w.loadPanel(w.lastURL)
	case "connect":
		w.app.tryAddPanel(m.URL, m.Name, m.Force, func(result map[string]any) {
			raw, _ := json.Marshal(result)
			w.content.Eval("window.onConnectResult&&window.onConnectResult(" + string(raw) + ")")
		})
	case "cancelConnect":
		if w.panel != nil {
			w.loadPanel(w.lastURL)
		}
	case "switchPanel":
		w.showConnect()
	}
}

// tryAddPanel checks that the address answers like this panel, then saves it.
// A new plain-HTTP origin needs a restart to join the browser arguments.
func (a *App) tryAddPanel(input, name string, force bool, done func(map[string]any)) {
	origin, err := normalizePanelURL(input)
	if err != nil {
		done(map[string]any{"ok": false, "code": "invalid"})
		return
	}
	go func() {
		code := ""
		if !force {
			code = probePanel(origin)
		}
		ui(func() {
			if code != "" {
				done(map[string]any{"ok": false, "code": code, "url": origin})
				return
			}
			id := newPanelID(origin)
			known := a.config.panel(id) != nil
			if !known {
				a.config.Panels = append(a.config.Panels, Panel{ID: id, Name: strings.TrimSpace(name), URL: origin})
			}
			a.config.Current = id
			a.config.save()
			done(map[string]any{"ok": true})
			if !known && strings.HasPrefix(origin, "http://") {
				time.AfterFunc(250*time.Millisecond, func() { ui(a.relaunch) })
				return
			}
			if window := a.focused(); window != nil {
				window.switchPanel(a.config.panel(id))
			}
		})
	}()
}

func probePanel(origin string) string {
	client := http.Client{
		Timeout:       8 * time.Second,
		Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Get(origin + "/login")
	if err != nil {
		return "unreachable"
	}
	defer response.Body.Close()
	if response.Header.Get("X-Api-Version") == "" {
		return "notPanel"
	}
	return ""
}

func (w *Window) switchPanel(panel *Panel) {
	if panel == nil {
		return
	}
	w.panel = panel
	w.hasBridge = false
	w.state = PanelState{}
	w.pageTitle = ""
	if w.id == "main" {
		w.app.config.Current = panel.ID
		w.app.config.save()
	}
	w.loadPanel(w.panelURL(""))
}

// ---- closing ----

func (w *Window) requestClose() {
	a := w.app
	if a.quitting {
		procDestroyWindow.Call(w.hwnd)
		return
	}
	// With more than one window open, X closes just this one.
	if len(a.order) > 1 {
		w.askPageThenClose()
		return
	}
	switch a.config.CloseAction {
	case "quit":
		w.askPageThenClose()
	case "tray":
		w.hide()
	default:
		if a.popup != nil {
			a.popup.showCloseAsk(w)
		} else {
			w.hide()
		}
	}
}

// askPageThenClose gives pages with unsaved work the chance to object.
func (w *Window) askPageThenClose() {
	if !w.hasBridge {
		w.finishClose()
		return
	}
	w.closing = true
	w.closeAck = false
	w.callBridge("requestClose")
	// A page too broken to answer must not stop the window from closing.
	time.AfterFunc(1500*time.Millisecond, func() {
		ui(func() {
			if w.closing && !w.closeAck {
				w.finishClose()
			}
		})
	})
}

func (w *Window) finishClose() {
	w.closing = false
	if w.quitAll || len(w.app.order) <= 1 {
		w.app.quit()
		return
	}
	procDestroyWindow.Call(w.hwnd)
}

// ---- shortcuts ----

func (w *Window) onAccelerator(vk uint) bool {
	ctrl, shift, alt := keyDown(vkControl), keyDown(vkShift), keyDown(vkMenu)
	if alt {
		return false
	}
	switch {
	case vk == vkF11 && !ctrl && !shift:
		ui(func() { w.setFullscreen(!w.fullscreen) })
		return true
	case vk == vkF12:
		return w.app.debugPort == 0
	case !ctrl:
		return false
	case vk == vkTab:
		ui(func() { w.cycleTab(shift) })
		return true
	case vk == 'N' && shift:
		ui(func() { w.app.openWindow(w.panel, "", newWindowID(), true) })
		return true
	case vk == 'T' && shift:
		w.callBridge("reopenClosed")
		return true
	case vk == 'W' && shift:
		if len(w.state.Tabs) > 0 {
			w.callBridge("close", w.state.Active)
		}
		return true
	case vk == vkOemComma:
		ui(func() {
			if w.app.popup != nil {
				w.app.popup.showSettings(w)
			}
		})
		return true
	case vk == 'U':
		return !w.inTerminal
	}
	// These belong to the shell while the terminal has the keyboard.
	if w.inTerminal || shift {
		return false
	}
	switch {
	case vk == 'T':
		w.callBridge("newTab")
		return true
	case vk == 'W':
		if len(w.state.Tabs) > 1 {
			w.callBridge("close", w.state.Active)
		}
		return true
	case vk >= '1' && vk <= '9':
		index := int(vk - '1')
		if vk == '9' {
			index = len(w.state.Tabs) - 1
		}
		if index >= 0 && index < len(w.state.Tabs) {
			w.callBridge("activate", w.state.Tabs[index].Path)
		}
		return true
	}
	return false
}

func (w *Window) cycleTab(back bool) {
	count := len(w.state.Tabs)
	if count < 2 {
		return
	}
	current := 0
	for index, tab := range w.state.Tabs {
		if tab.Path == w.state.Active {
			current = index
		}
	}
	next := (current + 1) % count
	if back {
		next = (current - 1 + count) % count
	}
	w.callBridge("activate", w.state.Tabs[next].Path)
}

// ---- window procedure ----

func windowProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	var w *Window
	if app != nil {
		w = app.windows[hwnd]
	}
	switch msg {
	case wmNCCalcSize:
		if wp != 0 {
			return frameCalc(hwnd, w, wp, lp)
		}
	case wmEraseBkgnd:
		if app != nil && app.bgBrush != 0 {
			client := clientRect(hwnd)
			procFillRect.Call(wp, uintptr(unsafe.Pointer(&client)), app.bgBrush)
			return 1
		}
	case wmGetMinMaxInfo:
		info := (*minMaxInfo)(unsafe.Pointer(lp))
		dpi := dpiOf(hwnd)
		info.MinTrackSize.X = int32(minWidthDIP * dpi / 96)
		info.MinTrackSize.Y = int32(minHeightDIP * dpi / 96)
		return 0
	}
	if w == nil {
		return defProc(hwnd, msg, wp, lp)
	}
	switch msg {
	case wmSize:
		w.layout()
		w.pushChrome()
	case wmMove:
		if w.content != nil {
			_ = w.content.NotifyParentWindowPositionChanged()
		}
		if w.chrome != nil {
			_ = w.chrome.NotifyParentWindowPositionChanged()
		}
	case wmActivate:
		active := wp&0xFFFF != waInactive
		w.pushChrome()
		if active {
			w.focusContent()
		}
	case wmSetFocus:
		w.focusContent()
	case wmExitSizeMove:
		w.savePlacement()
	case wmDpiChanged:
		suggested := (*rect)(unsafe.Pointer(lp))
		procSetWindowPos.Call(hwnd, 0, uintptr(suggested.Left), uintptr(suggested.Top), uintptr(suggested.w()), uintptr(suggested.h()), swpNoZOrder|swpNoActivate)
		w.layout()
		return 0
	case wmClose:
		w.requestClose()
		return 0
	case wmDestroy:
		w.savePlacement()
		app.removeWindow(w)
	}
	return defProc(hwnd, msg, wp, lp)
}

func (a *App) removeWindow(w *Window) {
	delete(a.windows, w.hwnd)
	for index, item := range a.order {
		if item == w {
			a.order = append(a.order[:index], a.order[index+1:]...)
			break
		}
	}
	if w.retry != nil {
		w.retry.Stop()
	}
}

// frameCalc removes only the top of the standard frame. The left, right and
// bottom frames stay real, so resizing, snapping and the system shadow are
// Windows' own; the title bar paints into the freed top.
func frameCalc(hwnd uintptr, w *Window, wp, lp uintptr) uintptr {
	params := (*ncCalcSizeParams)(unsafe.Pointer(lp))
	top := params.Rgrc[0].Top
	if w != nil && w.fullscreen {
		return 0
	}
	defProc(hwnd, wmNCCalcSize, wp, lp)
	params.Rgrc[0].Top = top
	if isZoomed(hwnd) {
		dpi := dpiOf(hwnd)
		params.Rgrc[0].Top += metricForDpi(smCySizeFrame, dpi) + metricForDpi(smCxPaddedBorder, dpi)
	}
	return 0
}

var (
	procClientToScreen   = user32.NewProc("ClientToScreen")
	procMonitorFromPoint = user32.NewProc("MonitorFromPoint")
)
