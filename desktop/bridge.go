//go:build windows

package main

import (
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"time"
	"unsafe"
)

// The native half of the interface. The page asks for what only the program can
// do (window, tray, settings, panels, updates) with a JSON message and hears back
// through window.__spNative. Requests only count from the client's own pages.

var mstscTarget = regexp.MustCompile(`^[A-Za-z0-9.\-:\[\]]{1,128}$`)

func validPanelPath(path string) bool {
	return strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") && !strings.Contains(path, "\\") && len(path) < 2048
}

// trustedSource is true for the client's own pages on this window's gateway. A
// page the panel rendered has another path and cannot speak for the client.
func (w *Window) trustedSource(source string) bool {
	parsed, err := url.Parse(source)
	if err != nil || w.gateway == nil || parsed.Scheme+"://"+parsed.Host != w.gateway.origin {
		return false
	}
	return parsed.Path == "/login" || parsed.Path == "/app" || strings.HasPrefix(parsed.Path, "/app/")
}

func (w *Window) emit(event map[string]any) {
	if w.view == nil {
		return
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return
	}
	w.view.Eval("window.__spNative&&window.__spNative(" + string(raw) + ")")
}

// pushState sends the page everything the program knows that it shows.
func (w *Window) pushState() {
	if !w.ready {
		return
	}
	a := w.app
	panels := make([]map[string]any, 0, len(a.config.Panels))
	for _, panel := range a.config.Panels {
		panels = append(panels, map[string]any{"id": panel.ID, "name": panel.Name, "url": panel.URL, "icon": panel.Icon, "current": w.panel != nil && w.panel.ID == panel.ID})
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	home := a.panelHome(w.panelID)
	adoptTo := ""
	if home != nil {
		adoptTo = home.id
	}
	w.emit(map[string]any{
		"t":         "state",
		"maximized": isZoomed(w.hwnd),
		"focused":   foreground == w.hwnd,
		"panels":    panels,
		"windows":   len(a.order),
		"detached":  w.detached(),
		"pinned":    w.top,
		"canAdopt":  home != nil && home != w,
		"adoptTo":   adoptTo,
		"lastKnown": w.lastKnown(),
		"update":    a.updater.status(),
		"settings": map[string]any{
			"closeAction": a.config.CloseAction, "autostart": autostartEnabled(), "notify": a.config.Notify,
			"hotkey": a.config.Hotkey, "hotkeyShow": a.config.HotkeyShow, "hotkeyPalette": a.config.HotkeyPalette,
			"hotkeyFailed": a.hotkeyFailed, "zoom": a.config.Zoom,
			"updateChannel": channelName(a.config.UpdateChannel), "prevVersion": prevVersion(),
		},
	})
}

// resizeEdges are the grips the interface draws along the window's edges.
var resizeEdges = map[string]uintptr{
	"n": htTop, "s": htBottom, "w": htLeft, "e": htRight,
	"nw": htTopLeft, "ne": htTopRight, "sw": htBottomLeft, "se": htBottomRight,
}

func (w *Window) onMessage(message, source string) {
	// One bad message must not take every window and download with it.
	defer func() {
		if failure := recover(); failure != nil {
			logf("message handler: %v\n%s", failure, debug.Stack())
		}
	}()
	if !w.trustedSource(source) {
		return
	}
	var m struct {
		T         string     `json:"t"`
		Path      string     `json:"path"`
		URL       string     `json:"url"`
		Name      string     `json:"name"`
		Icon      string     `json:"icon"`
		ID        string     `json:"id"`
		Title     string     `json:"title"`
		Body      string     `json:"body"`
		Severity  string     `json:"severity"`
		Lang      string     `json:"lang"`
		Count     int        `json:"count"`
		Address   string     `json:"address"`
		Edge      string     `json:"edge"`
		Choice    string     `json:"choice"`
		Key       string     `json:"key"`
		Pin       string     `json:"pin"`
		Value     any        `json:"value"`
		Force     bool       `json:"force"`
		On        bool       `json:"on"`
		Remember  bool       `json:"remember"`
		Dark      bool       `json:"dark"`
		RGB       []uint8    `json:"rgb"`
		X         float64    `json:"x"`
		Y         float64    `json:"y"`
		Hosts     []trayHost `json:"hosts"`
		PanelDown bool       `json:"panelDown"`
		Progress  *float64   `json:"progress"`
		Host      string     `json:"host"`
		Size      int64      `json:"size"`
	}
	if json.Unmarshal([]byte(message), &m) != nil {
		return
	}
	a := w.app
	switch m.T {
	case "ready":
		w.ready = true
		a.updater.markRunning()
		w.applyTitle()
		w.pushState()
	case "title":
		w.pageTitle = m.Title
		w.applyTitle()
	case "drag":
		procReleaseCapture.Call()
		procPostMessageW.Call(w.hwnd, wmNCLButtonDown, htCaption, 0)
	case "resize":
		hit, ok := resizeEdges[m.Edge]
		if !ok {
			return
		}
		var cursor point
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
		procReleaseCapture.Call()
		procPostMessageW.Call(w.hwnd, wmNCLButtonDown, hit, uintptr(uint32(uint16(cursor.X))|uint32(uint16(cursor.Y))<<16))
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
	case "fullscreen":
		w.setFullscreen(!w.fullscreen)
	case "quit":
		w.requestQuit()
	case "closeChoice":
		if m.Remember && (m.Choice == "quit" || m.Choice == "tray") {
			a.config.CloseAction = m.Choice
			a.config.save()
		}
		if m.Choice == "quit" {
			w.askPageThenClose()
		} else if m.Choice == "tray" {
			w.hide()
			a.tray.hintOnce()
		}
	case "closeAck":
		w.closeAck = true
	case "closeOK":
		w.finishClose()
	case "closeCancel":
		w.closing = false
		w.quitAll = false
	case "theme":
		if len(m.RGB) == 3 {
			a.setTheme(Theme{Dark: m.Dark, BgRGB: [3]uint8{m.RGB[0], m.RGB[1], m.RGB[2]}})
		}
	case "lang":
		if m.Lang != "" && m.Lang != a.config.Lang {
			a.config.Lang = m.Lang
			a.config.save()
			a.tray.refresh()
		}
	case "notify":
		if a.reporter(w) {
			a.notify(w, m.Title, m.Body, m.Severity, m.Path)
		}
	case "alerts":
		if a.reporter(w) {
			a.tray.setAlerts(w.panelID, m.Count)
		}
	case "saveFile":
		a.saveFile(w, m.ID, m.Host, m.Path, m.Name, m.Size)
	case "saveCancel":
		a.cancelDownload(m.ID)
	case "saveReveal":
		a.revealDownload(m.ID)
	case "uploadProgress":
		w.upload = nil
		if m.Progress != nil && *m.Progress >= 0 && *m.Progress <= 1 {
			w.upload = m.Progress
		}
		a.showTaskbarProgress(w)
	case "trayStatus":
		if a.reporter(w) {
			wasUp := a.tray.report(w.panelID).answering()
			a.tray.setStatus(w.panelID, m.Hosts, m.PanelDown)
			w.rememberHosts(m.Hosts, m.PanelDown, wasUp)
		}
	case "external":
		if strings.HasPrefix(m.URL, "http://") || strings.HasPrefix(m.URL, "https://") {
			shellOpen(m.URL)
		}
	case "openLogs":
		shellOpen(dataDir())
	case "panelPage":
		// A page only the panel can show, such as a public status page.
		if w.panel != nil && validPanelPath(m.Path) {
			shellOpen(w.panel.URL + m.Path)
		}
	case "window":
		if w.panel != nil && validPanelPath(m.Path) {
			panel, path, id := w.panel, m.Path, m.ID
			if !detachedID.MatchString(id) {
				id = "d" + newWindowID()[1:]
			}
			ui(func() { a.openDetached(panel, path, id) })
		}
	case "pin":
		w.setTop(m.On)
	case "paletteClosed":
		chosen := m.On
		ui(func() { a.paletteClosed(chosen) })
	case "hotkeyRecording":
		// While a new shortcut is being pressed, the old one must not fire.
		if m.On {
			a.unregisterHotkeys()
		} else {
			a.applyHotkeys()
		}
		w.pushState()
	case "adopt":
		// A page going back to its panel's full window, which may be hidden.
		home := a.panelHome(w.panelID)
		if home != nil && home != w && validPanelPath(m.Path) {
			path := m.Path
			ui(func() {
				home.bringToFront()
				home.emit(map[string]any{"t": "adopt", "path": path})
			})
		}
	case "newWindow":
		// A new view can't be created from inside this one's callback.
		panel := w.panel
		ui(func() { a.openWindow(panel, "", newWindowID(), true) })
	case "mstsc":
		if mstscTarget.MatchString(m.Address) {
			if err := exec.Command("mstsc.exe", "/v:"+m.Address).Start(); err != nil {
				logf("mstsc: %v", err)
			}
		}
	case "connect":
		a.tryAddPanel(m.URL, m.Name, m.Pin, m.Force, func(result map[string]any) {
			result["t"] = "connectResult"
			w.emit(result)
		}, w)
	case "showConnect":
		w.showConnect()
	case "cancelConnect":
		// Back to what this window had, which only the main one keeps as current.
		panel := a.config.panel(w.panelID)
		if panel == nil {
			panel = a.config.currentPanel()
		}
		w.switchPanel(panel)
	case "openPanel":
		// A view can't be created from inside this one's callback.
		id := m.ID
		ui(func() { a.showPanel(id) })
	case "switchPanel":
		if panel := a.config.panel(m.ID); panel != nil {
			w.switchPanel(panel)
		}
	case "removePanel":
		a.removePanel(m.ID)
	case "panelEdit":
		if panel := a.config.panel(m.ID); panel != nil {
			panel.Name = cleanPanelName(m.Name)
			if validPanelIcon(m.Icon) {
				panel.Icon = m.Icon
			} else {
				logf("panel icon refused: %d bytes", len(m.Icon))
			}
			a.config.save()
			a.panelsChanged()
		}
	case "set":
		a.onSetting(m.Key, m.Value)
		w.pushState()
	case "checkUpdate":
		a.updater.checkNow()
	case "applyUpdate":
		ui(a.updater.apply)
	case "rollbackUpdate":
		ui(a.updater.rollBack)
	}
}

func (a *App) setTheme(theme Theme) {
	if theme == a.config.Theme {
		return
	}
	a.config.Theme = theme
	a.config.save()
	if a.bgBrush != 0 {
		procDeleteObject.Call(a.bgBrush)
	}
	a.bgBrush, _, _ = procCreateSolidBrush.Call(colorRef(theme.BgRGB[0], theme.BgRGB[1], theme.BgRGB[2]))
	for _, window := range a.order {
		if window.view != nil {
			window.view.SetBackgroundColour(theme.BgRGB[0], theme.BgRGB[1], theme.BgRGB[2], 255)
		}
	}
}

func (a *App) onSetting(key string, value any) {
	switch key {
	case "closeAction":
		if text, ok := value.(string); ok && (text == "ask" || text == "tray" || text == "quit") {
			a.config.CloseAction = text
		}
	case "updateChannel":
		if text, ok := value.(string); ok && (text == "stable" || text == "beta") {
			a.config.UpdateChannel = text
			a.updater.checkNow()
		}
	case "autostart":
		if on, ok := value.(bool); ok && setAutostart(on) == nil {
			a.config.Autostart = on
		}
	case "notify":
		if on, ok := value.(bool); ok {
			a.config.Notify = on
		}
	case "hotkey":
		if on, ok := value.(bool); ok {
			a.config.Hotkey = on
			a.applyHotkeys()
		}
	case "hotkeyShow":
		a.setHotkey(&a.config.HotkeyShow, a.config.HotkeyPalette, value)
	case "hotkeyPalette":
		a.setHotkey(&a.config.HotkeyPalette, a.config.HotkeyShow, value)
	case "zoom":
		if zoom, ok := value.(float64); ok && zoom >= 0.75 && zoom <= 1.5 {
			a.config.Zoom = zoom
			for _, window := range a.order {
				window.view.PutZoomFactor(zoom)
			}
		}
	}
	a.config.save()
}

// tryAddPanel checks that the address answers like a panel, then saves it and
// takes the asking window there. A certificate the system does not trust comes
// back with its fingerprint for the person to accept; only then is it pinned.
func (a *App) tryAddPanel(input, name, pin string, force bool, done func(map[string]any), w *Window) {
	origin, err := normalizePanelURL(input)
	if err != nil {
		done(map[string]any{"ok": false, "code": "invalid"})
		return
	}
	go func() {
		code, fingerprint := "", ""
		if !force {
			code, fingerprint = probePanel(origin, pin)
		}
		ui(func() {
			if code != "" {
				done(map[string]any{"ok": false, "code": code, "url": origin, "fingerprint": fingerprint})
				return
			}
			id := newPanelID(origin)
			if panel := a.config.panel(id); panel == nil {
				a.config.Panels = append(a.config.Panels, Panel{ID: id, Name: strings.TrimSpace(name), URL: origin, CertPin: pin})
			} else if panel.CertPin != pin {
				panel.CertPin = pin
				a.dropGateway(id)
			}
			if w == nil {
				a.config.Current = id
			}
			a.config.save()
			done(map[string]any{"ok": true})
			if w != nil {
				w.switchPanel(a.config.panel(id))
			}
			a.panelsChanged()
		})
	}()
}

func probePanel(origin, pin string) (code, fingerprint string) {
	client := http.Client{
		Timeout:       8 * time.Second,
		Transport:     newPanelTransport(pin),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Get(origin + "/login")
	if err != nil {
		if isCertError(err) {
			return "certificate", peerFingerprint(origin)
		}
		return "unreachable", ""
	}
	defer response.Body.Close()
	if response.Header.Get("X-Api-Version") == "" {
		return "notPanel", ""
	}
	return "", ""
}

// peerFingerprint reads the certificate only to show it, so it is not verified.
func peerFingerprint(origin string) string {
	parsed, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	address := parsed.Host
	if _, _, err := net.SplitHostPort(address); err != nil {
		address = net.JoinHostPort(address, "443")
	}
	connection, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", address, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12})
	if err != nil {
		return ""
	}
	defer connection.Close()
	certificates := connection.ConnectionState().PeerCertificates
	if len(certificates) == 0 {
		return ""
	}
	return certFingerprint(certificates[0])
}

func (a *App) removePanel(id string) {
	next := a.config.Panels[:0:0]
	for _, panel := range a.config.Panels {
		if panel.ID != id {
			next = append(next, panel)
		}
	}
	a.config.Panels = next
	if a.config.Current == id {
		a.config.Current = ""
	}
	// Forget the login too: removing a panel should leave nothing of it behind.
	if gateway := a.gateways[id]; gateway != nil {
		gateway.forgetSession()
	}
	a.dropGateway(id)
	a.config.save()
	for _, window := range append([]*Window(nil), a.order...) {
		// Pointers into the old slice are gone; re-resolve them all.
		if window.panel != nil {
			if window.panelID == id {
				// Only the main window has somewhere else to go.
				if window.id != "main" {
					window.panel = nil
					procPostMessageW.Call(window.hwnd, wmClose, 0, 0)
					continue
				}
				if current := a.config.currentPanel(); current != nil {
					window.switchPanel(current)
				} else {
					window.showConnect()
				}
			}
		}
	}
	a.panelsChanged()
}

// rememberHosts keeps the page's report for when the panel can't be asked: at the
// next start a page may have nothing else to show.
func (w *Window) rememberHosts(hosts []trayHost, down, wasUp bool) {
	if w.panel == nil {
		return
	}
	changed := false
	if down {
		// The moment it went away is the last moment these were true. A panel that
		// has been down since the client started keeps the time it already has.
		changed = wasUp
	} else if len(hosts) > 0 {
		changed = !slices.Equal(w.panel.LastHosts, hosts)
		w.panel.LastHosts = hosts
	}
	if changed {
		w.panel.LastSeen = time.Now().Unix()
		w.app.config.save()
		w.pushState()
	}
}

func (w *Window) lastKnown() any {
	if w.panel == nil || w.panel.LastSeen == 0 {
		return nil
	}
	return map[string]any{"at": w.panel.LastSeen, "hosts": w.panel.LastHosts}
}

func channelName(channel string) string {
	if channel == "beta" {
		return channel
	}
	return "stable"
}

func prevVersion() string {
	if canRollBack() {
		return app.config.PrevVersion
	}
	return ""
}

// panelsChanged is for after the list changes: windows hold pointers into the old
// list, and their menus and titles depend on what is in it.
func (a *App) panelsChanged() {
	for _, window := range a.order {
		if window.panel != nil {
			window.panel = a.config.panel(window.panelID)
		}
		window.applyTitle()
		window.pushState()
	}
	a.syncTrayPanels()
}

// showSystemMenu is the system menu of a right-click on the title bar.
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

// toScreen converts a position in the page to screen pixels.
func (w *Window) toScreen(x, y float64) point {
	r := point{}
	procClientToScreen.Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	scale := float64(dpiOf(w.hwnd)) / 96 * w.app.config.Zoom
	return point{X: r.X + int32(x*scale), Y: r.Y + int32(y*scale)}
}
