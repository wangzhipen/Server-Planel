//go:build windows

package main

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
	"unsafe"
)

// Tray is the notification-area icon: the way back to a hidden client, and the
// source of the system notifications for alerts.
type Tray struct {
	hwnd           uintptr
	icon           uintptr
	badged         uintptr // red: a critical alert, or a panel is down
	warned         uintptr // amber: alerts, or hosts offline
	alerts         int
	critical       int
	hosts          []trayHost
	panelDown      bool
	waiting        int               // AI changes waiting for confirmation, all panels
	decide         int               // duty items that need the user, all panels (design D)
	streak         int               // days without needing the user: the shortest of the panels
	pending        []trayPendingItem // what needs the user, all panels (plan C-11)
	taskbarCreated uint32
	added          bool
	// keyboard is set when the shell took notifyIconVersion: the icon is then
	// used by NIN_SELECT, NIN_KEYSELECT and WM_CONTEXTMENU (plan C15).
	keyboard    bool
	lastToggle  time.Time
	hinted      bool
	clickPath   string
	clickWindow *Window
	reports     []*trayReport
}

// trayHost is one host as the page last reported it.
type trayHost struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Online bool     `json:"online"`
	CPU    *float64 `json:"cpu,omitempty"`
	Memory *float64 `json:"memory,omitempty"`
	Alerts int      `json:"alerts,omitempty"`
	panel  string
}

// menuLabel is the host's line: its name, and after a tab (drawn at the right)
// how it is doing.
func (h trayHost) menuLabel() string {
	label := h.Name
	if !h.Online {
		return label + "\t" + app.t("离线", "offline")
	}
	parts := []string{}
	if h.CPU != nil {
		parts = append(parts, fmt.Sprintf("CPU %.0f%%", *h.CPU))
	}
	if h.Memory != nil {
		parts = append(parts, fmt.Sprintf(app.t("内存 %.0f%%", "mem %.0f%%"), *h.Memory))
	}
	if h.Alerts > 0 {
		parts = append(parts, fmt.Sprintf(app.t("%d 条告警", "%d alerts"), h.Alerts))
	}
	if len(parts) > 0 {
		label += "\t" + strings.Join(parts, " · ")
	}
	return label
}

// needsLook puts hosts that are down or alerting at the top of the menu.
func (h trayHost) needsLook() bool { return !h.Online || h.Alerts > 0 }

// sortForMenu keeps each panel's hosts together, those needing a look first.
func sortForMenu(hosts []trayHost) []trayHost {
	sorted := append([]trayHost(nil), hosts...)
	group := map[string]int{}
	for _, host := range sorted {
		if _, ok := group[host.panel]; !ok {
			group[host.panel] = len(group)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		if group[sorted[i].panel] != group[sorted[j].panel] {
			return group[sorted[i].panel] < group[sorted[j].panel]
		}
		return sorted[i].needsLook() && !sorted[j].needsLook()
	})
	return sorted
}

// trayReport is what one panel's window last said about that panel.
type trayReport struct {
	panel    string
	hosts    []trayHost
	down     bool
	alerts   int
	critical int
	// decide is how many duty items need the user; streak the days in a
	// row nothing new did (-1: the panel has not said).
	decide int
	streak int
	// waiting is how many AI changes wait for the user's confirmation.
	waiting int
	// pending is what needs the user, with its steps (plan C-11).
	pending []trayPendingItem
}

const (
	trayShow = 1000 + iota
	trayAlerts
	trayNewWindow
	traySettings
	trayQuit
	trayAllHosts
	trayMini
	trayOverview
	trayMuteHour
	trayMuteMorning
	trayUnmute
	trayLock
	trayUpdate
	trayAIWaiting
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
	t := &Tray{hwnd: hwnd, icon: icon, badged: loadBadgedIcon(), warned: loadDotIcon(badgeAmber), taskbarCreated: uint32(created)}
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
	if t.waiting > 0 {
		tip += fmt.Sprintf(app.t(" · %d 项 AI 修改待确认", " · %d AI changes to confirm"), t.waiting)
	}
	if t.decide > 0 {
		tip += fmt.Sprintf(app.t(" · %d 项需要你决定", " · %d need your decision"), t.decide)
	} else if t.streak > 0 {
		tip += fmt.Sprintf(app.t(" · 已连续 %d 天无需你介入", " · %d days without needing you"), t.streak)
	}
	if app.muted() {
		tip += app.t(" · 通知已暂停", " · notifications paused")
	}
	return tip
}

// trayHealth is how things stand, for the color of the tray icon's dot.
func (t *Tray) health() string {
	switch {
	case t.panelDown || t.critical > 0:
		return "critical"
	case t.alerts > 0 || t.waiting > 0 || t.decide > 0 || t.onlineHosts() < len(t.hosts):
		return "warning"
	}
	return "ok"
}

// currentIcon carries a dot while something needs a look: red for a critical
// alert or a panel that is down, amber for the rest.
func (t *Tray) currentIcon() uintptr {
	switch t.health() {
	case "critical":
		if t.badged != 0 {
			return t.badged
		}
	case "warning":
		if t.warned != 0 {
			return t.warned
		}
		if t.badged != 0 {
			return t.badged
		}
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
	if t.added {
		data.Version = notifyIconVersion
		version, _, _ := procShellNotifyIconW.Call(nimSetVersion, uintptr(unsafe.Pointer(&data)))
		t.keyboard = version != 0
	}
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
	report := &trayReport{panel: panel, streak: -1}
	t.reports = append(t.reports, report)
	return report
}

// sum adds the panels up. Each panel reports for itself, so one panel's numbers
// never replace another's.
func (t *Tray) sum() {
	t.hosts, t.alerts, t.critical, t.panelDown, t.waiting, t.decide, t.streak, t.pending = nil, 0, 0, false, 0, 0, -1, nil
	for _, report := range t.reports {
		for _, item := range report.pending {
			item.panel = report.panel
			if len(t.pending) < trayPendingLimit {
				t.pending = append(t.pending, item)
			}
		}
		t.decide += report.decide
		if report.streak >= 0 && (t.streak < 0 || report.streak < t.streak) {
			t.streak = report.streak
		}
		t.alerts += report.alerts
		t.waiting += report.waiting
		t.critical += report.critical
		t.panelDown = t.panelDown || report.down
		for _, host := range report.hosts {
			host.panel = report.panel
			t.hosts = append(t.hosts, host)
		}
	}
}

func (t *Tray) setAlerts(panel string, count, critical int) {
	report := t.report(panel)
	report.alerts, report.critical = count, min(critical, count)
	t.sum()
	t.refresh()
}

// setWaiting is one panel's count of AI changes waiting for confirmation.
func (t *Tray) setWaiting(panel string, count int) {
	report := t.report(panel)
	report.waiting = min(max(count, 0), 999)
	t.sum()
	t.refresh()
}

// firstWithWaiting is the panel "AI changes waiting" should open.
func (t *Tray) firstWithWaiting() string {
	for _, report := range t.reports {
		if report.waiting > 0 {
			return report.panel
		}
	}
	return ""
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
	if key := app.workingShowHotkey(); key != "" {
		t.balloon("Server Panel", app.t("客户端还在托盘里运行，告警会继续提醒。按 "+key+" 或点托盘图标可以打开。", "Still running in the tray, and alerts keep coming. Press "+key+" or click the tray icon to open."), niifInfo)
		return
	}
	t.balloon("Server Panel", app.t("客户端还在托盘里运行，告警会继续提醒。点托盘图标可以打开。", "Still running in the tray, and alerts keep coming. Click the tray icon to open."), niifInfo)
}

// notify shows a notification card and flashes the taskbar if the client is
// not in front. "Look" goes to path; key names what it is about, so it can be
// snoozed alone.
func (a *App) notify(w *Window, title, body, severity, path, key string) {
	a.notifyAlert(w, title, body, severity, path, key, "")
}

// notifyAlert is notify for one alert, which the card can also acknowledge.
func (a *App) notifyAlert(w *Window, title, body, severity, path, key, ack string) {
	if !a.config.Notify || a.muted() || (key != "" && a.snoozed(key)) {
		return
	}
	// A locked client says something happened, not what.
	if a.locked {
		title, body = a.t("面板有新消息", "Something happened on the panel"), a.t("解锁客户端后查看。", "Unlock the client to see it.")
	}
	// The card's view can't be made inside the page's own callback, where this runs.
	ui(func() {
		if card := a.card(); card != nil {
			card.show(w, title, body, severity, path, key, ack)
			// A critical alert is heard, not only seen.
			if severity == "critical" && !a.locked {
				procMessageBeep.Call(mbIconHand)
			}
			a.flashIfAway(w)
			return
		}
		a.balloonNotice(w, title, body, severity, path)
	})
}

// balloonNotice is the tray's own balloon, for when the card can't be shown.
func (a *App) balloonNotice(w *Window, title, body, severity, path string) {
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
	a.flashIfAway(w)
}

func (a *App) flashIfAway(w *Window) {
	foreground, _, _ := procGetForegroundWindow.Call()
	if a.windows[foreground] == nil && isVisible(w.hwnd) {
		flash := flashInfo{Hwnd: w.hwnd, Flags: flashwAll | flashwTimerNoFG}
		flash.Size = uint32(unsafe.Sizeof(flash))
		procFlashWindowEx.Call(uintptr(unsafe.Pointer(&flash)))
	}
}

// updateClickPath marks the new-version notice, which has no page to open.
const updateClickPath = "#update"

// trayCommand is what an icon message asks for. With keyboard support on, a
// click also arrives as NIN_SELECT and a right click also as WM_CONTEXTMENU,
// so the plain mouse messages are left out to act once.
func trayCommand(event uint32, keyboard bool) string {
	switch event {
	case ninBalloonUserClik:
		return "balloon"
	case wmLButtonUp:
		if !keyboard {
			return "toggle"
		}
	case ninSelect, ninKeySelect:
		if keyboard {
			return "toggle"
		}
	case wmRButtonUp:
		if !keyboard {
			return "menu"
		}
	case wmContextMenu:
		if keyboard {
			return "menu"
		}
	}
	return ""
}

func (t *Tray) onEvent(event uint32) {
	switch trayCommand(event, t.keyboard) {
	case "toggle":
		// Enter on the icon reports NIN_KEYSELECT twice.
		if time.Since(t.lastToggle) < 400*time.Millisecond {
			return
		}
		t.lastToggle = time.Now()
		app.toggleMain()
	case "balloon":
		if t.clickWindow != nil && app.windows[t.clickWindow.hwnd] != nil {
			t.clickWindow.bringToFront()
			if t.clickPath != "" {
				t.clickWindow.navigate(t.clickPath)
			}
		} else {
			app.showMain()
			// The new-version notice opens what changed, ready to update.
			if window := app.primary(); window != nil && t.clickPath == updateClickPath {
				window.emit(map[string]any{"t": "openUpdate"})
			}
		}
	case "menu":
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
	// The menu runs its own message loop and a report can change the list
	// during it: the commands stand for this copy.
	pending := t.pending
	if app.locked {
		pending = nil
	}
	t.addPendingMenu(menu, pending)
	if t.waiting > 0 && len(pending) == 0 {
		add(trayAIWaiting, fmt.Sprintf(app.t("%d 项 AI 修改等你确认…", "%d AI changes waiting for you…"), t.waiting))
	}
	// The menu runs its own message loop and reports can arrive during it.
	hosts := sortForMenu(t.hosts)
	if len(hosts) > trayHostLimit {
		hosts = hosts[:trayHostLimit]
	}
	// A locked client doesn't list what is behind it.
	if app.locked {
		hosts = nil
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
			procAppendMenuW.Call(menu, mfPopup, sub, up(host.menuLabel()))
		}
		if len(t.hosts) > trayHostLimit {
			add(trayAllHosts, app.t("全部主机…", "All hosts…"))
		}
	}
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	add(trayNewWindow, app.t("新建窗口", "New window"))
	add(trayMini, app.t("迷你监控", "Mini monitor"))
	if len(app.config.Panels) > 1 {
		add(trayOverview, app.t("所有面板…", "All panels…"))
	}
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	if app.muted() {
		add(trayUnmute, fmt.Sprintf(app.t("恢复通知（暂停到 %s）", "Resume notifications (paused until %s)"), time.Unix(app.config.MutedUntil, 0).Format("15:04")))
	} else {
		mute, _, _ := procCreatePopupMenu.Call()
		procAppendMenuW.Call(mute, mfString, trayMuteHour, up(app.t("1 小时", "For an hour")))
		procAppendMenuW.Call(mute, mfString, trayMuteMorning, up(app.t("到明天早上 8 点", "Until 8 tomorrow morning")))
		procAppendMenuW.Call(menu, mfPopup, mute, up(app.t("暂停通知", "Pause notifications")))
	}
	if !app.locked {
		add(trayLock, app.t("锁定客户端", "Lock the client"))
	}
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	switch state, target := app.updater.snapshot(); state {
	case "available":
		add(trayUpdate, fmt.Sprintf(app.t("更新到 %s（查看更新内容）…", "Update to %s (see what changed)…"), target))
	case "downloading", "ready":
		procAppendMenuW.Call(menu, mfString|mfGrayed, trayUpdate, up(fmt.Sprintf(app.t("正在更新到 %s…", "Updating to %s…"), target)))
	case "checking":
		procAppendMenuW.Call(menu, mfString|mfGrayed, trayUpdate, up(app.t("正在检查更新…", "Checking for updates…")))
	default:
		add(trayUpdate, fmt.Sprintf(app.t("检查更新（当前 %s）", "Check for updates (now %s)"), displayVersion()))
	}
	add(traySettings, app.t("客户端设置", "Client settings"))
	add(trayQuit, app.t("退出", "Quit"))
	var cursor point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	// Without this the menu would not close on a click elsewhere.
	procSetForegroundWindow.Call(t.hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton|tpmBottomAlign, uintptr(cursor.X), uintptr(cursor.Y), 0, t.hwnd, 0)
	procPostMessageW.Call(t.hwnd, 0, 0, 0)
	if item, act, ok := trayPendingPick(pending, int(cmd)); ok {
		t.runPending(item, act)
		return
	}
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
	case trayAIWaiting:
		// The inbox lists them; confirming happens there, in the signed-in page.
		if window := app.showPanel(t.firstWithWaiting()); window != nil && window.ready {
			window.emit(map[string]any{"t": "showWaiting"})
		}
	case trayNewWindow:
		app.openWindow(app.config.currentPanel(), "", newWindowID(), true)
	case trayMini:
		app.openMini(app.config.currentPanel())
	case trayOverview:
		app.handleAction("serverpanel://overview")
	case trayMuteHour:
		app.muteFor(time.Hour)
	case trayMuteMorning:
		app.muteFor(untilMorning(time.Now()))
	case trayUnmute:
		app.muteFor(0)
	case trayLock:
		app.lock("tray")
	case trayUpdate:
		if state, _ := app.updater.snapshot(); state == "available" {
			app.showMain()
			if window := app.primary(); window != nil {
				window.emit(map[string]any{"t": "openUpdate"})
			}
		} else {
			app.updater.checkNow()
		}
	case traySettings:
		app.showMain()
		if window := app.primary(); window != nil {
			window.emit(map[string]any{"t": "openSettings"})
		}
	case trayQuit:
		app.quit()
	}
}

// setDuty is one panel's duty card in short: how many items need the user
// and how many days in a row nothing new did.
func (t *Tray) setDuty(panel string, decide, streak int) {
	report := t.report(panel)
	report.decide, report.streak = min(max(decide, 0), 999), min(max(streak, 0), 9999)
	t.sum()
	t.refresh()
}
