//go:build windows

package main

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

// Popup is the one borderless window behind every menu and dialog of the
// client. It is created ahead of time so a menu opens without a visible delay,
// and it hides itself the moment it loses focus, the way a native menu does.
type Popup struct {
	hwnd    uintptr
	view    *edge.Chromium
	owner   *Window
	anchor  point
	align   string
	live    bool
	pending func()
	modal   bool
}

func newPopup() *Popup {
	p := &Popup{}
	p.hwnd = createWindow(wsExToolWindow|wsExTopmost, popupClass, "Server Panel", wsPopup, 0, 0, 10, 10, 0)
	app.popup = p
	p.view = edge.NewChromium()
	p.view.DataPath = dataDir() + "\\webview"
	p.view.AdditionalBrowserArgs = app.config.browserArgs(app.debugPort)
	p.view.SetErrorCallback(func(err error) { logf("popup webview: %v", err) })
	p.view.MessageCallback = func(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		p.onMessage(message)
	}
	p.view.AcceleratorKeyCallback = func(vk uint) bool { return false }
	p.view.Embed(p.hwnd)
	configureLocal(p.view)
	followMonitorScale(p.view)
	bg := app.config.Theme.BgRGB
	p.view.SetBackgroundColour(bg[0], bg[1], bg[2], 255)
	p.view.NavigateToString(chromeBoot(popupHTML))
	return p
}

func (p *Popup) pushTheme() {
	if !p.live {
		return
	}
	raw, _ := json.Marshal(map[string]any{"theme": app.config.Theme, "lang": app.config.Lang})
	p.view.Eval("window.sp&&window.sp.setTheme(" + string(raw) + ")")
}

// render asks the page to draw content; it reports its size and only then is
// the window positioned and shown.
func (p *Popup) render(payload map[string]any) {
	if !p.live {
		p.pending = func() { p.render(payload) }
		return
	}
	payload["theme"] = app.config.Theme
	payload["lang"] = app.config.Lang
	raw, _ := json.Marshal(payload)
	p.view.Eval("window.sp&&window.sp.render(" + string(raw) + ")")
}

func (p *Popup) place(w, h float64) {
	dpi := uint32(96)
	if p.owner != nil {
		dpi = dpiOf(p.owner.hwnd)
	}
	scale := float64(dpi) / 96
	width, height := int32(w*scale), int32(h*scale)
	x, y := p.anchor.X, p.anchor.Y
	var area monitorInfo
	if p.owner != nil {
		area = monitorWork(p.owner.hwnd)
		owner := windowRect(p.owner.hwnd)
		if p.modal {
			x = owner.Left + (owner.w()-width)/2
			y = owner.Top + (owner.h()-height)/2
		}
		// A menu stays on the monitor, flipping left at the right edge.
		if x+width > area.Work.Right {
			x = area.Work.Right - width - 4
		}
		if y+height > area.Work.Bottom {
			y = area.Work.Bottom - height - 4
		}
		if x < area.Work.Left {
			x = area.Work.Left
		}
		if y < area.Work.Top {
			y = area.Work.Top
		}
	}
	procSetWindowPos.Call(p.hwnd, ^uintptr(0), uintptr(x), uintptr(y), uintptr(width), uintptr(height), swpShowWindow)
	p.view.ResizeWithBounds(&edge.Rect{Left: 0, Top: 0, Right: width, Bottom: height})
	// The WebView was created in a hidden window and has to be told it can draw.
	_ = p.view.Show()
	procSetForegroundWindow.Call(p.hwnd)
	p.view.Focus()
	p.view.Eval("window.sp&&window.sp.focus()")
}

func (p *Popup) hide() { procShowWindow.Call(p.hwnd, swHide) }

func popupProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	if app == nil || app.popup == nil || app.popup.hwnd != hwnd {
		return defProc(hwnd, msg, wp, lp)
	}
	p := app.popup
	switch msg {
	case wmActivate:
		if wp&0xFFFF == waInactive {
			p.hide()
		}
		return 0
	case wmNCCalcSize:
		if wp != 0 {
			return 0
		}
	case wmClose:
		p.hide()
		return 0
	}
	return defProc(hwnd, msg, wp, lp)
}

// ---- what the popup shows ----

type menuItem struct {
	ID       string `json:"id,omitempty"`
	Label    string `json:"label,omitempty"`
	Hint     string `json:"hint,omitempty"`
	Sub      string `json:"sub,omitempty"`
	Checked  bool   `json:"checked,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	Danger   bool   `json:"danger,omitempty"`
	Sep      bool   `json:"sep,omitempty"`
}

func (w *Window) showTabMenu(path string, x, y float64) {
	popup := w.app.popup
	if popup == nil {
		return
	}
	a := w.app
	count := len(w.state.Tabs)
	last := count > 0 && w.state.Tabs[count-1].Path == path
	splitLabel := a.t("与当前页并排显示", "Show side by side")
	if w.state.Split == path {
		splitLabel = a.t("取消并排显示", "Stop showing side by side")
	}
	items := []menuItem{
		{ID: "newWindow", Label: a.t("在新窗口中打开", "Open in new window"), Disabled: count < 2},
		{ID: "splitWith", Label: splitLabel, Disabled: path == w.state.Active && w.state.Split == ""},
		{ID: "copyLink", Label: a.t("复制页面链接", "Copy page link")},
		{Sep: true},
		{ID: "close", Label: a.t("关闭", "Close"), Hint: "Ctrl+W", Disabled: count < 2},
		{ID: "closeOthers", Label: a.t("关闭其他标签", "Close other tabs"), Disabled: count < 2},
		{ID: "closeRight", Label: a.t("关闭右侧标签", "Close tabs to the right"), Disabled: last},
	}
	popup.owner = w
	popup.modal = false
	popup.anchor = w.toScreen(x, y)
	popup.render(map[string]any{"kind": "menu", "context": path, "scope": "tab", "items": items, "width": 232})
}

func (w *Window) showPanelMenu(x, y float64) {
	popup := w.app.popup
	if popup == nil {
		return
	}
	a := w.app
	items := []menuItem{}
	for _, panel := range a.config.Panels {
		label := panel.Name
		host := strings.TrimPrefix(strings.TrimPrefix(panel.URL, "http://"), "https://")
		if label == "" {
			label = host
		}
		item := menuItem{ID: "panel:" + panel.ID, Label: label, Checked: w.panel != nil && w.panel.ID == panel.ID}
		if label != host {
			item.Sub = host
		}
		items = append(items, item)
	}
	if len(items) > 0 {
		items = append(items, menuItem{Sep: true})
	}
	items = append(items,
		menuItem{ID: "addPanel", Label: a.t("连接其他面板…", "Connect to another panel…")},
		menuItem{ID: "windowNew", Label: a.t("新建窗口", "New window"), Hint: "Ctrl+Shift+N", Disabled: w.panel == nil},
		menuItem{Sep: true},
		menuItem{ID: "settings", Label: a.t("客户端设置", "Client settings"), Hint: "Ctrl+,"},
		menuItem{ID: "quit", Label: a.t("退出 Server Panel", "Quit Server Panel")},
	)
	popup.owner = w
	popup.modal = false
	popup.anchor = w.toScreen(x, y)
	popup.render(map[string]any{"kind": "menu", "scope": "panel", "items": items, "width": 280})
}

func (p *Popup) showCloseAsk(w *Window) {
	p.owner = w
	p.modal = true
	p.render(map[string]any{"kind": "closeAsk"})
}

func (p *Popup) showSettings(w *Window) {
	p.owner = w
	p.modal = true
	a := app
	panels := make([]map[string]any, 0, len(a.config.Panels))
	for _, panel := range a.config.Panels {
		panels = append(panels, map[string]any{"id": panel.ID, "name": panel.Name, "url": panel.URL, "current": w.panel != nil && w.panel.ID == panel.ID})
	}
	p.render(map[string]any{
		"kind": "settings", "panels": panels, "closeAction": a.config.CloseAction, "autostart": autostartEnabled(),
		"notify": a.config.Notify, "hotkey": a.config.Hotkey, "zoom": a.config.Zoom, "version": Version,
		"update": a.updater.status(),
	})
}

func (p *Popup) onMessage(message string) {
	var m struct {
		T        string  `json:"t"`
		ID       string  `json:"id"`
		Context  string  `json:"context"`
		Scope    string  `json:"scope"`
		W        float64 `json:"w"`
		H        float64 `json:"h"`
		Key      string  `json:"key"`
		Value    any     `json:"value"`
		Remember bool    `json:"remember"`
		Choice   string  `json:"choice"`
	}
	if json.Unmarshal([]byte(message), &m) != nil {
		return
	}
	switch m.T {
	case "ready":
		p.live = true
		if p.pending != nil {
			pending := p.pending
			p.pending = nil
			pending()
		}
	case "size":
		p.place(m.W, m.H)
	case "dismiss":
		p.hide()
		if p.owner != nil {
			p.owner.focusContent()
		}
	case "menu":
		p.hide()
		p.onMenu(m.Scope, m.ID, m.Context)
	case "closeChoice":
		p.hide()
		if m.Remember {
			app.config.CloseAction = m.Choice
			app.config.save()
		}
		if p.owner == nil {
			return
		}
		if m.Choice == "quit" {
			p.owner.askPageThenClose()
		} else if m.Choice == "tray" {
			p.owner.hide()
			app.tray.hintOnce()
		}
	case "set":
		p.onSetting(m.Key, m.Value)
	case "checkUpdate":
		app.updater.checkNow()
	case "removePanel":
		p.removePanel(m.ID)
	}
}

func (p *Popup) onMenu(scope, id, context string) {
	w := p.owner
	if w == nil {
		return
	}
	if scope == "tab" {
		switch id {
		case "newWindow":
			w.popOut(context)
		case "splitWith":
			w.callBridge("splitWith", context)
		case "copyLink":
			w.callBridge("copyLink", context)
		case "close":
			w.callBridge("close", context)
		case "closeOthers":
			w.callBridge("closeOthers", context)
		case "closeRight":
			w.callBridge("closeRight", context)
		}
		w.focusContent()
		return
	}
	switch {
	case strings.HasPrefix(id, "panel:"):
		if panel := app.config.panel(strings.TrimPrefix(id, "panel:")); panel != nil && (w.panel == nil || w.panel.ID != panel.ID) {
			w.switchPanel(panel)
		}
	case id == "addPanel":
		w.showConnect()
	case id == "windowNew":
		app.openWindow(w.panel, "", newWindowID(), true)
	case id == "settings":
		// The menu has only just hidden; give activation a beat to settle.
		time.AfterFunc(60*time.Millisecond, func() { ui(func() { p.showSettings(w) }) })
	case id == "quit":
		w.requestQuit()
	}
}

func (w *Window) requestQuit() {
	w.quitAll = true
	w.askPageThenClose()
}

func (p *Popup) onSetting(key string, value any) {
	a := app
	switch key {
	case "closeAction":
		if text, ok := value.(string); ok && (text == "ask" || text == "tray" || text == "quit") {
			a.config.CloseAction = text
		}
	case "autostart":
		if on, ok := value.(bool); ok {
			if setAutostart(on) == nil {
				a.config.Autostart = on
			}
		}
	case "notify":
		if on, ok := value.(bool); ok {
			a.config.Notify = on
		}
	case "hotkey":
		if on, ok := value.(bool); ok {
			a.config.Hotkey = on
			if on {
				procRegisterHotKey.Call(a.agent, 1, modControl|modAlt|modNoRepeat, 'P')
			} else {
				unregisterHotkey(a.agent)
			}
		}
	case "zoom":
		if zoom, ok := value.(float64); ok && zoom >= 0.75 && zoom <= 1.5 {
			a.config.Zoom = zoom
			for _, window := range a.order {
				window.content.PutZoomFactor(zoom)
			}
		}
	}
	a.config.save()
}

func (p *Popup) removePanel(id string) {
	a := app
	next := a.config.Panels[:0:0]
	for _, panel := range a.config.Panels {
		if panel.ID != id {
			next = append(next, panel)
		}
	}
	a.config.Panels = next
	if a.config.Current == id {
		a.config.Current = ""
	}
	a.config.save()
	for _, window := range a.order {
		if window.panel != nil && window.panel.ID == id {
			window.panel = a.config.currentPanel()
			if window.panel == nil {
				window.showConnect()
			} else {
				window.switchPanel(window.panel)
			}
		}
	}
	if p.owner != nil {
		p.showSettings(p.owner)
	}
}

var procUnregisterHotKey = user32.NewProc("UnregisterHotKey")

func unregisterHotkey(hwnd uintptr) { procUnregisterHotKey.Call(hwnd, 1) }
