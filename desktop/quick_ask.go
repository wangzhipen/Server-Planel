//go:build windows

package main

import (
	"regexp"
	"strconv"
	"time"
	"unsafe"
)

// The quick-ask window (plan CA6): the AI hotkey brings up a small window
// above the others with a question box, a screenshot button and a clipboard
// button, so one question can be asked and answered without the main window.
// "Continue in the main window" moves the conversation there. It is a window
// of the panel like any other, showing one page; it is not kept across
// restarts.

const (
	quickPath      = "/__ask"
	quickWidthDIP  = 480
	quickHeightDIP = 560
)

var (
	quickID        = regexp.MustCompile(`^q[0-9]{1,32}$`)
	conversationID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)
)

func (w *Window) quick() bool { return quickID.MatchString(w.id) }

// small windows show one page of their own: the mini monitor and quick ask.
func (w *Window) small() bool { return w.mini() || w.quick() }

// quickBounds is the upper middle of the screen under the pointer.
func quickBounds() (x, y, width, height int32) {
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
	width, height = int32(quickWidthDIP*dpi/96), int32(quickHeightDIP*dpi/96)
	screenW, screenH := info.Work.Right-info.Work.Left, info.Work.Bottom-info.Work.Top
	width, height = min(width, screenW), min(height, screenH)
	return info.Work.Left + (screenW-width)/2, info.Work.Top + (screenH-height)/5, width, height
}

// quickPanel is the panel a question goes to: the one in front, else the
// first one connected.
func (a *App) quickPanel() *Panel {
	if window := a.focused(); window != nil && window.panel != nil {
		return window.panel
	}
	for _, window := range a.order {
		if window.panel != nil {
			return window.panel
		}
	}
	if len(a.config.Panels) > 0 {
		return &a.config.Panels[0]
	}
	return nil
}

// openQuickAsk shows the quick-ask window, opening it if it isn't; pressed
// again while it is in front, the hotkey puts it away.
func (a *App) openQuickAsk() {
	panel := a.quickPanel()
	if panel == nil {
		a.showMain()
		return
	}
	for _, window := range a.order {
		if !window.quick() {
			continue
		}
		if window.panelID == panel.ID {
			if a.focused() == window && isVisible(window.hwnd) {
				window.hide()
				return
			}
			window.bringToFront()
			window.emit(map[string]any{"t": "quickAsk"})
			return
		}
		// One quick-ask window at a time: the other panel's goes.
		procPostMessageW.Call(window.hwnd, wmClose, 0, 0)
		break
	}
	window := a.openWindow(panel, quickPath, "q"+strconv.FormatInt(time.Now().UnixMilli(), 10), true)
	window.setTop(true)
}

// continueInMain opens the quick-ask window's conversation in its panel's
// main window, in the Agent panel, and puts the quick window away. Only the
// quick-ask window can ask, and only for a conversation id.
func (w *Window) continueInMain(conversation string) {
	if !w.mayContinue(conversation) {
		return
	}
	home := w.app.panelHome(w.panelID)
	if home == nil {
		return
	}
	home.bringToFront()
	if home.ready {
		home.emit(map[string]any{"t": "askAI", "conversation": conversation})
	}
	w.hide()
}

// mayContinue: only the quick-ask window hands over, and only a conversation id.
func (w *Window) mayContinue(conversation string) bool {
	return w.quick() && (conversation == "" || conversationID.MatchString(conversation))
}
