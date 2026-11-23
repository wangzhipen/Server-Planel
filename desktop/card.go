//go:build windows

package main

import (
	"encoding/json"
	"net/url"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

// The notification card: a small window in the corner of the screen that says
// what happened and offers what to do about it (look, snooze it, pause all),
// which a tray balloon cannot. It never takes the keyboard from what the person
// is doing, and goes away by itself.

const (
	cardClass       = "ServerPanelCard"
	cardWidthDIP    = 372
	wsExNoActivate  = 0x08000000
	monitorPrimary  = 1
	cardSnoozeHours = 1
)

var cardProcCB = syscall.NewCallback(cardProc)

// Card is the one notification window; new notices join the ones showing.
type Card struct {
	app     *App
	hwnd    uintptr
	view    *edge.Chromium
	gateway *Gateway
	ready   bool
	waiting []map[string]any
	heightD int // the page's height in DIPs
	notices map[string]cardNotice
	seq     int
}

// cardNotice is what one notice's buttons act on.
type cardNotice struct {
	window *Window
	path   string
	key    string
	ack    string // the alert it is about, to acknowledge from the card
	ai     string // the waiting AI change it is about (plan CA7)
	// waiting is that change's id even on a locked client, where ai is
	// empty, so the notice can still be withdrawn once the change is handled.
	waiting string
	high    bool // that change is high risk: the card never approves it
}

const mbIconHand = 0x10

var procMessageBeep = user32.NewProc("MessageBeep")

func (a *App) card() *Card {
	if a.cardWindow != nil {
		return a.cardWindow
	}
	gateway, err := a.homeGateway()
	if err != nil {
		logf("card: %v", err)
		return nil
	}
	registerClass(cardClass, 0, cardProcCB, a.icon, a.bgBrush)
	c := &Card{app: a, gateway: gateway, notices: map[string]cardNotice{}}
	c.hwnd = createWindow(wsExTopmost|wsExToolWindow|wsExNoActivate, cardClass, "Server Panel", wsPopup, 0, 0, 10, 10, 0)
	if c.hwnd == 0 {
		return nil
	}
	view := edge.NewChromium()
	view.DataPath = dataDir() + "\\webview"
	view.AdditionalBrowserArgs = browserArgs(a.debugPort)
	view.SetErrorCallback(func(err error) {
		if !a.quitting {
			logf("card webview: %v\n%s", err, debug.Stack())
		}
	})
	view.MessageCallback = func(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		source, _ := args.GetSource()
		c.onMessage(message, source)
	}
	if !view.Embed(c.hwnd) {
		procDestroyWindow.Call(c.hwnd)
		return nil
	}
	view.SurviveErrors = true
	bg := a.config.Theme.BgRGB
	view.SetBackgroundColour(bg[0], bg[1], bg[2], 255)
	if settings, err := view.GetSettings(); err == nil {
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutAreDevToolsEnabled(a.debugPort > 0)
		_ = settings.PutIsZoomControlEnabled(false)
		_ = settings.PutAreDefaultContextMenusEnabled(false)
		_ = settings.PutAreBrowserAcceleratorKeysEnabled(false)
	}
	view.Init(`window.__SP_WINDOW_ID__="card";`)
	followMonitorScale(view)
	c.view = view
	view.Navigate(gateway.bootURL("/app/__card"))
	a.cardWindow = c
	return c
}

// show adds a notice. window is where "look" goes; key names what it is about,
// for snoozing just that one.
func (c *Card) show(window *Window, title, body, severity, path, key, ack string) {
	c.seq++
	id := strconv.Itoa(c.seq)
	c.notices[id] = cardNotice{window: window, path: path, key: key, ack: ack}
	panel := ""
	if window != nil && window.panel != nil && len(c.app.config.Panels) > 1 {
		panel = window.panel.label()
	}
	c.send(map[string]any{"t": "notice", "id": id, "title": title, "body": body, "severity": severity, "panel": panel,
		"canOpen": window != nil, "canSnooze": key != "", "canAck": ack != "" && window != nil,
		// A critical alert stays until someone deals with it.
		"pinned": severity == "critical", "dark": c.app.config.Theme.Dark, "lang": c.app.config.Lang})
}

func (c *Card) send(event map[string]any) {
	if !c.ready {
		c.waiting = append(c.waiting, event)
		return
	}
	raw, err := json.Marshal(event)
	if err == nil {
		c.view.Eval("window.__spNative&&window.__spNative(" + string(raw) + ")")
	}
}

// place puts the card in the corner of the main screen's work area, above the taskbar.
func (c *Card) place() {
	monitor, _, _ := procMonitorFromPoint.Call(0, monitorPrimary)
	info := monitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	dpi := dpiOf(c.hwnd)
	width := int32(cardWidthDIP * dpi / 96)
	height := int32(uint32(c.heightD) * dpi / 96)
	margin := int32(12 * dpi / 96)
	height = min(height, info.Work.h()-2*margin)
	x := info.Work.Right - width - margin
	y := info.Work.Bottom - height - margin
	procSetWindowPos.Call(c.hwnd, hwndTopmost, uintptr(x), uintptr(y), uintptr(width), uintptr(height), swpNoActivate|swpShowWindow)
	if c.view != nil {
		c.view.ResizeWithBounds(&edge.Rect{Left: 0, Top: 0, Right: width, Bottom: height})
		// The view was made in a hidden window and stays unpainted until told otherwise.
		_ = c.view.Show()
	}
}

func (c *Card) trusted(source string) bool {
	parsed, err := url.Parse(source)
	return err == nil && parsed.Scheme+"://"+parsed.Host == c.gateway.origin && parsed.Path == "/app/__card"
}

// forget drops the notices the page received and no longer shows: dismissed,
// timed out or answered. A notice newer than the page's newest is still on
// its way and stays. Clearing all of them whenever the page reported nothing
// to show lost the first notice after the client started: the new page says
// so before that notice reaches it, and its buttons then did nothing (found in
// acceptance, r423).
func (c *Card) forget(shown []string, seen int) {
	keep := make(map[string]bool, len(shown))
	for _, key := range shown {
		keep[key] = true
	}
	for key := range c.notices {
		if number, err := strconv.Atoi(key); err == nil && number <= seen && !keep[key] {
			delete(c.notices, key)
		}
	}
}

func (c *Card) onMessage(message, source string) {
	defer func() {
		if failure := recover(); failure != nil {
			logf("card message: %v\n%s", failure, debug.Stack())
		}
	}()
	if !c.trusted(source) {
		return
	}
	var m struct {
		T       string   `json:"t"`
		ID      string   `json:"id"`
		Height  float64  `json:"height"`
		Minutes int      `json:"minutes"`
		Shown   []string `json:"shown"`
		Seen    int      `json:"seen"`
	}
	if json.Unmarshal([]byte(message), &m) != nil {
		return
	}
	a := c.app
	switch m.T {
	case "ready":
		c.ready = true
		waiting := c.waiting
		c.waiting = nil
		for _, event := range waiting {
			c.send(event)
		}
	case "cardSize":
		c.forget(m.Shown, m.Seen)
		// Nothing left to show: out of sight until the next notice.
		if m.Height <= 0 {
			c.heightD = 0
			procShowWindow.Call(c.hwnd, swHide)
			return
		}
		c.heightD = int(min(m.Height, 720))
		c.place()
	case "cardOpen":
		notice, ok := c.notices[m.ID]
		if !ok {
			return
		}
		ui(func() {
			if notice.window != nil && a.windows[notice.window.hwnd] == notice.window {
				notice.window.bringToFront()
				if notice.ai != "" {
					notice.window.emit(map[string]any{"t": "showWaiting"})
				} else if notice.path != "" {
					notice.window.navigate(notice.path)
				}
			} else {
				a.showMain()
			}
		})
	case "cardApprove", "cardReject":
		c.decide(m.ID, m.T == "cardApprove")
	case "cardAck":
		notice, ok := c.notices[m.ID]
		if !ok || notice.ack == "" {
			return
		}
		ui(func() {
			if notice.window != nil && a.windows[notice.window.hwnd] == notice.window {
				notice.window.emit(map[string]any{"t": "alertAck", "key": notice.ack})
			}
		})
	case "cardSnooze":
		if notice, ok := c.notices[m.ID]; ok && notice.key != "" {
			if a.config.Snoozed == nil {
				a.config.Snoozed = map[string]int64{}
			}
			a.config.Snoozed[notice.key] = time.Now().Add(cardSnoozeHours * time.Hour).Unix()
			a.config.save()
		}
	case "cardMute":
		if m.Minutes > 0 && m.Minutes <= 24*60 {
			a.muteFor(time.Duration(m.Minutes) * time.Minute)
		}
	}
}

func cardProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case wmMouseActivate:
		// A click on a button acts on it without taking the focus from the person's work.
		return maNoActivate
	case wmDpiChanged:
		if app != nil && app.cardWindow != nil && app.cardWindow.hwnd == hwnd {
			app.cardWindow.place()
		}
		return 0
	case wmClose:
		procShowWindow.Call(hwnd, swHide)
		return 0
	}
	return defProc(hwnd, msg, wp, lp)
}

// muteFor pauses notifications; zero resumes them.
func (a *App) muteFor(length time.Duration) {
	if length <= 0 {
		a.config.MutedUntil = 0
	} else {
		a.config.MutedUntil = time.Now().Add(length).Unix()
	}
	a.config.save()
	a.broadcastState()
	a.tray.refresh()
}

func (a *App) muted() bool { return a.config.MutedUntil > time.Now().Unix() }

// mutedUntil is when notifications come back, or 0 when they are on.
func mutedUntil(a *App) int64 {
	if a.muted() {
		return a.config.MutedUntil
	}
	return 0
}

// untilMorning is how long until 8 tomorrow morning, or this morning if it is still night.
func untilMorning(now time.Time) time.Duration {
	morning := time.Date(now.Year(), now.Month(), now.Day(), 8, 0, 0, 0, now.Location())
	if now.Hour() >= 5 {
		morning = morning.AddDate(0, 0, 1)
	}
	return morning.Sub(now)
}

// snoozed says whether this notice was put off, and forgets snoozes that ran out.
func (a *App) snoozed(key string) bool {
	now := time.Now().Unix()
	quiet := false
	for name, until := range a.config.Snoozed {
		if until <= now {
			delete(a.config.Snoozed, name)
		} else if name == key {
			quiet = true
		}
	}
	return quiet
}
