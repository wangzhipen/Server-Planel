//go:build windows

package main

import (
	"regexp"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The mini monitor: a small window, above the others by default, with the
// chosen hosts' load and alerts, for keeping an eye on things while working in
// something else. It is a window of the panel like any other, showing one page.

const (
	miniPath      = "/__mini"
	miniWidthDIP  = 300
	miniHeightDIP = 380
	miniMinW      = 240
	miniMinH      = 160
)

var (
	miniID               = regexp.MustCompile(`^m[0-9]{1,32}$`) // digits only: "main" is not one
	procGetDpiForMonitor = windows.NewLazySystemDLL("shcore.dll").NewProc("GetDpiForMonitor")
)

func (w *Window) mini() bool { return miniID.MatchString(w.id) }

// miniBounds is the corner of the screen under the pointer the first time.
func miniBounds() (x, y, width, height int32) {
	var cursor point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	monitor, _, _ := procMonitorFromPoint.Call(uintptr(uint32(cursor.X))|uintptr(uint32(cursor.Y))<<32, monitorNearest)
	info := monitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	dpi := uint32(96)
	if r, _, _ := procGetDpiForMonitor.Call(monitor, 0, uintptr(unsafe.Pointer(&dpi)), uintptr(unsafe.Pointer(&dpi))); r != 0 {
		dpi = 96
	}
	width, height = int32(miniWidthDIP*dpi/96), int32(miniHeightDIP*dpi/96)
	margin := int32(16 * dpi / 96)
	return info.Work.Right - width - margin, info.Work.Top + margin, width, height
}

// openMini shows the panel's mini monitor, opening it if it isn't.
func (a *App) openMini(panel *Panel) {
	if panel == nil {
		return
	}
	for _, window := range a.order {
		if window.mini() && window.panelID == panel.ID {
			window.bringToFront()
			return
		}
	}
	id := "m" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	if len(a.config.Detached)+len(a.detachPending) < detachedLimit {
		a.config.Detached = append(a.config.Detached, DetachedWindow{ID: id, Panel: panel.ID, Path: miniPath, Top: true})
		a.config.save()
	} else {
		id = "m" + newWindowID()[1:]
	}
	window := a.openWindow(panel, miniPath, id, true)
	if !window.top {
		window.setTop(true)
	}
}

// fullWindows are the windows that show the whole interface, not the mini monitor.
func (a *App) fullWindows() []*Window {
	windows := make([]*Window, 0, len(a.order))
	for _, window := range a.order {
		if !window.small() {
			windows = append(windows, window)
		}
	}
	return windows
}
