//go:build windows

package main

import (
	"fmt"
	"net/url"
	"unsafe"
)

// Tray is the notification-area icon: the way back to a hidden client, and the
// source of the system notifications for alerts.
type Tray struct {
	hwnd           uintptr
	icon           uintptr
	badged         uintptr
	alerts         int
	hosts          []trayHost
	panelDown      bool
	taskbarCreated uint32
	added          bool
	hinted         bool
	clickPath      string
	clickWindow    *Window
	reports        []*trayReport
}

// trayHost is one host as the page last reported it.
type trayHost struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
	panel  string
}

// trayReport is what one panel's window last said about that panel.
type trayReport struct {
	panel  string
	hosts  []trayHost
	down   bool
	alerts int
}

const (
	trayShow = 1000 + iota
	trayAlerts
	trayNewWindow
	traySettings
	trayQuit
	trayAllHosts
)

// Each host in the menu has a run of command IDs, one per action.
const (
	trayHostFirst   = 2000
	trayHostActions = 10
	trayHostLimit   = 24
)

type trayHostAction struct {
	zh, en, section string
	needsOnline     bool
}

var trayActions = []trayHostAction{
	{"概览", "Overview", "", false},
	{"监控", "Monitoring", "/monitoring", false},
	{"终端", "Terminal", "/terminal", true},
	{"文件", "Files", "/files", true},
	{"远程桌面", "Remote desktop", "/remote-desktop", true},
}

// trayHostPath is where one menu command goes, or empty for any other command.
func trayHostPath(hosts []trayHost, command int) string {
	index := (command - trayHostFirst) / trayHostActions
	action := (command - trayHostFirst) % trayHostActions
	if command < trayHostFirst || index >= len(hosts) || action >= len(trayActions) {
		return ""
	}
	return "/hosts/" + url.PathEscape(hosts[index].ID) + trayActions[action].section
}

func (t *Tray) onlineHosts() int {
	online := 0
	for _, host := range t.hosts {
		if host.Online {
			online++
		}
	}
	return online
}

func newTray(hwnd, icon uintptr) *Tray {
	created, _, _ := procRegisterWindowMessageW.Call(up("TaskbarCreated"))
	t := &Tray{hwnd: hwnd, icon: icon, badged: loadBadgedIcon(), taskbarCreated: uint32(created)}
	t.add()
	return t
}

func (t *Tray) data() notifyIconData {
	data := notifyIconData{Hwnd: t.hwnd, ID: 1}
	data.Size = uint32(unsafe.Sizeof(data))
	return data
}

func (t *Tray) tip() string {
	if t.panelDown && len(t.reports) < 2 {
		return app.t("Server Panel · 面板连不上", "Server Panel · panel unreachable")
	}
	tip := "Server Panel"
	if t.panelDown {
		tip += app.t(" · 有面板连不上", " · a panel is unreachable")
	}
	if len(t.hosts) > 0 {
		tip += fmt.Sprintf(app.t(" · 主机 %d/%d 在线", " · %d/%d hosts online"), t.onlineHosts(), len(t.hosts))
	}
	if t.alerts > 0 {
		tip += fmt.Sprintf(app.t(" · %d 条告警", " · %d alerts"), t.alerts)
	}
	return tip
}

// currentIcon carries a dot while something needs a look.
func (t *Tray) currentIcon() uintptr {
	if t.badged != 0 && (t.alerts > 0 || t.panelDown || t.onlineHosts() < len(t.hosts)) {
		return t.badged
	}
	return t.icon
}

func (t *Tray) add() {
	data := t.data()
	data.Flags = nifMessage | nifIcon | nifTip
	data.CallbackMsg = wmTray
	data.Icon = t.currentIcon()
	copyUTF16(data.Tip[:], t.tip())
	r, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&data)))
	t.added = r != 0
}

func (t *Tray) remove() {
	if !t.added {
		return
	}
	data := t.data()
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&data)))
	t.added = false
}

func (t *Tray) refresh() {
	data := t.data()
	data.Flags = nifTip | nifIcon
	data.Icon = t.currentIcon()
	copyUTF16(data.Tip[:], t.tip())
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&data)))
}

// answering says the panel has been heard from and hasn't gone away since.
func (r *trayReport) answering() bool {
	return len(r.hosts) > 0 && !r.down
}

func (t *Tray) report(panel string) *trayReport {
	for _, report := range t.reports {
		if report.panel == panel {
			return report
		}
	}
	report := &trayReport{panel: panel}
	t.reports = append(t.reports, report)
	return report
}

// sum adds the panels up. Each panel reports for itself, so one panel's numbers
// never replace another's.
func (t *Tray) sum() {
	t.hosts, t.alerts, t.panelDown = nil, 0, false
	for _, report := range t.reports {
		t.alerts += report.alerts
		t.panelDown = t.panelDown || report.down
		for _, host := range report.hosts {
			host.panel = report.panel
			t.hosts = append(t.hosts, host)
		}
	}
}

func (t *Tray) setAlerts(panel string, count int) {
	t.report(panel).alerts = count
	t.sum()
	t.refresh()
}

func (t *Tray) setStatus(panel string, hosts []trayHost, panelDown bool) {
	report := t.report(panel)
	report.hosts, report.down = hosts, panelDown
	t.sum()
	t.refresh()
}

// keepPanels drops what panels without a window said: nothing is watching them
// any more, so those numbers would only go stale.
func (t *Tray) keepPanels(open map[string]bool) {
	kept := t.reports[:0:0]
	for _, report := range t.reports {
		if open[report.panel] {
			kept = append(kept, report)
		}
	}
	t.reports = kept
	t.sum()
	t.refresh()
}

// firstWithAlerts is the panel "view alerts" should open.
func (t *Tray) firstWithAlerts() string {
	for _, report := range t.reports {
		if report.alerts > 0 {
			return report.panel
		}
	}
	return ""
}

func (t *Tray) balloon(title, body string, flags uint32) {
	data := t.data()
	data.Flags = nifInfo
	data.InfoFlags = flags
	copyUTF16(data.InfoTitle[:], title)
	copyUTF16(data.Info[:], body)
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&data)))
}

// hintOnce tells someone where the window went, the first time only.
func (t *Tray) hintOnce() {
	if t.hinted {
		return
	}
	t.hinted = true
	t.clickPath, t.clickWindow = "", nil
	t.balloon("Server Panel", app.t("客户端还在托盘里运行，告警会继续提醒。按 Ctrl+Alt+P 或点托盘图标可以打开。", "Still running in the tray, and alerts keep coming. Press Ctrl+Alt+P or click the tray icon to open."), niifInfo)
}

// notify shows a system notification and flashes the taskbar if the client is
// not in front. Clicking the notification goes to path.
func (a *App) notify(w *Window, title, body, severity, path string) {
	if !a.config.Notify {
		return
	}
	// With several panels open, say which one this is about.
	if len(a.tray.reports) > 1 && w.panel != nil {
		title = w.panel.label() + " · " + title
	}
	flags := uint32(niifInfo)
	switch severity {
	case "critical", "error":
		flags = niifError
	case "warning":
		flags = niifWarning
	}
	a.tray.clickPath, a.tray.clickWindow = "", w
	if validPanelPath(path) {
		a.tray.clickPath = path
	}
	a.tray.balloon(title, body, flags)
	foreground, _, _ := procGetForegroundWindow.Call()
	if a.windows[foreground] == nil && isVisible(w.hwnd) {
		flash := flashInfo{Hwnd: w.hwnd, Flags: flashwAll | flashwTimerNoFG}
		flash.Size = uint32(unsafe.Sizeof(flash))
		procFlashWindowEx.Call(uintptr(unsafe.Pointer(&flash)))
	}
}

func (t *Tray) onEvent(event uint32) {
	switch event {
	case wmLButtonUp:
		app.toggleMain()
	case ninBalloonUserClik:
		if t.clickWindow != nil && app.windows[t.clickWindow.hwnd] != nil {
			t.clickWindow.bringToFront()
			if t.clickPath != "" {
				t.clickWindow.navigate(t.clickPath)
			}
		} else {
			app.showMain()
		}
	case wmRButtonUp:
		t.showMenu()
	}
}

func (t *Tray) showMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	defer procDestroyMenu.Call(menu)
	add := func(id int, label string) { procAppendMenuW.Call(menu, mfString, uintptr(id), up(label)) }
	add(trayShow, app.t("打开 Server Panel", "Open Server Panel"))
	if t.alerts > 0 {
		add(trayAlerts, fmt.Sprintf(app.t("查看 %d 条告警", "View %d alerts"), t.alerts))
	}
	// The menu runs its own message loop and reports can arrive during it.
	hosts := t.hosts
	if len(hosts) > trayHostLimit {
		hosts = hosts[:trayHostLimit]
	}
	if len(hosts) > 0 {
		procAppendMenuW.Call(menu, mfSeparator, 0, 0)
		group := ""
		for index, host := range hosts {
			if len(t.reports) > 1 && host.panel != group {
				group = host.panel
				if panel := app.config.panel(group); panel != nil {
					procAppendMenuW.Call(menu, mfString|mfGrayed, 0, up(panel.label()))
				}
			}
			sub, _, _ := procCreatePopupMenu.Call()
			for action, item := range trayActions {
				flags := uintptr(mfString)
				if item.needsOnline && !host.Online {
					flags |= mfGrayed
				}
				procAppendMenuW.Call(sub, flags, uintptr(trayHostFirst+index*trayHostActions+action), up(app.t(item.zh, item.en)))
			}
			label := host.Name
			if !host.Online {
				label += app.t("（离线）", " (offline)")
			}
			procAppendMenuW.Call(menu, mfPopup, sub, up(label))
		}
		if len(t.hosts) > trayHostLimit {
			add(trayAllHosts, app.t("全部主机…", "All hosts…"))
		}
	}
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	add(trayNewWindow, app.t("新建窗口", "New window"))
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	add(traySettings, app.t("客户端设置", "Client settings"))
	add(trayQuit, app.t("退出", "Quit"))
	var cursor point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	// Without this the menu would not close on a click elsewhere.
	procSetForegroundWindow.Call(t.hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton|tpmBottomAlign, uintptr(cursor.X), uintptr(cursor.Y), 0, t.hwnd, 0)
	procPostMessageW.Call(t.hwnd, 0, 0, 0)
	if path := trayHostPath(hosts, int(cmd)); path != "" {
		if window := app.showPanel(hosts[(int(cmd)-trayHostFirst)/trayHostActions].panel); window != nil {
			window.navigate(path)
		}
		return
	}
	switch int(cmd) {
	case trayShow:
		app.showMain()
	case trayAllHosts:
		app.showMain()
		if window := app.primary(); window != nil {
			window.navigate("/hosts")
		}
	case trayAlerts:
		if window := app.showPanel(t.firstWithAlerts()); window != nil {
			window.navigate("/alerts")
		}
	case trayNewWindow:
		app.openWindow(app.config.currentPanel(), "", newWindowID(), true)
	case traySettings:
		app.showMain()
		if window := app.primary(); window != nil {
			window.emit(map[string]any{"t": "openSettings"})
		}
	case trayQuit:
		app.quit()
	}
}
