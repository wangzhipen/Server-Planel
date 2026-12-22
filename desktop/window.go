//go:build windows

package main

import (
	_ "embed"
	"runtime/debug"
	"strings"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

//go:embed assets/init.js
var initScript string

const (
	minWidthDIP  = 1024
	minHeightDIP = 640
	// detachedMinW and detachedMinH bound a detached window (DIP).
	detachedMinW = 520
	detachedMinH = 360
)

// Window is one top-level window. The whole client area is one WebView showing
// the client's interface from the local gateway; the title bar is part of it.
type Window struct {
	pageTitle          string
	upload             *float64 // share of the page's uploads that has gone, while it has any
	app                *App
	id                 string
	wanted             [4]int32 // where it was asked to open: x, y, width, height
	hwnd               uintptr
	view               *edge.Chromium
	panel              *Panel
	panelID            string
	gateway            *Gateway
	startPath          string
	show               bool
	ready              bool
	fullscreen         bool
	saved              windowPlacement
	savedStyle         uintptr
	closing            bool
	closeAck           bool
	quitAll            bool
	top                bool
	embedErr           error
	clipboardDownloads map[string]clipboardDownload
}

func newWindow(a *App, panel *Panel, path, id string, show bool) *Window {
	w := &Window{app: a, id: id, panel: panel, startPath: path, show: show}
	if panel != nil {
		w.panelID = panel.ID
	}
	x, y, width, height := defaultBounds()
	placement := a.config.Window
	if id == "main" && placement != nil && placement.W >= 400 && placement.H >= 300 {
		x, y, width, height = placement.X, placement.Y, placement.W, placement.H
	} else if miniID.MatchString(id) {
		x, y, width, height = miniBounds()
		if entry := a.detachedEntry(id); entry != nil && entry.Place != nil && entry.Place.W >= 120 && entry.Place.H >= 80 {
			x, y, width, height = entry.Place.X, entry.Place.Y, entry.Place.W, entry.Place.H
		}
	} else if quickID.MatchString(id) {
		x, y, width, height = quickBounds()
	} else if keptWindowID.MatchString(id) {
		x, y, width, height = detachedBounds(a.detachedEntry(id))
	} else if id != "main" {
		if primary := a.primary(); primary != nil {
			r := windowRect(primary.hwnd)
			x, y, width, height = r.Left+36, r.Top+36, r.w(), r.h()
		}
	}
	// A display that held the window last time may be gone.
	x, y, width, height = fitRestored(x, y, width, height)
	w.hwnd = createWindow(0, windowClass, "Server Panel", wsOverlappedWindow, x, y, width, height, 0)
	w.wanted = [4]int32{x, y, width, height}
	// Apply DWM rounded corners, top shadow extension and themed 1px outer border.
	w.applyFrame(true)
	// Recompute the frame now that the proc is in charge of WM_NCCALCSIZE.
	procSetWindowPos.Call(w.hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpFrameChanged)
	return w
}

func (w *Window) applyFrame(active bool) {
	if w == nil || w.hwnd == 0 || w.app == nil {
		return
	}
	theme := w.app.config.Theme
	applyWindowFrame(w.hwnd, theme.BgRGB, theme.Dark, active)
}

func (w *Window) detached() bool { return detachedID.MatchString(w.id) }

// detachedBounds is where the window was, or a smaller one under the pointer,
// where a tab dragged out of the title bar was let go.
func detachedBounds(entry *DetachedWindow) (x, y, width, height int32) {
	if entry != nil && entry.Place != nil && entry.Place.W >= 400 && entry.Place.H >= 300 {
		return entry.Place.X, entry.Place.Y, entry.Place.W, entry.Place.H
	}
	var cursor point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	monitor, _, _ := procMonitorFromPoint.Call(uintptr(uint32(cursor.X))|uintptr(uint32(cursor.Y))<<32, monitorNearest)
	info := monitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	width = min(int32(float64(info.Work.w())*.62), info.Work.w())
	height = min(int32(float64(info.Work.h())*.72), info.Work.h())
	x = max(info.Work.Left, min(cursor.X-width/4, info.Work.Right-width))
	y = max(info.Work.Top, min(cursor.Y-16, info.Work.Bottom-height))
	return x, y, width, height
}

// setTop keeps the window above others, for something to watch while working elsewhere.
func (w *Window) setTop(on bool) {
	after := hwndNoTopmost
	if on {
		after = hwndTopmost
	}
	procSetWindowPos.Call(w.hwnd, after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	w.top = on
	if entry := w.app.detachedEntry(w.id); entry != nil {
		entry.Top = on
		w.app.config.save()
	}
	w.pushState()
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
	entry := a.detachedEntry(w.id)
	if entry != nil && entry.Top {
		w.setTop(true)
	}
	if w.show {
		if (w.id == "main" && a.config.Window != nil && a.config.Window.Max) || (entry != nil && entry.Place != nil && entry.Place.Max) {
			procShowWindow.Call(w.hwnd, swMaximize)
		} else {
			procShowWindow.Call(w.hwnd, swShowNormal)
		}
		procSetForegroundWindow.Call(w.hwnd)
	}
	view := edge.NewChromium()
	view.DataPath = dataDir() + "\\webview"
	view.AdditionalBrowserArgs = browserArgs(a.debugPort)
	view.SetErrorCallback(func(err error) {
		// Tearing the view down reports errors that mean nothing.
		if !a.quitting && !w.closing {
			if w.view == nil && w.embedErr == nil {
				w.embedErr = err
			}
			logf("webview: %v\n%s", err, debug.Stack())
		}
	})
	view.MessageCallback = func(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		source, _ := args.GetSource()
		w.onMessage(message, source)
	}
	if !view.Embed(w.hwnd) {
		w.embedFailed()
		return
	}
	view.SurviveErrors = true
	bg := a.config.Theme.BgRGB
	view.SetBackgroundColour(bg[0], bg[1], bg[2], 255)
	w.view = view
	view.NavigationCompletedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2NavigationCompletedEventArgs) {
		if w.gateway == nil {
			return
		}
		uri, err := sender.GetSource()
		if err != nil || uri == "" || uri == "about:blank" {
			return
		}
		if uri != w.gateway.origin && !strings.HasPrefix(uri, w.gateway.origin+"/") {
			logf("window %s: blocked navigation outside gateway origin: %s", w.id, clipHead(uri, 120))
			ui(func() { w.load("") })
		}
	}
	view.AddWebResourceRequestedFilter("*", edge.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_DOCUMENT)
	view.WebResourceRequestedCallback = func(request *edge.ICoreWebView2WebResourceRequest, args *edge.ICoreWebView2WebResourceRequestedEventArgs) {
		if w.gateway == nil {
			return
		}
		uri, err := request.GetUri()
		if err != nil || uri == "" || uri == "about:blank" || uri == w.gateway.origin || strings.HasPrefix(uri, w.gateway.origin+"/") {
			return
		}
		logf("window %s: blocked document request outside gateway: %s", w.id, clipHead(uri, 120))
		if env := view.Environment(); env != nil {
			if resp, respErr := env.CreateWebResourceResponse([]byte("Forbidden"), 403, "Forbidden", "text/plain; charset=utf-8"); respErr == nil {
				defer resp.Release()
				_ = args.PutResponse(resp)
			}
		}
	}
	view.ProcessFailedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
		logf("page process failed, reloading")
		ui(func() {
			if !w.closing && w.view != nil {
				w.load("")
			}
		})
	}
	view.ContainsFullScreenElementChangedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2ContainsFullScreenElementChangedEventArgs) {
		on, err := sender.GetContainsFullScreenElement()
		if err == nil {
			ui(func() { w.setFullscreen(on) })
		}
	}
	if settings, err := view.GetSettings(); err == nil {
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutAreDevToolsEnabled(a.debugPort > 0)
		_ = settings.PutIsZoomControlEnabled(true)
		_ = settings.PutIsBuiltInErrorPageEnabled(false)
		// Every shortcut is the interface's own; the browser's mean nothing here.
		_ = settings.PutAreBrowserAcceleratorKeysEnabled(false)
	}
	_ = view.PutIsSwipeNavigationEnabled(false)
	view.PutZoomFactor(a.config.Zoom)
	view.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateAllow)
	view.Init(strings.ReplaceAll(initScript, "__WINDOW_ID__", w.id))
	followMonitorScale(view)
	w.layout()
	w.load(w.startPath)
}

// embedFailed closes a window whose page view could not be created, so it is
// neither left blank on screen nor restored at the next start. The reason is
// already in the log.
func (w *Window) embedFailed() {
	logf("window %s: page view could not be created; closing it", w.id)
	w.closing = true
	w.view = nil
	if w.id == "main" && w.app != nil && !w.app.quitting {
		detail := ""
		if w.embedErr != nil {
			detail = "\n\n" + w.embedErr.Error()
		}
		// The self-check names the cause it can see (a folder it may not
		// write, a blocked local port, a full disk, a crash) and saves a
		// diagnostics file, so the answer is more than "repair WebView2".
		cause, _ := startupCauseText(w.app.config.Lang)
		if messageBox(w.hwnd, w.app.t(
			"无法启动 WebView2 渲染组件。"+detail+"\n\n"+cause+"\n\n如果上面没有发现问题，可能是 WebView2 没有完整安装或版本不兼容：点击「是」下载微软官方 WebView2 在线安装程序进行修复。",
			"Failed to initialize the WebView2 runtime."+detail+"\n\n"+cause+"\n\nIf nothing above explains it, WebView2 may be incomplete or incompatible: click Yes to download the official Microsoft WebView2 Evergreen Bootstrapper to repair it."), "Server Panel", mbYesNo|mbIconWarn) == idYes {
			shellOpen(webview2BootstrapperURL)
		}
		// With no page view in the main window and no other window open,
		// staying in the tray only keeps the single-instance lock: the next
		// start after repairing WebView2 would hand over to this broken run
		// instead of starting fresh. Leave, so it starts clean.
		if len(w.app.order) <= 1 {
			defer ui(w.app.quit)
		}
	}
	procDestroyWindow.Call(w.hwnd)
}

// load opens a page of this window's panel, or the connect screen without one.
func (w *Window) load(path string) {
	if w.mini() {
		path = miniPath
	} else if w.quick() {
		path = quickPath
	}
	if w.panel == nil {
		w.showConnect()
		return
	}
	gateway, err := w.app.gatewayFor(w.panel)
	if err != nil {
		logf("gateway: %v", err)
		w.app.gatewayFailed(w, err)
		return
	}
	w.gateway = gateway
	w.ready = false
	next := "/app/"
	if validPanelPath(path) {
		next = "/app" + path
	}
	w.view.Navigate(gateway.bootURL(next))
}

func (w *Window) showConnect() {
	gateway, err := w.app.homeGateway()
	if err != nil {
		logf("gateway: %v", err)
		w.app.gatewayFailed(w, err)
		return
	}
	w.gateway = gateway
	w.ready = false
	w.view.Navigate(gateway.bootURL("/app/"))
}

func (w *Window) switchPanel(panel *Panel) {
	if panel == nil {
		return
	}
	w.panel = panel
	w.panelID = panel.ID
	if w.id == "main" {
		w.app.config.Current = panel.ID
		w.app.config.save()
	}
	for index := range w.app.config.Detached {
		if w.app.config.Detached[index].ID == w.id && w.app.config.Detached[index].Panel != panel.ID {
			w.app.config.Detached[index].Panel = panel.ID
			w.app.config.save()
		}
	}
	w.app.syncTrayPanels()
	w.pageTitle = ""
	w.applyTitle()
	w.load("")
}

// applyTitle names the window for the taskbar. With several panels it also says
// which panel, or two windows on the same page could not be told apart.
func (w *Window) applyTitle() {
	title := "Server Panel"
	if len(w.app.config.Panels) > 1 && w.panel != nil {
		title = w.panel.label() + " - " + title
	}
	if w.pageTitle != "" {
		title = w.pageTitle + " - " + title
	}
	procSetWindowTextW.Call(w.hwnd, up(title))
}

// navigate takes the running interface to a page.
func (w *Window) navigate(path string) {
	if w.ready {
		w.emit(map[string]any{"t": "navigate", "path": path})
		w.focusContent()
		return
	}
	w.load(path)
}

func (w *Window) layout() {
	if w.view == nil {
		return
	}
	client := clientRect(w.hwnd)
	w.view.ResizeWithBounds(&edge.Rect{Left: 0, Top: 0, Right: client.Right, Bottom: client.Bottom})
}

// followMonitorScale undoes the library's default of a fixed scale, so pages are
// drawn for the monitor the window is on and follow it across monitors.
func followMonitorScale(view *edge.Chromium) {
	if controller := view.GetController().GetICoreWebView2Controller3(); controller != nil {
		_ = controller.PutShouldDetectMonitorScaleChanges(true)
	}
}

// A window still gets activated while minimized, hidden or disabled by a dialog
// of its own (saving a file), and the view refuses focus then. Asking anyway only
// fills the log with errors that mean nothing.
func (w *Window) focusContent() {
	if w.view == nil || isIconic(w.hwnd) || !isVisible(w.hwnd) || !isEnabled(w.hwnd) {
		return
	}
	w.view.Focus()
}

func (w *Window) bringToFront() {
	if isIconic(w.hwnd) {
		procShowWindow.Call(w.hwnd, swRestore)
	} else {
		procShowWindow.Call(w.hwnd, swShow)
	}
	procSetForegroundWindow.Call(w.hwnd)
	// A client started in the tray created its WebView while hidden.
	if w.view != nil {
		_ = w.view.Show()
	}
	w.emit(map[string]any{"t": "windowShown", "shown": true})
	w.focusContent()
}

func (w *Window) hide() {
	w.savePlacement()
	procShowWindow.Call(w.hwnd, swHide)
	// The WebView keeps running so alerts still arrive; the pages can rest.
	w.emit(map[string]any{"t": "windowShown", "shown": false})
}

func (w *Window) savePlacement() {
	entry := w.app.detachedEntry(w.id)
	if (w.id != "main" && entry == nil) || w.fullscreen {
		return
	}
	placement := windowPlacement{}
	placement.Length = uint32(unsafe.Sizeof(placement))
	procGetWindowPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&placement)))
	normal := placement.Normal
	if normal.w() <= 0 || normal.h() <= 0 {
		return
	}
	place := &Placement{X: normal.Left, Y: normal.Top, W: normal.w(), H: normal.h(), Max: isZoomed(w.hwnd)}
	if entry != nil {
		entry.Place = place
	} else {
		w.app.config.Window = place
	}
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
	w.emit(map[string]any{"t": "fullscreen", "on": on})
}

// ---- closing ----

func (w *Window) requestClose() {
	a := w.app
	logf("close requested: action %q, %d windows, quitting %v", a.config.CloseAction, len(a.order), a.quitting)
	if a.quitting {
		procDestroyWindow.Call(w.hwnd)
		return
	}
	// With more than one window open, X closes just this one. The main window's
	// tabs stay alive out of sight: it is where the others come back to.
	if len(a.order) > 1 {
		if w.id == "main" {
			w.hide()
		} else {
			w.askPageThenClose()
		}
		return
	}
	switch a.config.CloseAction {
	case "quit":
		w.askPageThenClose()
	case "tray":
		w.hide()
	default:
		if w.ready {
			w.emit(map[string]any{"t": "closeAsk"})
		} else {
			w.hide()
		}
	}
}

func (w *Window) requestQuit() {
	w.quitAll = true
	w.askPageThenClose()
}

// askPageThenClose gives pages with unsaved work the chance to object.
func (w *Window) askPageThenClose() {
	if !w.ready {
		w.finishClose()
		return
	}
	w.closing = true
	w.closeAck = false
	w.emit(map[string]any{"t": "requestClose"})
	// A page too broken to answer must not stop the window from closing.
	afterFunc1500(func() {
		if w.closing && !w.closeAck {
			w.finishClose()
		}
	})
}

// finishClose waits for the message loop: the page's answer arrives inside the
// view's own callback, and a view can't be torn down from there.
func (w *Window) finishClose() {
	ui(func() {
		if w.app.windows[w.hwnd] != w {
			return
		}
		if w.quitAll || len(w.app.order) <= 1 {
			w.app.quit()
			return
		}
		procDestroyWindow.Call(w.hwnd)
	})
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
		if w != nil && w.small() {
			info.MinTrackSize.X = int32(miniMinW * dpi / 96)
			info.MinTrackSize.Y = int32(miniMinH * dpi / 96)
		} else if w != nil && w.detached() {
			// A detached page is something to keep beside other work: it may
			// shrink well below the main window's minimum.
			info.MinTrackSize.X = int32(detachedMinW * dpi / 96)
			info.MinTrackSize.Y = int32(detachedMinH * dpi / 96)
		}
		return 0
	}
	if w == nil {
		return defProc(hwnd, msg, wp, lp)
	}
	switch msg {
	case wmSize:
		w.layout()
		w.pushState()
	case wmMove:
		if w.view != nil {
			_ = w.view.NotifyParentWindowPositionChanged()
		}
	case wmActivate:
		active := wp&0xFFFF != waInactive
		w.applyFrame(active)
		w.pushState()
		if active {
			w.focusContent()
			if app != nil && app.updater != nil {
				app.updater.checkSoon()
			}
		}
	case wmSetFocus:
		w.focusContent()
	case wmExitSizeMove:
		w.savePlacement()
	case wmDisplayChange:
		w.keepOnScreen()
	case wmDpiChanged:
		suggested := (*rect)(unsafe.Pointer(lp))
		procSetWindowPos.Call(hwnd, 0, uintptr(suggested.Left), uintptr(suggested.Top), uintptr(suggested.w()), uintptr(suggested.h()), swpNoZOrder|swpNoActivate)
		w.layout()
		return 0
	case wmClose:
		w.requestClose()
		return 0
	case wmDestroy:
		logf("window destroyed: closing %v, quitting %v", w.closing, app.quitting)
		w.closing = true
		w.view = nil
		w.savePlacement()
		app.removeWindow(w)
		if !app.quitting {
			app.forgetDetached(w.id)
			app.syncTrayPanels()
			app.quitIfOnlyHiddenMainLeft()
		}
	}
	return defProc(hwnd, msg, wp, lp)
}

func (a *App) removeWindow(w *Window) {
	a.stopEditsOf(w)
	delete(a.windows, w.hwnd)
	for index, item := range a.order {
		if item == w {
			a.order = append(a.order[:index], a.order[index+1:]...)
			break
		}
	}
}

// frameCalc removes only the top of the standard frame. The left, right and
// bottom frames stay real, so resizing, snapping and the system shadow are
// Windows' own; the interface's title bar paints into the freed top.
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
