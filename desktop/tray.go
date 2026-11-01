//go:build windows

package main

import (
	"fmt"
	"unsafe"
)

// Tray is the notification-area icon: the way back to a hidden client, and the
// source of the system notifications for alerts.
type Tray struct {
	hwnd           uintptr
	icon           uintptr
	alerts         int
	taskbarCreated uint32
	added          bool
	hinted         bool
	clickPath      string
	clickWindow    *Window
}

const (
	trayShow = 1000 + iota
	trayAlerts
	trayNewWindow
	traySettings
	trayQuit
)

func newTray(hwnd, icon uintptr) *Tray {
	created, _, _ := procRegisterWindowMessageW.Call(up("TaskbarCreated"))
	t := &Tray{hwnd: hwnd, icon: icon, taskbarCreated: uint32(created)}
	t.add()
	return t
}

func (t *Tray) data() notifyIconData {
	data := notifyIconData{Hwnd: t.hwnd, ID: 1}
	data.Size = uint32(unsafe.Sizeof(data))
	return data
}

func (t *Tray) tip() string {
	if t.alerts > 0 {
		return fmt.Sprintf(app.t("Server Panel · %d 条告警", "Server Panel · %d alerts"), t.alerts)
	}
	return "Server Panel"
}

func (t *Tray) add() {
	data := t.data()
	data.Flags = nifMessage | nifIcon | nifTip
	data.CallbackMsg = wmTray
	data.Icon = t.icon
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
	data.Flags = nifTip
	copyUTF16(data.Tip[:], t.tip())
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&data)))
}

func (t *Tray) setAlerts(count int) {
	if count == t.alerts {
		return
	}
	t.alerts = count
	t.refresh()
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
	switch int(cmd) {
	case trayShow:
		app.showMain()
	case trayAlerts:
		app.showMain()
		if window := app.primary(); window != nil {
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
