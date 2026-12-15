//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/webviewloader"
)

type installWizardAction int

const (
	wizardCancel installWizardAction = iota
	wizardRunOnce
	wizardInstalledLaunch
	wizardInstalledExit
)

type installWizardResult struct {
	action installWizardAction
	opts   installOptions
}

const (
	wizardClassName = "ServerPanelSetupWizard"

	// Control IDs
	idWizTitle      = 1001
	idWizSubtitle   = 1002
	idWizBody       = 1003
	idWizWebView    = 1004
	idWizDirLabel   = 1005
	idWizDirEdit    = 1006
	idWizBrowse     = 1007
	idWizDataLabel  = 1015
	idWizDataEdit   = 1016
	idWizDataBrowse = 1017
	idWizProgress   = 1018
	idWizChkDesk    = 1008
	idWizChkStart   = 1009
	idWizChkAuto    = 1010
	idWizChkLaunch  = 1011
	idWizBtnLeft    = 1012 // Run once (step 0) / Back (step 1)
	idWizBtnNext    = 1013 // Next (step 0) / Install (step 1) / Finish (step 2)
	idWizBtnCancel  = 1014

	pbmSetRange32 = 0x0406
	pbmSetPos     = 0x0402

	// Win32 control & message constants
	wmCommand       = 0x0111
	wmSetFont       = 0x0030
	wmCtlColorStat  = 0x0138
	wsChild         = 0x40000000
	wsTabStop       = 0x00010000
	wsBorder        = 0x00800000
	wsExClientEdge  = 0x00000200
	bsPushButton    = 0x00000000
	bsDefPushButton = 0x00000001
	bsAutoCheckBox  = 0x00000003
	esAutoHScroll   = 0x00000080
	bmGetCheck      = 0x00F0
	bmSetCheck      = 0x00F1
	bstChecked      = 1
	fwNormal        = 400
	fwSemiBold      = 600
	defaultCharset  = 1
	colorBtnFace    = 15
	colorWindow     = 5
	bnClicked       = 0
)

var (
	procCreateFontW       = gdi32.NewProc("CreateFontW")
	procGetWindowTextW    = user32.NewProc("GetWindowTextW")
	procGetWindowTextLenW = user32.NewProc("GetWindowTextLengthW")
	procGetSysColorBrush  = user32.NewProc("GetSysColorBrush")
	procSetBkMode         = gdi32.NewProc("SetBkMode")
	procSetTextColor      = gdi32.NewProc("SetTextColor")
)

type setupWizard struct {
	hwnd        uintptr
	lang        string
	currentExe  string
	step        int // 0=welcome, 1=options, 2=finish
	result      installWizardResult
	fontTitle   uintptr
	fontBody    uintptr
	whiteBrush  uintptr
	headerBrush uintptr

	hTitle      uintptr
	hSubtitle   uintptr
	hBody       uintptr
	hWebView    uintptr
	hDirLabel   uintptr
	hDirEdit    uintptr
	hBrowse     uintptr
	hDataLabel  uintptr
	hDataEdit   uintptr
	hDataBrowse uintptr
	hProgress   uintptr
	hChkDesk    uintptr
	hChkStart   uintptr
	hChkAuto    uintptr
	hChkLaunch  uintptr
	hBtnLeft    uintptr
	hBtnNext    uintptr
	hBtnCancel  uintptr
}

var activeWizard *setupWizard

func runInstallWizard(currentExe, lang string) installWizardResult {
	w := &setupWizard{
		lang:       lang,
		currentExe: currentExe,
		result: installWizardResult{
			action: wizardCancel,
			opts: installOptions{
				Dir:               installDir(),
				DataDir:           dataDir(),
				DesktopShortcut:   true,
				StartMenuShortcut: true,
				Autostart:         false,
			},
		},
	}
	activeWizard = w
	defer func() { activeWizard = nil }()

	icon := loadAppIcon()
	cb := syscall.NewCallback(wizardWndProc)
	registerClass(wizardClassName, 0, cb, icon, colorBtnFace+1)

	dpi := systemDPI()
	scale := func(dip int32) int32 { return dip * dpi / 96 }
	winW, winH := scale(540), scale(440)

	// Center on primary work area
	var cursor point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	monitor, _, _ := procMonitorFromPoint.Call(uintptr(uint32(cursor.X))|uintptr(uint32(cursor.Y))<<32, monitorNearest)
	info := monitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	x := info.Work.Left + (info.Work.w()-winW)/2
	y := info.Work.Top + (info.Work.h()-winH)/2

	style := uint32(wsCaption | wsSysMenu | wsMinimizeBox)
	title := text(lang, "Server Panel 安装向导", "Server Panel Setup")
	w.hwnd = createWindow(0, wizardClassName, title, style, x, y, winW, winH, 0)
	if w.hwnd == 0 {
		return installWizardResult{action: wizardRunOnce}
	}

	w.fontTitle = createUIFont(scale(19), fwSemiBold)
	w.fontBody = createUIFont(scale(14), fwNormal)
	w.whiteBrush, _, _ = procCreateSolidBrush.Call(colorRef(255, 255, 255))
	w.headerBrush = w.whiteBrush
	defer func() {
		if w.fontTitle != 0 {
			procDeleteObject.Call(w.fontTitle)
		}
		if w.fontBody != 0 {
			procDeleteObject.Call(w.fontBody)
		}
		if w.whiteBrush != 0 {
			procDeleteObject.Call(w.whiteBrush)
		}
	}()

	w.buildControls(scale)
	w.showStep(0)

	procShowWindow.Call(w.hwnd, swShowNormal)
	procSetForegroundWindow.Call(w.hwnd)

	var msg winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	return w.result
}

func systemDPI() int32 {
	dc, _, _ := procGetDC.Call(0)
	if dc == 0 {
		return 96
	}
	defer procReleaseDC.Call(0, dc)
	dpi, _, _ := gdi32.NewProc("GetDeviceCaps").Call(dc, 88) // LOGPIXELSX
	if dpi < 96 || dpi > 384 {
		return 96
	}
	return int32(dpi)
}

func createUIFont(height int32, weight int32) uintptr {
	h, _, _ := procCreateFontW.Call(
		uintptr(-height), 0, 0, 0, uintptr(weight),
		0, 0, 0, defaultCharset, 0, 0, 5, 0, up("Microsoft YaHei UI"),
	)
	return h
}

func (w *setupWizard) t(zh, en string) string { return text(w.lang, zh, en) }

func (w *setupWizard) ctrl(class, label string, exStyle, style uintptr, x, y, width, height int32, id uintptr, font uintptr) uintptr {
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	h, _, _ := procCreateWindowExW.Call(
		exStyle, up(class), up(label), wsChild|style,
		uintptr(x), uintptr(y), uintptr(width), uintptr(height),
		w.hwnd, id, hInstance, 0,
	)
	if h != 0 && font != 0 {
		procSendMessageW.Call(h, wmSetFont, font, 1)
	}
	return h
}

func (w *setupWizard) buildControls(s func(int32) int32) {
	w.hTitle = w.ctrl("STATIC", "", 0, wsVisible, s(24), s(16), s(480), s(28), idWizTitle, w.fontTitle)
	w.hSubtitle = w.ctrl("STATIC", "", 0, wsVisible, s(24), s(46), s(480), s(22), idWizSubtitle, w.fontBody)

	// Step 0 & Step 2 text
	w.hBody = w.ctrl("STATIC", "", 0, wsVisible, s(24), s(90), s(480), s(120), idWizBody, w.fontBody)
	w.hWebView = w.ctrl("STATIC", "", 0, wsVisible, s(24), s(222), s(480), s(44), idWizWebView, w.fontBody)

	// Step 1 controls: custom install dir + custom data dir + options + progress bar
	w.hDirLabel = w.ctrl("STATIC", w.t("程序安装目录（可自定义任意盘符路径）：", "Program install folder (choose any path):"), 0, 0, s(24), s(84), s(480), s(20), idWizDirLabel, w.fontBody)
	w.hDirEdit = w.ctrl("EDIT", w.result.opts.Dir, wsExClientEdge, wsTabStop|wsBorder|esAutoHScroll, s(24), s(106), s(386), s(26), idWizDirEdit, w.fontBody)
	w.hBrowse = w.ctrl("BUTTON", w.t("浏览…", "Browse..."), 0, wsTabStop|bsPushButton, s(418), s(105), s(86), s(28), idWizBrowse, w.fontBody)

	w.hDataLabel = w.ctrl("STATIC", w.t("数据目录（配置、WebView 缓存与本地虚拟机）：", "Data folder (settings, WebView cache & local VMs):"), 0, 0, s(24), s(142), s(480), s(20), idWizDataLabel, w.fontBody)
	w.hDataEdit = w.ctrl("EDIT", w.result.opts.DataDir, wsExClientEdge, wsTabStop|wsBorder|esAutoHScroll, s(24), s(164), s(386), s(26), idWizDataEdit, w.fontBody)
	w.hDataBrowse = w.ctrl("BUTTON", w.t("浏览…", "Browse..."), 0, wsTabStop|bsPushButton, s(418), s(163), s(86), s(28), idWizDataBrowse, w.fontBody)

	w.hChkDesk = w.ctrl("BUTTON", w.t("创建桌面快捷方式", "Create Desktop shortcut"), 0, wsTabStop|bsAutoCheckBox, s(24), s(204), s(460), s(22), idWizChkDesk, w.fontBody)
	w.hChkStart = w.ctrl("BUTTON", w.t("创建开始菜单快捷方式", "Create Start Menu shortcut"), 0, wsTabStop|bsAutoCheckBox, s(24), s(230), s(460), s(22), idWizChkStart, w.fontBody)
	w.hChkAuto = w.ctrl("BUTTON", w.t("开机自动启动（最小化到系统托盘）", "Start automatically when Windows signs in (tray)"), 0, wsTabStop|bsAutoCheckBox, s(24), s(256), s(460), s(22), idWizChkAuto, w.fontBody)

	w.hProgress = w.ctrl("msctls_progress32", "", 0, 0, s(24), s(296), s(480), s(18), idWizProgress, 0)
	if w.hProgress != 0 {
		procSendMessageW.Call(w.hProgress, pbmSetRange32, 0, 100)
	}

	// Step 2 checkbox
	w.hChkLaunch = w.ctrl("BUTTON", w.t("立即启动 Server Panel", "Launch Server Panel now"), 0, wsTabStop|bsAutoCheckBox, s(24), s(234), s(460), s(24), idWizChkLaunch, w.fontBody)

	procSendMessageW.Call(w.hChkDesk, bmSetCheck, bstChecked, 0)
	procSendMessageW.Call(w.hChkStart, bmSetCheck, bstChecked, 0)
	procSendMessageW.Call(w.hChkLaunch, bmSetCheck, bstChecked, 0)

	// Bottom buttons
	w.hBtnLeft = w.ctrl("BUTTON", "", 0, wsVisible|wsTabStop|bsPushButton, s(24), s(350), s(126), s(32), idWizBtnLeft, w.fontBody)
	w.hBtnNext = w.ctrl("BUTTON", "", 0, wsVisible|wsTabStop|bsDefPushButton, s(304), s(350), s(96), s(32), idWizBtnNext, w.fontBody)
	w.hBtnCancel = w.ctrl("BUTTON", w.t("取消", "Cancel"), 0, wsVisible|wsTabStop|bsPushButton, s(408), s(350), s(96), s(32), idWizBtnCancel, w.fontBody)
}

func showCtrl(h uintptr, visible bool) {
	if h == 0 {
		return
	}
	if visible {
		procShowWindow.Call(h, swShow)
	} else {
		procShowWindow.Call(h, swHide)
	}
}

func setCtrlText(h uintptr, s string) {
	if h != 0 {
		procSetWindowTextW.Call(h, up(s))
	}
}

func getCtrlText(h uintptr) string {
	n, _, _ := procGetWindowTextLenW.Call(h)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func isChecked(h uintptr) bool {
	r, _, _ := procSendMessageW.Call(h, bmGetCheck, 0, 0)
	return r == bstChecked
}

func (w *setupWizard) webViewStatusLine() string {
	if ver, _ := webviewloader.GetAvailableCoreWebView2BrowserVersionString(""); ver != "" {
		return w.t(
			fmt.Sprintf("运行环境检测：Microsoft Edge WebView2 已就绪（v%s）", ver),
			fmt.Sprintf("Runtime check: Microsoft Edge WebView2 is ready (v%s)", ver),
		)
	}
	if webviewloader.HasMismatchedArchWebView2() {
		return w.t(
			"运行环境检测：检测到不兼容的 32 位 WebView2，安装完成后将引导下载官方 64 位版本。",
			"Runtime check: only 32-bit WebView2 was found; after install we will open the official 64-bit installer.",
		)
	}
	if bundled := findBundledWebView2Installer(filepath.Dir(w.currentExe)); bundled != "" {
		return w.t(
			"运行环境检测：尚未安装 64 位 WebView2，已检测到离线安装包，安装完成后将自动引导离线安装。",
			"Runtime check: 64-bit WebView2 not installed yet; bundled offline installer detected and ready.",
		)
	}
	return w.t(
		"运行环境检测：尚未安装 64 位 WebView2，安装完成后将引导一键下载微软官方运行时。",
		"Runtime check: 64-bit WebView2 is not installed yet; after install we will guide you to install it.",
	)
}

func (w *setupWizard) showStep(step int) {
	w.step = step
	showCtrl(w.hBody, step == 0 || step == 2)
	showCtrl(w.hWebView, step == 0)
	showCtrl(w.hDirLabel, step == 1)
	showCtrl(w.hDirEdit, step == 1)
	showCtrl(w.hBrowse, step == 1)
	showCtrl(w.hDataLabel, step == 1)
	showCtrl(w.hDataEdit, step == 1)
	showCtrl(w.hDataBrowse, step == 1)
	showCtrl(w.hChkDesk, step == 1)
	showCtrl(w.hChkStart, step == 1)
	showCtrl(w.hChkAuto, step == 1)
	showCtrl(w.hProgress, false)
	showCtrl(w.hChkLaunch, step == 2)
	showCtrl(w.hBtnLeft, step == 0 || step == 1)
	showCtrl(w.hBtnCancel, step != 2)

	switch step {
	case 0:
		setCtrlText(w.hTitle, w.t("欢迎安装 Server Panel", "Welcome to Server Panel Setup"))
		setCtrlText(w.hSubtitle, fmt.Sprintf(w.t("版本 %s（Windows 64 位桌面客户端）", "Version %s (Windows 64-bit desktop client)"), displayVersion()))
		setCtrlText(w.hBody, w.t(
			"本向导将把 Server Panel 安装到您的电脑中，支持自定义安装目录、开始菜单与桌面快捷方式，并可在 Windows 设置中随时卸载。\n\n无需管理员权限；如果不想安装，也可以点击左下角「仅运行一次」。",
			"This wizard installs Server Panel on your computer with a custom folder, Start Menu and Desktop shortcuts, and standard Windows Settings uninstall.\n\nNo administrator rights required. You can also click \"Run once\" to use it without installing.",
		))
		setCtrlText(w.hWebView, w.webViewStatusLine())
		setCtrlText(w.hBtnLeft, w.t("仅运行一次", "Run once"))
		setCtrlText(w.hBtnNext, w.t("下一步 >", "Next >"))
	case 1:
		setCtrlText(w.hTitle, w.t("选择安装位置与选项", "Choose Install Location & Options"))
		setCtrlText(w.hSubtitle, w.t("您可以直接修改安装目录，或点击「浏览…」选择其他盘符文件夹。", "Edit the path directly or click Browse to pick another drive or folder."))
		setCtrlText(w.hBtnLeft, w.t("< 上一步", "< Back"))
		setCtrlText(w.hBtnNext, w.t("立即安装", "Install"))
	case 2:
		setCtrlText(w.hTitle, w.t("安装完成", "Installation Complete"))
		setCtrlText(w.hSubtitle, w.t("Server Panel 已准备就绪。", "Server Panel is ready to use."))
		setCtrlText(w.hBody, fmt.Sprintf(w.t(
			"已成功安装到：\n%s\n\n后续版本更新将自动安装到此目录，随时可在 Windows「设置 → 应用」中卸载。",
			"Successfully installed to:\n%s\n\nFuture updates will apply to this folder, and you can uninstall anytime from Windows Settings.",
		), w.result.opts.Dir))
		setCtrlText(w.hBtnNext, w.t("完成", "Finish"))
	}
}

func (w *setupWizard) onCommand(id uintptr) {
	switch id {
	case idWizBrowse:
		if picked := showFileDialog(fileDialogSpec{
			owner:   w.hwnd,
			title:   w.t("选择安装目录", "Choose installation folder"),
			folders: true,
		}); len(picked) > 0 && strings.TrimSpace(picked[0]) != "" {
			setCtrlText(w.hDirEdit, normalizeInstallDir(picked[0]))
		}
	case idWizDataBrowse:
		if picked := showFileDialog(fileDialogSpec{
			owner:   w.hwnd,
			title:   w.t("选择数据目录", "Choose data folder"),
			folders: true,
		}); len(picked) > 0 && strings.TrimSpace(picked[0]) != "" {
			setCtrlText(w.hDataEdit, normalizeInstallDir(picked[0]))
		}
	case idWizBtnLeft:
		if w.step == 0 {
			w.result.action = wizardRunOnce
			procDestroyWindow.Call(w.hwnd)
		} else if w.step == 1 {
			w.showStep(0)
		}
	case idWizBtnCancel:
		w.result.action = wizardCancel
		procDestroyWindow.Call(w.hwnd)
	case idWizBtnNext:
		switch w.step {
		case 0:
			w.showStep(1)
		case 1:
			w.doInstall()
		case 2:
			if isChecked(w.hChkLaunch) {
				w.result.action = wizardInstalledLaunch
			} else {
				w.result.action = wizardInstalledExit
			}
			procDestroyWindow.Call(w.hwnd)
		}
	}
}

func (w *setupWizard) doInstall() {
	dir := strings.TrimSpace(getCtrlText(w.hDirEdit))
	if dir == "" || !filepath.IsAbs(dir) {
		messageBox(w.hwnd, w.t("请输入有效的绝对安装路径（例如 D:\\ServerPanel）。", "Please enter a valid absolute install path (e.g. D:\\ServerPanel)."), "Server Panel", mbOK|mbIconWarn)
		return
	}
	dataPath := strings.TrimSpace(getCtrlText(w.hDataEdit))
	if dataPath != "" && !filepath.IsAbs(dataPath) {
		messageBox(w.hwnd, w.t("数据目录必须是有效的绝对路径（例如 D:\\ServerPanelData）。", "Data folder must be a valid absolute path (e.g. D:\\ServerPanelData)."), "Server Panel", mbOK|mbIconWarn)
		return
	}
	opts := installOptions{
		Dir:               filepath.Clean(dir),
		DataDir:           dataPath,
		DesktopShortcut:   isChecked(w.hChkDesk),
		StartMenuShortcut: isChecked(w.hChkStart),
		Autostart:         isChecked(w.hChkAuto),
	}
	procEnableWindow.Call(w.hBtnNext, 0)
	procEnableWindow.Call(w.hBtnLeft, 0)
	setCtrlText(w.hBtnNext, w.t("安装中…", "Installing..."))
	showCtrl(w.hProgress, true)
	if w.hProgress != 0 {
		procSendMessageW.Call(w.hProgress, pbmSetPos, 30, 0)
	}

	err := installFilesWithOptions(w.currentExe, opts)
	if err != nil {
		showCtrl(w.hProgress, false)
		procEnableWindow.Call(w.hBtnNext, 1)
		procEnableWindow.Call(w.hBtnLeft, 1)
		setCtrlText(w.hBtnNext, w.t("立即安装", "Install"))
		messageBox(w.hwnd, w.t("安装失败："+err.Error()+"\n\n请检查目录写入权限或更换其他目录重试。", "Installation failed: "+err.Error()+"\n\nCheck folder permissions or choose another directory."), "Server Panel", mbOK|mbIconWarn)
		return
	}
	if w.hProgress != 0 {
		procSendMessageW.Call(w.hProgress, pbmSetPos, 100, 0)
	}
	w.result.opts = opts
	w.result.action = wizardInstalledLaunch
	procEnableWindow.Call(w.hBtnNext, 1)
	w.showStep(2)
}

func wizardWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	w := activeWizard
	switch msg {
	case wmCommand:
		if w != nil && (wp>>16) == bnClicked {
			w.onCommand(wp & 0xFFFF)
		}
		return 0
	case wmCtlColorStat:
		if w != nil {
			procSetBkMode.Call(wp, 1) // TRANSPARENT
			brush, _, _ := procGetSysColorBrush.Call(colorBtnFace)
			return brush
		}
	case wmClose:
		if w != nil && w.step == 2 {
			if isChecked(w.hChkLaunch) {
				w.result.action = wizardInstalledLaunch
			} else {
				w.result.action = wizardInstalledExit
			}
		}
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	return defProc(hwnd, msg, wp, lp)
}

// normalizeInstallDir appends "ServerPanel" when the user picks an existing
// non-empty parent directory (such as D:\ or D:\Program Files) so we never
// scatter files directly inside a shared root.
func normalizeInstallDir(chosen string) string {
	clean := filepath.Clean(strings.TrimSpace(chosen))
	if clean == "" {
		return defaultInstallDir()
	}
	if strings.EqualFold(filepath.Base(clean), "ServerPanel") {
		return clean
	}
	entries, err := os.ReadDir(clean)
	if err == nil && len(entries) > 0 {
		return filepath.Join(clean, "ServerPanel")
	}
	return clean
}
