//go:build windows

package main

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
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
		addresses := []string{}
		for _, address := range panel.addressList() {
			addresses = append(addresses, address.URL)
		}
		panels = append(panels, map[string]any{"id": panel.ID, "name": panel.Name, "url": panel.URL, "icon": panel.Icon, "addresses": addresses, "pinned": panel.CertPin != "", "grants": grantsFor(panel), "current": w.panel != nil && w.panel.ID == panel.ID})
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	home := a.panelHome(w.panelID)
	adoptTo := ""
	if home != nil {
		adoptTo = home.id
	}
	w.emit(map[string]any{
		"t":          "state",
		"maximized":  isZoomed(w.hwnd),
		"fullscreen": w.fullscreen,
		"focused":    foreground == w.hwnd,
		"panels":     panels,
		"windows":    len(a.order),
		"detached":   w.detached(),
		"pinned":     w.top,
		"canAdopt":   home != nil && home != w,
		"adoptTo":    adoptTo,
		"lastKnown":  w.lastKnown(),
		"update":     a.updater.status(),
		"locked":     a.locked,
		"mini":       w.mini(),
		"quick":      w.quick(),
		"forwards":   a.forwardsState(w.panelID),
		"ai":         a.aiState(w.panelID),
		"settings": map[string]any{
			"closeAction": a.config.CloseAction, "autostart": autostartEnabled(), "notify": a.config.Notify,
			"hotkey": a.config.Hotkey, "hotkeyShow": a.config.HotkeyShow, "hotkeyPalette": a.config.HotkeyPalette, "hotkeyDrop": a.config.HotkeyDrop, "hotkeyAI": a.config.HotkeyAI,
			"hotkeyFailed": a.hotkeyFailed, "zoom": a.config.Zoom,
			"updateChannel": channelName(a.config.UpdateChannel), "prevVersion": prevVersion(), "proxy": a.config.Proxy,
			"mutedUntil": mutedUntil(a), "lock": a.config.Lock, "miniHosts": a.config.MiniHosts,
			"downloadConcurrency": a.downloadConcurrency(), "downloadRateKB": a.config.DownloadRateKB,
		},
	})
}

// allowedWhileLocked lists the only bridge messages accepted while the client
// is locked behind Windows Hello.
var allowedWhileLocked = map[string]bool{
	"ready":       true,
	"unlock":      true,
	"lockSignOut": true,
	"drag":        true,
	"resize":      true,
	"minimize":    true,
	"maximize":    true,
	"close":       true,
	"theme":       true,
	"look":        true,
	"title":       true,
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
		T         string            `json:"t"`
		Path      string            `json:"path"`
		URL       string            `json:"url"`
		Name      string            `json:"name"`
		Icon      string            `json:"icon"`
		ID        string            `json:"id"`
		Title     string            `json:"title"`
		Body      string            `json:"body"`
		Severity  string            `json:"severity"`
		Lang      string            `json:"lang"`
		Count     int               `json:"count"`
		Streak    int               `json:"streak"`
		Address   string            `json:"address"`
		Edge      string            `json:"edge"`
		Choice    string            `json:"choice"`
		Key       string            `json:"key"`
		Pin       string            `json:"pin"`
		Value     any               `json:"value"`
		Force     bool              `json:"force"`
		On        bool              `json:"on"`
		Remember  bool              `json:"remember"`
		Dark      bool              `json:"dark"`
		RGB       []uint8           `json:"rgb"`
		Look      *Look             `json:"look"`
		X         float64           `json:"x"`
		Y         float64           `json:"y"`
		Hosts     []trayHost        `json:"hosts"`
		Items     []trayPendingItem `json:"items"`
		PanelDown bool              `json:"panelDown"`
		Progress  *float64          `json:"progress"`
		Host      string            `json:"host"`
		Size      int64             `json:"size"`
		Tag       string            `json:"tag"`
		Content   string            `json:"content"`
		Minutes   int               `json:"minutes"`
		Root      string            `json:"root"`
		Dir       string            `json:"dir"`
		Retry     string            `json:"retry"`
		Ack       string            `json:"ack"`
		Req       string            `json:"req"`
		Forward   *Forward          `json:"forward"`
		Multimon  bool              `json:"multimon"`
		Drives    bool              `json:"drives"`
		Critical  int               `json:"critical"`
		Tool      string            `json:"tool"`
		Args      map[string]any    `json:"args"`
		Risk      string            `json:"risk"`
		Accept    string            `json:"accept"`
		Multiple  bool              `json:"multiple"`
	}
	if json.Unmarshal([]byte(message), &m) != nil {
		return
	}
	if _, known := bridgeTiers[m.T]; !known {
		logf("bridge: unknown message %q refused", m.T)
		return
	}
	if w.app != nil && w.app.locked && !allowedWhileLocked[m.T] {
		logf("bridge: message %q refused while locked", m.T)
		return
	}
	// A request the page waits on carries req: answering at once that it
	// arrived lets the page say "no answer" when the native side is stuck,
	// instead of waiting for ever (B4, B10 in acceptance, r390).
	if m.Req != "" {
		w.emit(map[string]any{"t": "ack", "req": m.Req})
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
			look := a.config.Theme.Look
			if m.Look != nil {
				look = m.Look.clean()
			}
			a.setTheme(Theme{Dark: m.Dark, BgRGB: [3]uint8{m.RGB[0], m.RGB[1], m.RGB[2]}, Look: look})
		}
	case "lang":
		if m.Lang != "" && m.Lang != a.config.Lang {
			a.config.Lang = m.Lang
			a.config.save()
			a.tray.refresh()
		}
	case "notify":
		if a.reporter(w) {
			a.notifyAlert(w, m.Title, m.Body, m.Severity, m.Path, m.Tag, m.Ack)
		}
	case "aiNotice":
		// A waiting AI change for the notification card (plan CA7).
		if a.reporter(w) {
			a.notifyAI(w, m.ID, m.Title, m.Body, m.Risk)
		}
	case "aiDecided":
		if a.cardWindow != nil {
			a.cardWindow.decided(w, m.ID, m.On, m.Content)
		}
	case "aiNoticeGone":
		// The change was handled elsewhere: its card notice goes.
		if a.cardWindow != nil {
			a.cardWindow.withdrawAI(w, m.ID)
		}
	case "alertGone":
		// The alert stopped firing: its card goes too (C-02).
		if a.cardWindow != nil {
			a.cardWindow.withdrawAlert(w, m.ID)
		}
	case "alerts":
		if a.reporter(w) {
			a.tray.setAlerts(w.panelID, m.Count, m.Critical)
		}
	case "clientTool":
		// A tool the panel's AI runs on this computer (plan CA2), asked
		// natively per call; the answer goes back to this window only.
		if clientToolToken.MatchString(m.ID) {
			id, tool, args := m.ID, m.Tool, m.Args
			go w.runClientTool(id, tool, args)
		}
	case "quickContinue":
		// The quick-ask window hands its conversation to the main window (plan CA6).
		w.continueInMain(m.ID)
	case "trayDuty":
		// The duty card in short (design D): a number and the streak, never
		// what the items are.
		if a.reporter(w) {
			a.tray.setDuty(w.panelID, m.Count, m.Streak)
		}
	case "trayPending":
		// What needs the user, with its steps, for the tray menu (plan C-11).
		if a.reporter(w) {
			a.tray.setPending(w.panelID, m.Items)
		}
	case "pendingDone":
		// The answer to a step picked in the tray menu.
		flags := uint32(niifInfo)
		if !m.On {
			flags = niifWarning
		}
		a.tray.balloon(a.t("待我处理", "Waiting for me"), clipRunes(m.Content, 200), flags)
	case "trayWaiting":
		// AI changes waiting for this user's confirmation (plan CA4): a
		// number for the tray, never what they are.
		if a.reporter(w) {
			a.tray.setWaiting(w.panelID, m.Count)
		}
	case "saveFile":
		// Received: the page stops waiting for an answer, even while the save
		// dialog is still open.
		w.emit(map[string]any{"t": "saveAck", "id": m.ID})
		if m.Root != "" && !a.granted(w.panelID, "files") {
			// Saving into a folder given to the client writes into it.
			save := m
			ui(func() {
				if !a.consent(w.panelID, "files", "") {
					w.emit(map[string]any{"t": "saveFile", "id": save.ID, "state": "failed", "name": save.Name, "error": a.t("已在这台电脑上拒绝", "Refused on this computer")})
					return
				}
				a.saveFile(w, save.ID, save.Host, save.Path, save.Name, save.Size, save.Root, save.Dir, save.Retry)
			})
			break
		}
		a.saveFile(w, m.ID, m.Host, m.Path, m.Name, m.Size, m.Root, m.Dir, m.Retry)
	case "localRootAdd":
		ui(func() { a.addLocalRoot(w) })
	case "localRootRemove":
		a.removeLocalRoot(w, m.ID)
	case "aiBrowserShow":
		showAIBrowser()
	case "aiFolderAdd":
		purpose, start := m.Name, m.Path
		ui(func() { a.addAIRoot(w, purpose, start) })
	case "aiPickImages":
		count := m.Count
		ui(func() { a.pickAIImages(w, count) })
	case "pickFiles":
		reqID, accept, multi := m.ID, m.Accept, m.Multiple
		ui(func() { a.pickFilesForInput(w, reqID, accept, multi) })
	case "aiFolderRemove":
		a.removeAIRoot(w, m.ID)
		w.pushState()
	case "aiRefresh":
		w.pushState()
	case "aiSiteForget":
		forgetAIBrowserSite(m.Key)
		w.pushState()
	case "aiTermClose":
		closeAITerms(m.ID)
		a.aiStateSoon(w)
	case "aiReveal":
		revealAIPath(m.Path)
	case "aiAgentsOpen":
		openAIAgentsDir()
	case "aiExtensionsOpen":
		openAIExtensionsDir()
	case "saveCancel":
		a.cancelDownload(m.ID)
	case "saveReveal":
		a.revealDownload(m.ID)
	case "saveCopy":
		w.copySavedDownload(m.ID)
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
	case "zoomStep":
		if delta, ok := m.Value.(float64); ok {
			next := 1.0
			if delta != 0 {
				cur := a.config.Zoom
				if cur < 0.75 || cur > 1.5 {
					cur = 1.0
				}
				next = float64(int((cur+delta)*100+0.5)) / 100
				if next < 0.75 {
					next = 0.75
				}
				if next > 1.5 {
					next = 1.5
				}
			}
			a.config.Zoom = next
			for _, window := range a.order {
				if window.view != nil {
					window.view.PutZoomFactor(next)
				}
			}
			a.config.save()
		}
	case "openLogs":
		shellOpen(dataDir())
	case "exportDiagnostics":
		a.exportDiagnostics(w)
	case "revealDiagnostics":
		a.revealDiagnostics()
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
	case "windowPrepare":
		w.emit(map[string]any{"t": "windowPrepared", "id": m.ID, "ok": a.prepareDetach(w, m.ID)})
	case "windowCommit":
		ok := a.detachPending[m.ID] == w && w.panel != nil && validPanelPath(m.Path)
		if !ok {
			w.emit(map[string]any{"t": "windowOpened", "id": m.ID, "ok": false})
			break
		}
		// The new window's view is created outside this page's message
		// callback: creating it from inside one never completed and left the
		// client stuck (found in acceptance, r390).
		delete(a.detachPending, m.ID)
		panel, path, id := w.panel, m.Path, m.ID
		ui(func() {
			opened := a.openDetached(panel, path, id)
			w.emit(map[string]any{"t": "windowOpened", "id": id, "ok": opened})
		})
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
		address, multimon, drives, panelID := m.Address, m.Multimon, m.Drives, w.panelID
		if !mstscTarget.MatchString(address) {
			break
		}
		ui(func() {
			if !a.consent(panelID, "launch", a.t("远程桌面：", "Remote Desktop: ")+address) {
				return
			}
			args := []string{"/v:" + address}
			if multimon || drives {
				// Monitors and drives are only settable in a connection file.
				if path, err := writeRDPFile(address, multimon, drives); err == nil {
					args = []string{path}
				} else {
					logf("mstsc file: %v", err)
				}
			}
			if err := exec.Command("mstsc.exe", args...).Start(); err != nil {
				logf("mstsc: %v", err)
			}
		})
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
	case "addressAdd":
		id, input, pin, force := m.ID, m.URL, m.Pin, m.Force
		ui(func() {
			target := id
			if panel := a.config.panel(id); panel != nil {
				target = panel.URL
			}
			if !a.consent(w.panelID, "address", target+" → "+input) {
				w.emit(map[string]any{"t": "addressResult", "ok": false, "code": "refused"})
				return
			}
			a.addAddress(w, id, input, pin, force)
		})
	case "addressUse":
		a.useAddress(w, m.ID, m.URL)
	case "addressRemove":
		a.removeAddress(m.ID, m.URL)
	case "certLook":
		a.lookAtCertificate(w, m.ID)
	case "certTrust":
		a.trustCertificate(w, m.ID, m.Pin)
	case "set":
		if capability := a.settingCapability(m.Key, m.Value); capability != "" {
			key, value := m.Key, m.Value
			ui(func() {
				if a.consent(w.panelID, capability, settingDetail(key, value)) {
					a.onSetting(key, value)
				}
				w.pushState()
			})
			break
		}
		a.onSetting(m.Key, m.Value)
		w.pushState()
	case "grantRevoke":
		if a.setGrant(m.ID, m.Key, false) {
			a.panelsChanged()
		}
	case "editLocal":
		id, name, content, choose := m.ID, m.Name, m.Content, m.On
		ui(func() {
			if !a.consent(w.panelID, "launch", a.t("用本机程序编辑：", "Edit with a program on this computer: ")+name) {
				w.emit(map[string]any{"t": "localEditOpened", "id": id, "error": "refused"})
				return
			}
			problem := a.openLocalEdit(w, id, name, content, choose)
			w.emit(map[string]any{"t": "localEditOpened", "id": id, "error": problem})
		})
	case "localEditSaved":
		if edit := a.edits[m.ID]; edit != nil && edit.window == w {
			edit.markSynced(m.Content)
		}
	case "localEditStop":
		if edit := a.edits[m.ID]; edit != nil && edit.window == w {
			a.stopLocalEdit(m.ID)
		}
	case "recent":
		a.rememberPage(w, m.Path, m.Title)
	case "mute":
		if m.Minutes >= 0 && m.Minutes <= 24*60 {
			a.muteFor(time.Duration(m.Minutes) * time.Minute)
		}
	case "lockNow":
		ui(func() { a.lock("asked") })
	case "unlock", "testHello":
		kind := m.T
		message := a.t("确认是你本人，以解锁 Server Panel", "Confirm it's you to unlock Server Panel")
		if kind == "testHello" {
			message = a.t("确认是你本人，以开启客户端锁定", "Confirm it's you to turn on the client lock")
		}
		ui(func() {
			verifyHello(w.hwnd, message, func(result string) {
				if kind == "unlock" && result == "verified" && a.locked {
					a.unlocked()
				}
				if a.windows[w.hwnd] == w {
					w.emit(map[string]any{"t": "helloResult", "kind": kind, "result": result})
				}
			})
		})
	case "lockSignOut":
		if a.locked {
			ui(a.signOutEverywhere)
		}
	case "forwardSave":
		if m.Forward != nil {
			item, panel := *m.Forward, w.panelID
			ui(func() {
				if !a.consent(panel, "forward", forwardDetail(item)) {
					w.emit(map[string]any{"t": "forwardRejected", "code": "refused"})
					return
				}
				if !a.saveForward(panel, item) {
					w.emit(map[string]any{"t": "forwardRejected"})
				}
			})
		}
	case "forwardDelete":
		panel, id := w.panelID, m.ID
		ui(func() { a.deleteForward(panel, id) })
	case "forwardToggle":
		panel, id, on := w.panelID, m.ID, m.On
		ui(func() {
			if on {
				item := a.config.forward(panel, id)
				if item == nil || !a.consent(panel, "forward", forwardDetail(*item)) {
					w.pushState()
					return
				}
			}
			a.toggleForward(panel, id, on)
		})
	case "openMini":
		panel := w.panel
		ui(func() { a.openMini(panel) })
	case "overview":
		a.sendOverview(w)
	case "checkUpdate":
		a.updater.checkNow()
	case "downloadUpdate":
		go a.updater.download()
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
	look := theme.Look
	clientLook.Store(&look)
	a.config.save()
	// Keep the class background brush alive while existing windows reference it;
	// new paints use WebView's background color directly.
	if a.bgBrush == 0 {
		a.bgBrush, _, _ = procCreateSolidBrush.Call(colorRef(theme.BgRGB[0], theme.BgRGB[1], theme.BgRGB[2]))
	}
	for _, window := range a.order {
		if window.view != nil {
			window.view.SetBackgroundColour(theme.BgRGB[0], theme.BgRGB[1], theme.BgRGB[2], 255)
		}
		window.applyFrame(isForegroundWindow(window.hwnd))
	}
}

func (a *App) onSetting(key string, value any) {
	switch key {
	case "closeAction":
		if text, ok := value.(string); ok && (text == "ask" || text == "tray" || text == "quit") {
			a.config.CloseAction = text
		}
	case "aiShell":
		if text, ok := value.(string); ok && validAIShell(text) {
			if text == "auto" {
				text = ""
			}
			a.config.AIShell = text
			setAIShell(text)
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
		a.setHotkey(&a.config.HotkeyShow, value, a.config.HotkeyPalette, a.config.HotkeyDrop, a.config.HotkeyAI)
	case "hotkeyPalette":
		a.setHotkey(&a.config.HotkeyPalette, value, a.config.HotkeyShow, a.config.HotkeyDrop, a.config.HotkeyAI)
	case "hotkeyDrop":
		a.setHotkey(&a.config.HotkeyDrop, value, a.config.HotkeyShow, a.config.HotkeyPalette, a.config.HotkeyAI)
	case "hotkeyAI":
		a.setHotkey(&a.config.HotkeyAI, value, a.config.HotkeyShow, a.config.HotkeyPalette, a.config.HotkeyDrop)
	case "proxy":
		if text, ok := value.(string); ok && validProxySetting(strings.TrimSpace(text)) {
			a.config.Proxy = strings.TrimSpace(text)
			setProxySetting(a.config.Proxy)
			// Open connections went the old way; new ones go the new way.
			for _, gateway := range a.gateways {
				gateway.route.Load().transport.CloseIdleConnections()
			}
		}
	case "lock":
		raw, _ := json.Marshal(value)
		var lock LockSettings
		if json.Unmarshal(raw, &lock) == nil && lock.IdleMinutes >= 0 && lock.IdleMinutes <= 240 {
			lock.Locked = a.locked
			a.config.Lock = lock
		}
	case "miniHosts":
		raw, _ := json.Marshal(value)
		var hosts []string
		if json.Unmarshal(raw, &hosts) == nil && len(hosts) <= 64 {
			a.config.MiniHosts = hosts
			a.broadcastState()
		}
	case "downloadConcurrency":
		if n, ok := value.(float64); ok && n >= 1 && n <= 10 && n == float64(int(n)) {
			a.config.DownloadConcurrency = int(n)
			a.startQueuedDownloads()
		}
	case "downloadRateKB":
		if n, ok := value.(float64); ok && n >= 0 && n <= 1<<20 && n == float64(int(n)) {
			a.config.DownloadRateKB = int(n)
			downloadLimit.set(int64(n) * 1024)
		}
	case "zoom":
		if zoom, ok := value.(float64); ok && zoom >= 0.75 && zoom <= 1.5 {
			a.config.Zoom = zoom
			for _, window := range a.order {
				if window.view != nil {
					window.view.PutZoomFactor(zoom)
				}
			}
		}
	}
	a.config.save()
}

// tryAddPanel checks that the address answers like a panel, then saves it and
// takes the asking window there. A certificate the system does not trust comes
// back with its fingerprint for the person to accept; only then is it pinned.
func (a *App) tryAddPanel(input, name, pin string, force bool, done func(map[string]any), w *Window) {
	if _, err := normalizePanelURL(input); err != nil {
		done(map[string]any{"ok": false, "code": "invalid"})
		return
	}
	go func() {
		answer := findPanel(input, pin, force)
		ui(func() {
			if answer.code != "" {
				done(answer.result())
				return
			}
			origin := answer.origin
			id := newPanelID(origin)
			if panel := a.config.panelAt(origin); panel != nil {
				id = panel.ID
				a.moveTo(panel, origin, pin)
			} else {
				a.config.Panels = append(a.config.Panels, Panel{ID: id, Name: strings.TrimSpace(name), URL: origin, CertPin: pin})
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

// panelAnswer is what came of looking for a panel at what someone typed.
type panelAnswer struct {
	origin, code, fingerprint string
	// why says what kind of "unreachable" it was: dns, refused or timeout.
	why string
	// plain is the unencrypted address that also answers, when a certificate is
	// what stands in the way of the encrypted one.
	plain string
}

func (p panelAnswer) result() map[string]any {
	return map[string]any{"ok": p.code == "", "code": p.code, "url": p.origin, "fingerprint": p.fingerprint, "plain": p.plain, "why": p.why}
}

// findPanel probes what was typed. An address with no scheme tries HTTPS first:
// nobody should end up unencrypted just because they left it out. A panel that
// only speaks HTTP is not kept waiting for long on an HTTPS port that says nothing.
func findPanel(input, pin string, force bool) panelAnswer {
	origin, err := normalizePanelURL(input)
	if err != nil {
		return panelAnswer{code: "invalid"}
	}
	if force {
		return panelAnswer{origin: origin}
	}
	if strings.Contains(input, "://") || pin != "" {
		code, fingerprint := probePanel(origin, pin)
		return panelAnswer{origin: origin, code: code, fingerprint: fingerprint, why: probeReason(origin, code)}
	}
	secure := "https://" + strings.TrimPrefix(origin, "http://")
	answer := bestOfProbes(secure, origin, plainHTTPPatience, probePanel)
	if answer.code == "unreachable" {
		// Neither scheme answered: name the address as typed, and why HTTPS failed.
		answer.why = probeReason(secure, answer.code)
		answer.origin = strings.TrimPrefix(origin, "http://")
	}
	return answer
}

// probeReasons keeps why the last probe of an origin could not connect.
var probeReasons sync.Map

func probeReason(origin, code string) string {
	if code != "unreachable" {
		return ""
	}
	why, _ := probeReasons.Load(origin)
	text, _ := why.(string)
	return text
}

// unreachableWhy sorts a failed connection: no such name, nothing listening
// on the port, or no answer at all (wrong address, or a firewall).
func unreachableWhy(err error) string {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "dns"
	}
	text := strings.ToLower(err.Error())
	if strings.Contains(text, "refused") {
		return "refused"
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() || strings.Contains(text, "timeout") || strings.Contains(text, "timed out") {
		return "timeout"
	}
	return ""
}

const plainHTTPPatience = 3 * time.Second

func bestOfProbes(secure, plain string, patience time.Duration, probe func(origin, pin string) (string, string)) panelAnswer {
	type outcome struct{ code, fingerprint string }
	run := func(origin string) chan outcome {
		out := make(chan outcome, 1)
		go func() {
			code, fingerprint := probe(origin, "")
			out <- outcome{code, fingerprint}
		}()
		return out
	}
	secureDone, plainDone := run(secure), run(plain)
	var ofSecure, ofPlain outcome
	select {
	case ofSecure = <-secureDone:
		ofPlain = <-plainDone
	case ofPlain = <-plainDone:
		if ofPlain.code != "" {
			ofSecure = <-secureDone
			break
		}
		select {
		case ofSecure = <-secureDone:
		case <-time.After(patience):
			return panelAnswer{origin: plain}
		}
	}
	switch ofSecure.code {
	case "":
		return panelAnswer{origin: secure}
	case "certificate":
		answer := panelAnswer{origin: secure, code: "certificate", fingerprint: ofSecure.fingerprint}
		if ofPlain.code == "" {
			answer.plain = plain
		}
		return answer
	}
	return panelAnswer{origin: plain, code: ofPlain.code, fingerprint: ofPlain.fingerprint}
}

// moveTo makes an address the one the panel is reached at, right away.
func (a *App) moveTo(panel *Panel, origin, pin string) {
	panel.useAddress(origin, pin)
	if gateway := a.gateways[panel.ID]; gateway != nil {
		if err := gateway.setRoute(origin, pin); err != nil {
			logf("panel address: %v", err)
		}
	}
	a.config.save()
}

// failOver looks for another address once the one in use has stopped answering.
func (a *App) failOver(id string) {
	panel := a.config.panel(id)
	if panel == nil || a.failingOver[id] || time.Since(a.lastFailover[id]) < failoverPause {
		return
	}
	candidates := failoverCandidates(panel.addressList(), panel.URL)
	if len(candidates) == 0 {
		return
	}
	active := panel.URL
	a.failingOver[id] = true
	go func() {
		found := firstAnswering(candidates, probePanel)
		ui(func() {
			delete(a.failingOver, id)
			a.lastFailover[id] = time.Now()
			panel := a.config.panel(id)
			// Someone may have chosen an address in the meantime.
			if found == nil || panel == nil || panel.URL != active || !panel.hasAddress(found.URL) {
				return
			}
			logf("panel %s: %s stopped answering, moved to %s", id, active, found.URL)
			a.moveTo(panel, found.URL, found.CertPin)
			a.panelsChanged()
		})
	}()
}

const failoverPause = 20 * time.Second

// firstAnswering asks all at once and takes the earliest in the list that answers.
func firstAnswering(list []PanelAddress, probe func(origin, pin string) (string, string)) *PanelAddress {
	answers := make([]bool, len(list))
	var wait sync.WaitGroup
	for index, address := range list {
		wait.Add(1)
		go func() {
			defer wait.Done()
			code, _ := probe(address.URL, address.CertPin)
			answers[index] = code == ""
		}()
	}
	wait.Wait()
	for index := range list {
		if answers[index] {
			return &list[index]
		}
	}
	return nil
}

// addAddress gives a panel one more address, checked the way a new panel is. It
// stays a spare: the address in use only changes when someone chooses it.
func (a *App) addAddress(w *Window, id, input, pin string, force bool) {
	reply := func(result map[string]any) {
		result["t"] = "addressResult"
		w.emit(result)
	}
	if a.config.panel(id) == nil {
		reply(map[string]any{"ok": false, "code": "invalid"})
		return
	}
	go func() {
		answer := findPanel(input, pin, force)
		ui(func() {
			panel := a.config.panel(id)
			if answer.code != "" || panel == nil {
				reply(answer.result())
				return
			}
			if other := a.config.panelAt(answer.origin); other != nil {
				if other.ID == id && pin != "" {
					// A spare address whose certificate was just accepted again.
					a.setAddressPin(panel, answer.origin, pin)
					reply(map[string]any{"ok": true, "url": answer.origin})
					a.panelsChanged()
				} else if other.ID == id {
					reply(map[string]any{"ok": false, "code": "exists", "url": answer.origin})
				} else {
					reply(map[string]any{"ok": false, "code": "otherPanel", "url": answer.origin})
				}
				return
			}
			panel.Addresses = append(slices.Clone(panel.addressList()), PanelAddress{URL: answer.origin, CertPin: pin})
			a.config.save()
			reply(map[string]any{"ok": true, "url": answer.origin})
			a.panelsChanged()
		})
	}()
}

func (a *App) setAddressPin(panel *Panel, origin, pin string) {
	if panel.URL == origin {
		a.moveTo(panel, origin, pin)
		return
	}
	list := slices.Clone(panel.addressList())
	for index := range list {
		if list[index].URL == origin {
			list[index].CertPin = pin
		}
	}
	panel.Addresses = list
	a.config.save()
}

// useAddress moves a panel to an address the person chose, if it answers there.
func (a *App) useAddress(w *Window, id, origin string) {
	reply := func(result map[string]any) {
		result["t"] = "addressResult"
		w.emit(result)
	}
	panel := a.config.panel(id)
	if panel == nil || !panel.hasAddress(origin) {
		reply(map[string]any{"ok": false, "code": "invalid"})
		return
	}
	pin := ""
	for _, address := range panel.addressList() {
		if address.URL == origin {
			pin = address.CertPin
		}
	}
	go func() {
		code, fingerprint := probePanel(origin, pin)
		ui(func() {
			panel := a.config.panel(id)
			if code != "" || panel == nil || !panel.hasAddress(origin) {
				reply(panelAnswer{origin: origin, code: code, fingerprint: fingerprint, why: probeReason(origin, code)}.result())
				return
			}
			a.moveTo(panel, origin, pin)
			reply(map[string]any{"ok": true, "url": origin})
			a.panelsChanged()
		})
	}()
}

// removeAddress drops an address. The last one can't go; removing the one in use
// moves to the next.
func (a *App) removeAddress(id, origin string) {
	panel := a.config.panel(id)
	if panel == nil {
		return
	}
	wasInUse := panel.URL == origin
	if !panel.dropAddress(origin) {
		return
	}
	if wasInUse {
		a.moveTo(panel, panel.URL, panel.CertPin)
	} else {
		a.config.save()
	}
	a.panelsChanged()
}

// lookAtCertificate shows the certificate the panel presents now beside the one
// that was accepted, for the person to compare with the server.
func (a *App) lookAtCertificate(w *Window, id string) {
	panel := a.config.panel(id)
	if panel == nil {
		return
	}
	origin, old := panel.URL, panel.CertPin
	go func() {
		fingerprint := peerFingerprint(origin)
		ui(func() {
			w.emit(map[string]any{"t": "certInfo", "id": id, "url": origin, "old": old, "fingerprint": fingerprint})
		})
	}()
}

// trustCertificate accepts a new certificate without losing the panel's login,
// name or other addresses. The pin must match what the panel presents now, and a
// certificate the system trusts by itself needs no pin at all, or the next
// renewal would be refused again.
func (a *App) trustCertificate(w *Window, id, pin string) {
	reply := func(ok bool, code string) {
		w.emit(map[string]any{"t": "certResult", "id": id, "ok": ok, "code": code})
	}
	panel := a.config.panel(id)
	if panel == nil || pin == "" {
		reply(false, "invalid")
		return
	}
	origin := panel.URL
	go func() {
		code, _ := probePanel(origin, pin)
		kept := pin
		if code == "" {
			if system, _ := probePanel(origin, ""); system == "" {
				kept = ""
			}
		}
		ui(func() {
			panel := a.config.panel(id)
			if code != "" || panel == nil || panel.URL != origin {
				reply(false, code)
				return
			}
			logf("panel %s: certificate accepted again", id)
			a.moveTo(panel, origin, kept)
			reply(true, "")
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
		probeReasons.Store(origin, unreachableWhy(err))
		return "unreachable", ""
	}
	defer response.Body.Close()
	if response.Header.Get("X-Api-Version") == "" {
		// Plain HTTP sent to a port that only speaks HTTPS.
		if strings.HasPrefix(origin, "http://") && response.StatusCode == http.StatusBadRequest {
			head, _ := io.ReadAll(io.LimitReader(response.Body, 512))
			if strings.Contains(string(head), "HTTP request to an HTTPS server") {
				return "httpsOnly", ""
			}
		}
		return "notPanel", ""
	}
	return "", ""
}

// peerFingerprint reads the certificate only to show it, so it is not verified.
// It goes the way the panel's own requests do, through the proxy if there is one.
func peerFingerprint(origin string) string {
	seen := ""
	transport := &http.Transport{
		Proxy:               panelProxy,
		TLSHandshakeTimeout: 5 * time.Second,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12, VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) > 0 {
				seen = certFingerprint(state.PeerCertificates[0])
			}
			// Seen is all that was wanted; nothing is sent to an unchecked server.
			return errFingerprintRead
		}},
	}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 8 * time.Second}
	if response, err := client.Get(origin + "/"); err == nil {
		response.Body.Close()
	}
	return seen
}

var errFingerprintRead = errors.New("certificate read")

func (a *App) removePanel(id string) {
	forgetGrants(id)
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
	// Forget the login and offline cache too, even if the panel was never opened
	// in this session: removing a panel should leave nothing of it behind.
	if gateway := a.gateways[id]; gateway != nil {
		gateway.forgetSession()
	}
	_ = os.Remove(filepath.Join(dataDir(), "sessions", id+".bin"))
	_ = os.RemoveAll(filepath.Join(dataDir(), "offline", id))
	a.dropGateway(id)
	a.config.save()
	for _, window := range append([]*Window(nil), a.order...) {
		// Pointers into the old slice are gone; re-resolve them all.
		if window.panelID == id {
			// Only the main window has somewhere else to go.
			if window.id != "main" {
				window.panel = nil
				window.panelID = ""
				procPostMessageW.Call(window.hwnd, wmClose, 0, 0)
				continue
			}
			if current := a.config.currentPanel(); current != nil {
				window.switchPanel(current)
			} else {
				window.panel = nil
				window.panelID = ""
				window.showConnect()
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
