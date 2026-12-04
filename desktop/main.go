//go:build windows

// Command ServerPanel is the Windows desktop client of the panel. It is a program
// in its own right: the interface (navigation, tabs, layout, sign-in) is built in
// and runs from a local gateway, which keeps the login encrypted and carries the
// API and terminal channels to the panel server. Around that sit the native
// window, tray, notifications and self-update.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// Version is replaced by the release build: the internal number updates compare.
var Version = "2.0.0"

// ProductVersion is the public version shown to people (the repository's
// VERSION, "1.0.0"); the internal Version stays in About (plan C12).
var ProductVersion = ""

// displayVersion is what windows and menus show.
func displayVersion() string {
	if ProductVersion != "" {
		return ProductVersion
	}
	return Version
}

const (
	windowClass = "ServerPanelWindow"
	agentClass  = "ServerPanelAgent"
	mutexName   = "Local\\ServerPanelDesktop"
	// Official Microsoft Evergreen WebView2 Bootstrapper: auto-detects x64/ARM64/x86.
	webview2BootstrapperURL = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"
)

// agentTitle names the hidden window a second launch hands its link to. A
// test copy (--data-dir) adds its own suffix, so its links and quit requests
// reach it and never the installed client (found preparing the client smoke
// test, r392).
var agentTitle = "Server Panel Agent"

// App owns everything that outlives one window. All of its fields are touched
// on the UI thread only; other goroutines go through ui().
type App struct {
	config           *Config
	windows          map[uintptr]*Window
	order            []*Window
	gateways         map[string]*Gateway
	failingOver      map[string]bool
	lastFailover     map[string]time.Time
	lastDiagnostics  string
	// gatewayCause is set once the self-check has been shown for a local
	// gateway that would not start, so a window that retries is not asked again.
	gatewayCause bool
	home             *Gateway
	agent            uintptr
	tray             *Tray
	icon             uintptr
	bgBrush          uintptr
	debugPort        int
	afterExit        func()
	mutex            windows.Handle
	updater          *Updater
	quitting         bool
	detachedRestored bool
	hotkeyFailed     []string
	paletteBack      *paletteReturn
	downloads        map[string]*download
	finished         map[string]string
	retryable        map[string]*download // failed downloads, by id, that can be tried again
	cardWindow       *Card
	edits            map[string]*localEdit
	detachPending    map[string]*Window
	locked           bool
}

var (
	app       *App
	uiMu      sync.Mutex
	uiQueue   []func()
	logger    *log.Logger
	wndProcCB = syscall.NewCallback(windowProc)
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
	quiet := flag.Bool("quiet", false, "install without asking; with --uninstall: ask nothing and keep the settings and the lab")
	installOnly := flag.Bool("install", false, "install for this user and leave without starting (exit code 0 when it worked)")
	installDirFlag := flag.String("dir", "", "with --install: target installation folder")
	autostart := flag.Bool("autostart", false, "with --install: start in the tray when Windows starts")
	removeLab := flag.Bool("remove-lab-data", false, "with --uninstall --quiet: also delete the lab virtual machines and images")
	debugPort := flag.Int("debug-port", 0, "expose the WebViews on this DevTools port")
	selfCheck := flag.Bool("self-check", false, "check what the client needs to start, save a diagnostics file to the desktop and leave (exit code 1 when something is wrong; with --quiet: show nothing)")
	flag.Parse()
	dataDirVal = *dataFlag
	if dataDirVal != "" {
		// Absolute, so disks that name their base image by path still find
		// it: qemu reads a relative backing path from the disk's own folder.
		if folder, err := filepath.Abs(dataDirVal); err == nil {
			dataDirVal = folder
		}
	}
	debugPortVal = *debugPort

	procSetProcessDpiContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	procCoInitializeEx.Call(0, 2)              // COINIT_APARTMENTTHREADED

	openLogs()
	if *selfCheck {
		os.Exit(runSelfCheck(loadConfig().Lang, *quiet))
	}
	cleanupAfterUpdate()
	if *uninstall {
		runUninstall(*quiet, *removeLab)
		return
	}
	if dir := strings.TrimSpace(*installDirFlag); dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			customInstallDir = filepath.Clean(abs)
		}
	}
	if *installOnly {
		os.Exit(runInstallOnly(*quiet, *autostart))
	}

	// A second launch hands its link to the running client and leaves.
	// A client with its own data folder (a test copy) is its own instance and
	// never hands over to, or blocks, the installed one.
	instance := mutexName
	if dataDirVal != "" {
		folder, _ := filepath.Abs(dataDirVal)
		sum := sha256.Sum256([]byte(strings.ToLower(folder)))
		instance += "-" + hex.EncodeToString(sum[:6])
		agentTitle += " " + hex.EncodeToString(sum[:6])
	}
	mutex, err := windows.CreateMutex(nil, false, utf16p(instance))
	if err == windows.ERROR_ALREADY_EXISTS {
		forwardToRunning(flag.Args())
		return
	}

	if !*portable && installIfNeeded(flag.Args(), mutex, *quiet) {
		return
	}

	config := loadConfig()
	if !validProxySetting(config.Proxy) {
		config.Proxy = ""
	}
	setProxySetting(config.Proxy)
	if version, _ := webviewloader.GetAvailableCoreWebView2BrowserVersionString(""); version == "" {
		// This run only asks and leaves. Let go of the single-instance lock
		// first: with the question still open, a start after installing
		// WebView2 would otherwise find the lock, see no running client and
		// quit without a word, which looks like "still won't open".
		logf("WebView2 runtime not found (mismatched arch: %v)", webviewloader.HasMismatchedArchWebView2())
		_ = windows.CloseHandle(mutex)
		exeDir := ""
		if cur, err := os.Executable(); err == nil {
			exeDir = filepath.Dir(cur)
		}
		if bundled := findBundledWebView2Installer(exeDir); bundled != "" {
			if messageBox(0, text(config.Lang,
				"运行面板需要 64 位 Microsoft Edge WebView2 运行时。已在程序目录检测到离线安装包，是否立即安装？",
				"64-bit Microsoft Edge WebView2 Runtime is required. An offline installer was found beside the program — run it now?"), "Server Panel", mbYesNo|mbIconInfo) == idYes {
				_ = exec.Command(bundled).Start()
			}
			return
		}
		prompt := text(config.Lang,
			"运行面板需要 64 位 Microsoft Edge WebView2 运行时，这台电脑尚未安装兼容版本。\n\n点击「是」将直接下载微软官方在线安装程序（自动匹配当前系统架构，安装完成后重新打开本程序即可）。",
			"64-bit Microsoft Edge WebView2 Runtime is required to run Server Panel and no compatible version was found.\n\nClick Yes to download the official Microsoft Evergreen Bootstrapper (auto-matches your system architecture), then reopen Server Panel.")
		if webviewloader.HasMismatchedArchWebView2() {
			prompt = text(config.Lang,
				"检测到这台电脑仅安装了与 64 位客户端不兼容的 WebView2（例如 32 位 x86 版本）。\n\n点击「是」将直接下载微软官方在线安装程序（自动安装兼容的 64 位 WebView2），安装完成后重新打开本程序即可。",
				"The WebView2 Runtime installed on this PC does not match the 64-bit client architecture (e.g. 32-bit x86 only).\n\nClick Yes to download the official Microsoft Evergreen Bootstrapper (installs compatible 64-bit WebView2), then reopen Server Panel.")
		}
		if messageBox(0, prompt, "Server Panel", mbYesNo|mbIconInfo) == idYes {
			shellOpen(webview2BootstrapperURL)
		}
		return
	}

	app = &App{config: config, windows: map[uintptr]*Window{}, gateways: map[string]*Gateway{}, failingOver: map[string]bool{}, lastFailover: map[string]time.Time{}, downloads: map[string]*download{}, retryable: map[string]*download{}, finished: map[string]string{}, debugPort: *debugPort, mutex: mutex}
	setGrantedRoots(config.LocalRoots)
	setAIRoots(config.AIRoots)
	setAIShell(config.AIShell)
	downloadLimit.set(int64(config.DownloadRateKB) * 1024)
	app.run(*background, flag.Args())
}

// logSizeLimit is where a log moves aside, so years of use keep two small files.
const logSizeLimit = 4 << 20

// openLogs starts this run's log and sends a crash's stack trace to crash.log.
// Without a console a crash would otherwise leave nothing behind.
func openLogs() {
	if err := os.MkdirAll(dataDir(), 0o700); err != nil {
		return
	}
	path := filepath.Join(dataDir(), "desktop.log")
	rotateLog(path, logSizeLimit)
	if file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		logger = log.New(file, "", log.LstdFlags)
		// The WebView2 library logs through the standard logger; without this
		// its reasons for a failed view went nowhere.
		log.SetOutput(file)
		logf("start %s", Version)
	}
	crash := filepath.Join(dataDir(), "crash.log")
	rotateLog(crash, logSizeLimit)
	if file, err := os.OpenFile(crash, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		if err := debug.SetCrashOutput(file, debug.CrashOptions{}); err != nil {
			logf("crash log: %v", err)
		}
		file.Close()
	}
}

func rotateLog(path string, limit int64) {
	if info, err := os.Stat(path); err == nil && info.Size() > limit {
		_ = os.Rename(path, path+".1")
	}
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
	registerClass(agentClass, 0, agtProcCB, a.icon, 0)
	a.agent = createWindow(0, agentClass, agentTitle, 0, 0, 0, 0, 0, 0)
	a.applyHotkeys()
	a.tray = newTray(a.agent, a.icon)
	a.updater = newUpdater()

	a.openWindow(a.config.currentPanel(), "", "main", !background)
	if !background {
		a.restoreDetached()
	}
	if link := deepLinkFrom(args); link != "" {
		ui(func() { a.handleLink(link) })
	}
	a.locked = a.config.Lock.Locked
	appLocked.Store(a.locked)
	a.updater.start()
	a.noticeLastCrash()
	a.startForwards()
	a.watchNetwork()
	warmFileDialog()
	theLab().notify = func(titleZh, bodyZh, titleEn, bodyEn, severity string) {
		ui(func() {
			title, body := a.t(titleZh, titleEn), a.t(bodyZh, bodyEn)
			if w := a.primary(); w != nil {
				a.notify(w, title, body, severity, "/vmlab", "vmlab-pressure")
				return
			}
			a.tray.balloon(title, body, niifWarning)
		})
	}
	theLab().autostart = func(on bool) error {
		if err := setAutostart(on); err != nil {
			return err
		}
		ui(func() {
			a.config.Autostart = on
			a.config.save()
		})
		return nil
	}
	labConsent = a.consentWait
	labGranted = a.granted
	go theLab().watch()
	panelGateways := func() []*Gateway {
		found := make(chan []*Gateway, 1)
		ui(func() {
			list := []*Gateway{}
			for index := range a.config.Panels {
				if gateway, err := a.gatewayFor(&a.config.Panels[index]); err == nil {
					list = append(list, gateway)
				}
			}
			found <- list
		})
		select {
		case list := <-found:
			return list
		case <-time.After(10 * time.Second):
			return nil
		}
	}
	go theLab().reportLoop(panelGateways)
	thePanelCopies.pick = a.pickCopyFolder
	thePanelCopies.drill = theLab().drillCopy
	go thePanelCopies.loop(panelGateways)
	go a.watchPanels(panelGateways)
	a.watchAway()
	a.scheduleJumpList()
	go cleanEdits()
	if a.config.RolledBack != "" {
		a.tray.balloon("Server Panel", fmt.Sprintf(a.t("新版本 %s 没能正常启动，已自动退回 %s。", "The new version %s did not start properly, so the client went back to %s."), a.config.RolledBack, Version), niifWarning)
		a.config.RolledBack = ""
		a.config.save()
	}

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
	if a.afterExit != nil {
		a.afterExit()
	}
	logf("exit")
}

// openWindow makes a top-level window showing one panel. path may be empty.
func (a *App) openWindow(panel *Panel, path, id string, show bool) *Window {
	window := newWindow(a, panel, path, id, show)
	a.windows[window.hwnd] = window
	a.order = append(a.order, window)
	// While it was being created the window was nobody's, and got the full
	// window's minimum size; the mini monitor is smaller than that.
	if window.small() {
		b := window.wanted
		procSetWindowPos.Call(window.hwnd, 0, uintptr(b[0]), uintptr(b[1]), uintptr(b[2]), uintptr(b[3]), swpNoZOrder|swpNoActivate)
	}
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

// reporter says whether w speaks for its panel. Every window watches the same
// alerts, and one event must not raise one notification per window.
func (a *App) reporter(w *Window) bool {
	for _, window := range a.fullWindows() {
		if window.panel != nil && w.panel != nil && window.panel.ID == w.panel.ID {
			return window == w
		}
	}
	return true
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
	a.restoreDetached()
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
	if count := len(a.downloads); count > 0 {
		text := fmt.Sprintf(a.t("还有 %d 个下载没有完成，退出会取消它们。仍要退出吗？", "%d downloads are still running and quitting cancels them. Quit anyway?"), count)
		if messageBox(0, text, "Server Panel", mbYesNo|mbIconWarn) != idYes {
			return
		}
		for _, d := range a.downloads {
			d.start = nil
			if d.cancel != nil {
				d.cancel()
			}
		}
		// The cancelled downloads remove their partial files; give them a moment.
		for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			remaining := false
			for _, d := range a.downloads {
				if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(d.dest), ".panel-download-*.part")); len(matches) > 0 {
					remaining = true
				}
			}
			if !remaining {
				break
			}
		}
	}
	logf("quit: %d windows", len(a.order))
	a.quitting = true
	// Whatever was still answering was still true just now.
	for _, report := range a.tray.reports {
		if panel := a.config.panel(report.panel); panel != nil && report.answering() {
			panel.LastSeen = time.Now().Unix()
		}
	}
	if window := a.primary(); window != nil {
		window.savePlacement()
	}
	a.config.save()
	for _, window := range append([]*Window(nil), a.order...) {
		procDestroyWindow.Call(window.hwnd)
	}
	procPostQuitMessage.Call(0)
}

// relaunchCommand starts the program at exe the way this process was started.
func relaunchCommand(exe string) *exec.Cmd {
	args := []string{}
	if dataDirVal != "" {
		args = append(args, "--data-dir="+dataDirVal)
	}
	if debugPortVal > 0 {
		args = append(args, fmt.Sprintf("--debug-port=%d", debugPortVal))
	}
	return exec.Command(exe, append(args, "--portable")...)
}

// relaunch restarts the process, to run a freshly installed update. The new
// process starts once this one has let go of its windows, shortcut keys and
// gateway ports: the page's preferences are stored per port, so a taken port would
// lose them. after, if any, then gets the new process, or nil if it couldn't start.
func (a *App) relaunch(after func(*exec.Cmd)) {
	logf("relaunch")
	a.quitting = true
	if window := a.primary(); window != nil {
		window.savePlacement()
	}
	a.config.save()
	a.afterExit = func() {
		a.unregisterHotkeys()
		for id := range a.gateways {
			a.dropGateway(id)
		}
		windows.CloseHandle(a.mutex)
		// After an update os.Executable may name the old file: start the path it
		// had, which now holds the new version.
		exe, _ := os.Executable()
		command := relaunchCommand(strings.TrimSuffix(strings.TrimSuffix(exe, ".old"), ".bad"))
		if err := command.Start(); err != nil {
			logf("relaunch: %v", err)
			command = nil
		}
		if after != nil {
			after(command)
		}
	}
	for _, window := range append([]*Window(nil), a.order...) {
		procDestroyWindow.Call(window.hwnd)
	}
	procPostQuitMessage.Call(0)
}

func (a *App) broadcastState() {
	for _, window := range a.order {
		window.pushState()
	}
}

// gatewayFor returns the panel's running gateway, starting it on the port this
// panel used before: the page's preferences are stored per port.
func (a *App) gatewayFor(panel *Panel) (*Gateway, error) {
	if gateway := a.gateways[panel.ID]; gateway != nil {
		return gateway, nil
	}
	gateway, err := startGateway(panel, panel.Port)
	if err != nil {
		return nil, err
	}
	id := panel.ID
	gateway.onDown = func() { ui(func() { a.failOver(id) }) }
	gateway.onBack = func() { a.updater.checkSoon() }
	gateway.allow = func(capability, detail string) bool { return a.consentWait(id, capability, detail) }
	gateway.quiet = func(capability string) time.Duration { return refusedLately(id, capability) }
	gateway.diagnostics = func() (string, map[string]string) {
		collector := make(chan func() (string, map[string]string), 1)
		ui(func() { collector <- a.diagnosticsCollector() })
		return (<-collector)()
	}
	a.gateways[panel.ID] = gateway
	gateway.execStop = make(chan struct{})
	gateway.startClientExec(gateway.execStop)
	if panel.Port != gateway.port {
		panel.Port = gateway.port
		a.config.save()
	}
	return gateway, nil
}

func (a *App) homeGateway() (*Gateway, error) {
	if a.home != nil {
		return a.home, nil
	}
	gateway, err := startGateway(nil, a.config.HomePort)
	if err != nil {
		return nil, err
	}
	a.home = gateway
	if a.config.HomePort != gateway.port {
		a.config.HomePort = gateway.port
		a.config.save()
	}
	return gateway, nil
}

func (a *App) dropGateway(id string) {
	if gateway := a.gateways[id]; gateway != nil {
		gateway.close()
		delete(a.gateways, id)
	}
}

func afterFunc1500(fn func()) {
	time.AfterFunc(1500*time.Millisecond, func() { ui(fn) })
}

// handleLink opens a serverpanel://open?panel=<origin>&path=/hosts/x link. The
// origin must already be configured: a link can never add a server.
func (a *App) handleLink(link string) {
	if a.handleAction(link) {
		return
	}
	origin, path, ok := parseDeepLink(link)
	if !ok {
		a.showMain()
		return
	}
	var panel *Panel
	for index := range a.config.Panels {
		if origin == "" || a.config.Panels[index].hasAddress(origin) {
			panel = &a.config.Panels[index]
			break
		}
	}
	if panel == nil {
		a.showMain()
		return
	}
	window := a.focused()
	if window == nil || window.small() || window.panel == nil || window.panel.ID != panel.ID {
		window = nil
		for _, candidate := range a.fullWindows() {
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

// A page that moved to its own window names it, so it can leave a note for it.
var detachedID = regexp.MustCompile(`^d[0-9a-z]{1,32}$`)

// A second panel's window has a name too, and returns after a restart like the others.
var keptWindowID = regexp.MustCompile(`^([dp][0-9a-z]{1,32}|m[0-9]{1,32})$`)

const detachedLimit = 8

func (a *App) detachedEntry(id string) *DetachedWindow {
	for index := range a.config.Detached {
		if a.config.Detached[index].ID == id {
			return &a.config.Detached[index]
		}
	}
	return nil
}

// openDetached moves a page into a window of its own.
func (a *App) openDetached(panel *Panel, path, id string) bool {
	if panel == nil || len(a.config.Detached)+len(a.detachPending) >= detachedLimit || a.detachedEntry(id) != nil {
		logf("detached window refused: %d open", len(a.config.Detached))
		return false
	}
	a.config.Detached = append(a.config.Detached, DetachedWindow{ID: id, Panel: panel.ID, Path: path})
	a.config.save()
	window := a.openWindow(panel, path, id, true)
	// A window whose view could not be created is already gone, and with it
	// its entry, so it is not brought back at the next start either.
	return a.windows[window.hwnd] == window
}

// Reserve capacity before the source terminal hands off any shells. All access
// is on the UI thread, including expiration. A refused request leaves it intact.
func (a *App) prepareDetach(w *Window, id string) bool {
	if w.panel == nil || !detachedID.MatchString(id) || a.detachedEntry(id) != nil || a.detachPending[id] != nil || len(a.config.Detached)+len(a.detachPending) >= detachedLimit {
		return false
	}
	if a.detachPending == nil {
		a.detachPending = map[string]*Window{}
	}
	a.detachPending[id] = w
	time.AfterFunc(15*time.Second, func() {
		ui(func() {
			if a.detachPending[id] == w {
				delete(a.detachPending, id)
			}
		})
	})
	return true
}

// panelHome is the panel's full window: where its moved-out pages go back to.
func (a *App) panelHome(id string) *Window {
	for _, window := range a.order {
		if window.panelID == id && !window.detached() && !window.small() {
			return window
		}
	}
	return nil
}

// showPanel brings up the panel's window, opening one beside the others if it
// has none. An empty id means whichever panel the client is on.
func (a *App) showPanel(id string) *Window {
	a.restoreDetached()
	panel := a.config.panel(id)
	if panel == nil {
		a.showMain()
		return a.primary()
	}
	if window := a.panelHome(id); window != nil {
		window.bringToFront()
		return window
	}
	windowID := "p" + strconv.FormatInt(time.Now().UnixMilli(), 36)
	if len(a.config.Detached)+len(a.detachPending) < detachedLimit {
		a.config.Detached = append(a.config.Detached, DetachedWindow{ID: windowID, Panel: panel.ID, Path: "/"})
		a.config.save()
	} else {
		windowID = newWindowID()
	}
	return a.openWindow(panel, "/", windowID, true)
}

// syncTrayPanels keeps the tray to the panels that have a window.
func (a *App) syncTrayPanels() {
	open := map[string]bool{}
	for _, window := range a.order {
		open[window.panelID] = true
	}
	a.tray.keepPanels(open)
}

func (a *App) forgetDetached(id string) {
	for index := range a.config.Detached {
		if a.config.Detached[index].ID == id {
			a.config.Detached = append(a.config.Detached[:index], a.config.Detached[index+1:]...)
			a.config.save()
			if main := a.primary(); main != nil && main.ready {
				ui(func() { main.emit(map[string]any{"t": "windowGone", "id": id}) })
			}
			return
		}
	}
}

// restoreDetached brings back the windows that were open at the last exit, once.
func (a *App) restoreDetached() {
	if a.detachedRestored {
		return
	}
	a.detachedRestored = true
	for _, entry := range append([]DetachedWindow(nil), a.config.Detached...) {
		var panel *Panel
		for index := range a.config.Panels {
			if a.config.Panels[index].ID == entry.Panel {
				panel = &a.config.Panels[index]
			}
		}
		if panel == nil || !validPanelPath(entry.Path) || !keptWindowID.MatchString(entry.ID) {
			a.forgetDetached(entry.ID)
			continue
		}
		a.openWindow(panel, entry.Path, entry.ID, true)
	}
}

// quitIfOnlyHiddenMainLeft: closing the last visible window means the user is
// done, though main was only hidden, so the close action decides from here.
func (a *App) quitIfOnlyHiddenMainLeft() {
	if len(a.order) != 1 || a.order[0].id != "main" || isVisible(a.order[0].hwnd) {
		return
	}
	main := a.order[0]
	switch a.config.CloseAction {
	case "quit":
		ui(a.quit)
	case "tray":
	default:
		// Nobody has said yet whether closing should keep it in the tray.
		if main.ready {
			ui(func() {
				main.bringToFront()
				main.emit(map[string]any{"t": "closeAsk"})
			})
		}
	}
}

func forwardToRunning(args []string) {
	target := runningClient(5 * time.Second)
	if target == 0 {
		// Another copy holds the lock but has no window to hand over to: it
		// is still starting, stuck, or was left without a page view. Say so
		// instead of leaving the user clicking an icon that does nothing.
		logf("another client holds the single-instance lock but has no window")
		config := loadConfig()
		messageBox(0, text(config.Lang,
			"Server Panel 已经有一个进程在运行，但它没有窗口可以显示（可能还在启动、卡住了，或 WebView2 刚安装或修复过）。\n\n请在任务管理器中结束所有 Server Panel 进程后重新打开。仍然打不开时，请把下面目录里的 desktop.log 和 crash.log 发给管理员：\n"+dataDir(),
			"Server Panel is already running but has no window to show (it may still be starting, be stuck, or WebView2 was just installed or repaired).\n\nEnd every Server Panel process in Task Manager and open it again. If it still won't open, send desktop.log and crash.log from this folder to your administrator:\n"+dataDir()),
			"Server Panel", mbIconWarn)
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

// runningClient finds the running client's message window, waiting up to
// wait for one that is still starting.
func runningClient(wait time.Duration) uintptr {
	deadline := time.Now().Add(wait)
	for {
		if target, _, _ := procFindWindowW.Call(up(agentClass), up(agentTitle)); target != 0 || time.Now().After(deadline) {
			return target
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// closeRunning asks a running client to quit and waits for it to be gone.
func closeRunning() {
	target, _, _ := procFindWindowW.Call(up(agentClass), up(agentTitle))
	if target == 0 {
		return
	}
	data := copyDataStruct{Data: copyDataQuit}
	procSendMessageW.Call(target, wmCopyData, 0, uintptr(unsafe.Pointer(&data)))
	for range 50 {
		if alive, _, _ := procFindWindowW.Call(up(agentClass), up(agentTitle)); alive == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	logf("uninstall: the running client did not close")
}

func agentProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case wmPowerBroadcast:
		// Connections did not survive the sleep: check them now, not at the next poll.
		if (wp == pbtResumeSuspend || wp == pbtResumeAutomatic) && app != nil {
			app.reconnectAll("resumed from sleep")
		}
		return 1
	case wmUITask:
		drainUI()
		return 0
	case wmHotkey:
		if app != nil {
			if wp == hotkeyPaletteID {
				app.quickPalette()
			} else if wp == hotkeyDropID {
				app.dropTerminal()
			} else if wp == hotkeyAIID {
				app.openQuickAsk()
			} else {
				app.toggleMain()
			}
		}
		return 0
	case wmTray:
		if app != nil {
			app.tray.onEvent(uint32(lp))
		}
		return 0
	case wmCopyData:
		if lp == 0 {
			return 0
		}
		data := (*copyDataStruct)(unsafe.Pointer(lp))
		if data == nil {
			return 0
		}
		if data.Data == copyDataQuit && app != nil {
			ui(app.quit)
			return 1
		}
		if data.Data != 1 || data.Size > 64*1024 || (data.Size > 0 && data.Ptr == 0) || app == nil {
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
	case wmWTSSessionChange:
		if app != nil {
			app.onSessionChange(wp)
		}
		return 0
	case wmQueryEndSession:
		theLab().windowsEnding(hwnd)
		return 1
	case wmEndSession:
		if wp != 0 && app != nil {
			logf("windows is ending the session")
			if window := app.primary(); window != nil {
				window.savePlacement()
			}
			app.config.save()
			// Last: it may wait for machines to shut down.
			theLab().shutDownForWindows(hwnd, 25*time.Second)
		} else if wp == 0 {
			// The shutdown was cancelled.
			theLab().windowsStayed(hwnd)
		}
		return 0
	}
	if app != nil && app.tray != nil && msg == app.tray.taskbarCreated {
		app.tray.add()
		return 0
	}
	return defProc(hwnd, msg, wp, lp)
}
