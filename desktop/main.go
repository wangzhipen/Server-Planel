//go:build windows

// Command ServerPanel is the Windows desktop client of the panel: a native
// window whose title bar shows the panel's own tabs, with tray, notifications,
// shortcuts and self-update around the real panel pages.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// Version is replaced by the release build.
var Version = "1.0.0"

const (
	windowClass = "ServerPanelWindow"
	popupClass  = "ServerPanelPopup"
	agentClass  = "ServerPanelAgent"
	mutexName   = "Local\\ServerPanelDesktop"
)

// App owns everything that outlives one window. All of its fields are touched
// on the UI thread only; other goroutines go through ui().
type App struct {
	config    *Config
	windows   map[uintptr]*Window
	order     []*Window
	agent     uintptr
	popup     *Popup
	tray      *Tray
	icon      uintptr
	bgBrush   uintptr
	debugPort int
	mutex     windows.Handle
	updater   *Updater
	quitting  bool
	lastAlert string
}

var (
	app       *App
	uiMu      sync.Mutex
	uiQueue   []func()
	logger    *log.Logger
	wndProcCB = syscall.NewCallback(windowProc)
	popProcCB = syscall.NewCallback(popupProc)
	agtProcCB = syscall.NewCallback(agentProc)
)

func init() { runtime.LockOSThread() }

func logf(format string, args ...any) {
	if logger != nil {
		logger.Printf(format, args...)
	}
}

// ui runs fn on the UI thread.
func ui(fn func()) {
	uiMu.Lock()
	uiQueue = append(uiQueue, fn)
	uiMu.Unlock()
	if app != nil && app.agent != 0 {
		procPostMessageW.Call(app.agent, wmUITask, 0, 0)
	}
}

func drainUI() {
	uiMu.Lock()
	queue := uiQueue
	uiQueue = nil
	uiMu.Unlock()
	for _, fn := range queue {
		fn()
	}
}

func main() {
	portable := flag.Bool("portable", false, "run from here without installing")
	dataFlag := flag.String("data-dir", "", "keep settings and the browser profile here")
	background := flag.Bool("background", false, "start in the tray")
	uninstall := flag.Bool("uninstall", false, "remove the client")
	debugPort := flag.Int("debug-port", 0, "expose the WebViews on this DevTools port")
	flag.Parse()
	dataDirVal = *dataFlag

	procSetProcessDpiContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	procCoInitializeEx.Call(0, 2)              // COINIT_APARTMENTTHREADED

	if err := os.MkdirAll(dataDir(), 0o700); err == nil {
		if file, err := os.OpenFile(filepath.Join(dataDir(), "desktop.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			logger = log.New(file, "", log.LstdFlags)
		}
	}
	cleanupAfterUpdate()
	if *uninstall {
		runUninstall()
		return
	}

	// A second launch hands its link to the running client and leaves.
	mutex, err := windows.CreateMutex(nil, false, utf16p(mutexName))
	if err == windows.ERROR_ALREADY_EXISTS {
		forwardToRunning(flag.Args())
		return
	}

	if !*portable && installIfNeeded(flag.Args()) {
		return
	}

	config := loadConfig()
	if version, _ := webviewloader.GetAvailableCoreWebView2BrowserVersionString(""); version == "" {
		if messageBox(0, text(config.Lang, "运行面板需要 Microsoft Edge WebView2 组件，这台电脑还没有安装。现在打开下载页面吗？", "Microsoft Edge WebView2 is needed to run the panel and is not installed. Open the download page?"), "Server Panel", mbYesNo|mbIconInfo) == idYes {
			shellOpen("https://developer.microsoft.com/microsoft-edge/webview2/")
		}
		return
	}

	app = &App{config: config, windows: map[uintptr]*Window{}, debugPort: *debugPort, mutex: mutex}
	app.run(*background, flag.Args())
}

func text(lang, zh, en string) string {
	if strings.HasPrefix(lang, "zh") {
		return zh
	}
	return en
}

func (a *App) t(zh, en string) string { return text(a.config.Lang, zh, en) }

func (a *App) run(background bool, args []string) {
	a.icon = loadAppIcon()
	bg := a.config.Theme.BgRGB
	a.bgBrush, _, _ = procCreateSolidBrush.Call(colorRef(bg[0], bg[1], bg[2]))
	registerClass(windowClass, csDblClks, wndProcCB, a.icon, 0)
	registerClass(popupClass, csDropShadow, popProcCB, a.icon, 0)
	registerClass(agentClass, 0, agtProcCB, a.icon, 0)
	a.agent = createWindow(0, agentClass, "Server Panel Agent", 0, 0, 0, 0, 0, 0)
	if a.config.Hotkey {
		// Ctrl+Alt+P brings the client back from anywhere; a clash with another
		// program just leaves the shortcut unavailable.
		procRegisterHotKey.Call(a.agent, 1, modControl|modAlt|modNoRepeat, 'P')
	}
	a.tray = newTray(a.agent, a.icon)
	a.updater = newUpdater()

	a.openWindow(a.config.currentPanel(), "", "main", !background)
	if link := deepLinkFrom(args); link != "" {
		ui(func() { a.handleLink(link) })
	}
	// The popup's WebView takes a moment to create, so it is made once the main
	// window is up rather than when a menu is first opened.
	time.AfterFunc(600*time.Millisecond, func() {
		ui(func() { a.popup = newPopup() })
	})
	a.updater.start()

	var msg winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	a.tray.remove()
}

// openWindow makes a top-level window showing one panel. path may be empty.
func (a *App) openWindow(panel *Panel, path, id string, show bool) *Window {
	window := newWindow(a, panel, path, id, show)
	a.windows[window.hwnd] = window
	a.order = append(a.order, window)
	window.start()
	return window
}

// primary is the window tray actions act on.
func (a *App) primary() *Window {
	if len(a.order) == 0 {
		return nil
	}
	return a.order[0]
}

func (a *App) focused() *Window {
	foreground, _, _ := procGetForegroundWindow.Call()
	if window := a.windows[foreground]; window != nil {
		return window
	}
	return a.primary()
}

func (a *App) showMain() {
	window := a.primary()
	if window == nil {
		window = a.openWindow(a.config.currentPanel(), "", "main", true)
	}
	window.bringToFront()
}

func (a *App) toggleMain() {
	window := a.primary()
	if window != nil && isVisible(window.hwnd) && !isIconic(window.hwnd) {
		foreground, _, _ := procGetForegroundWindow.Call()
		if foreground == window.hwnd {
			window.hide()
			return
		}
	}
	a.showMain()
}

// quit leaves for real, whatever the close setting says.
func (a *App) quit() {
	a.quitting = true
	if window := a.primary(); window != nil {
		window.savePlacement()
	}
	a.config.save()
	for _, window := range append([]*Window(nil), a.order...) {
		procDestroyWindow.Call(window.hwnd)
	}
	procPostQuitMessage.Call(0)
}

// relaunch restarts the process: the WebView's browser arguments are fixed at
// creation, and a new plain-HTTP panel has to be among them.
func (a *App) relaunch() {
	a.quitting = true
	if window := a.primary(); window != nil {
		window.savePlacement()
	}
	a.config.save()
	a.tray.remove()
	windows.CloseHandle(a.mutex)
	exe, _ := os.Executable()
	args := []string{}
	if dataDirVal != "" {
		args = append(args, "--data-dir="+dataDirVal)
	}
	if a.debugPort > 0 {
		args = append(args, fmt.Sprintf("--debug-port=%d", a.debugPort))
	}
	args = append(args, "--portable")
	if err := exec.Command(exe, args...).Start(); err != nil {
		logf("relaunch: %v", err)
	}
	for _, window := range append([]*Window(nil), a.order...) {
		procDestroyWindow.Call(window.hwnd)
	}
	procPostQuitMessage.Call(0)
}

func (a *App) broadcastChrome() {
	for _, window := range a.order {
		window.pushChrome()
	}
	if a.popup != nil {
		a.popup.pushTheme()
	}
}

// handleLink opens a serverpanel://open?panel=<origin>&path=/hosts/x link. The
// origin must already be configured: a link can never add a server.
func (a *App) handleLink(link string) {
	origin, path, ok := parseDeepLink(link)
	if !ok {
		a.showMain()
		return
	}
	var panel *Panel
	for index := range a.config.Panels {
		if origin == "" || a.config.Panels[index].URL == origin {
			panel = &a.config.Panels[index]
			break
		}
	}
	if panel == nil {
		a.showMain()
		return
	}
	window := a.focused()
	if window == nil || window.panel == nil || window.panel.ID != panel.ID {
		window = nil
		for _, candidate := range a.order {
			if candidate.panel != nil && candidate.panel.ID == panel.ID {
				window = candidate
				break
			}
		}
	}
	if window == nil {
		a.openWindow(panel, path, newWindowID(), true)
		return
	}
	window.bringToFront()
	window.navigate(path)
}

func newWindowID() string { return fmt.Sprintf("w%d", time.Now().UnixNano()) }

func forwardToRunning(args []string) {
	target, _, _ := procFindWindowW.Call(up(agentClass), 0)
	if target == 0 {
		return
	}
	payload, _ := json.Marshal(args)
	data := copyDataStruct{Data: 1, Size: uint32(len(payload))}
	if len(payload) > 0 {
		data.Ptr = uintptr(unsafe.Pointer(&payload[0]))
	}
	// The running client needs to be allowed to take the foreground.
	windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow").Call(^uintptr(0))
	procSendMessageW.Call(target, wmCopyData, 0, uintptr(unsafe.Pointer(&data)))
}

func agentProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case wmUITask:
		drainUI()
		return 0
	case wmHotkey:
		if app != nil {
			app.toggleMain()
		}
		return 0
	case wmTray:
		if app != nil {
			app.tray.onEvent(uint32(lp))
		}
		return 0
	case wmCopyData:
		data := (*copyDataStruct)(unsafe.Pointer(lp))
		if data.Data != 1 || data.Size > 64*1024 || app == nil {
			return 0
		}
		raw := unsafe.Slice((*byte)(unsafe.Pointer(data.Ptr)), data.Size)
		var args []string
		_ = json.Unmarshal(raw, &args)
		link := deepLinkFrom(args)
		ui(func() {
			if link != "" {
				app.handleLink(link)
			} else {
				app.showMain()
			}
		})
		return 1
	case wmQueryEndSession:
		return 1
	case wmEndSession:
		if wp != 0 && app != nil {
			if window := app.primary(); window != nil {
				window.savePlacement()
			}
			app.config.save()
		}
		return 0
	}
	if app != nil && app.tray != nil && msg == app.tray.taskbarCreated {
		app.tray.add()
		return 0
	}
	return defProc(hwnd, msg, wp, lp)
}
