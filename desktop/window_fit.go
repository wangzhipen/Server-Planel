//go:build windows

package main

import "unsafe"

// Restored windows and displays that come and go (plan C11): a window kept
// where a second display used to be would open out of sight. Every restored
// window, and every window when the displays change, is fitted to the work
// area of the nearest display that is there now.

const wmDisplayChange = 0x007E

// fitToWork keeps a window of at most the work area's size, moved the
// least distance needed to lie inside it.
func fitToWork(x, y, width, height int32, work rect) (int32, int32, int32, int32) {
	width = min(width, work.w())
	height = min(height, work.h())
	x = max(work.Left, min(x, work.Right-width))
	y = max(work.Top, min(y, work.Bottom-height))
	return x, y, width, height
}

// workNear is the work area of the display nearest to the rectangle.
func workNear(x, y, width, height int32) rect {
	area := rect{Left: x, Top: y, Right: x + width, Bottom: y + height}
	monitor, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&area)), monitorNearest)
	info := monitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	return info.Work
}

// fitRestored places restored bounds on a display that is there.
func fitRestored(x, y, width, height int32) (int32, int32, int32, int32) {
	return fitToWork(x, y, width, height, workNear(x, y, width, height))
}

// keepOnScreen moves a window back inside the nearest display after the
// displays changed. A maximized or minimized window is left to Windows.
func (w *Window) keepOnScreen() {
	if isZoomed(w.hwnd) || isIconic(w.hwnd) {
		return
	}
	r := windowRect(w.hwnd)
	x, y, width, height := fitToWork(r.Left, r.Top, r.w(), r.h(), monitorWork(w.hwnd).Work)
	if x != r.Left || y != r.Top || width != r.w() || height != r.h() {
		procSetWindowPos.Call(w.hwnd, 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), swpNoZOrder|swpNoActivate)
		w.savePlacement()
	}
}
