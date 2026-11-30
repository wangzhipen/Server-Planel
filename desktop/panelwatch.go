//go:build windows

package main

import (
	"errors"
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Telling the person that a panel stopped answering. The panel's own alerts
// cannot arrive when its server is down, so the client watches from outside,
// also on the sign-in screen and with every window hidden. A restart or an
// update is over in a minute or two and is not worth a notice.

const (
	watchEvery     = 30 * time.Second
	watchDownAfter = 3 * time.Minute
	watchAgain     = 6 * time.Hour // reminded while it stays down
)

// What a check found.
const (
	watchUp      = ""
	watchOffline = "offline" // this computer has no network
	watchStopped = "stopped" // the server answers, the panel's port does not
	watchError   = "error"   // the panel answers with an error
	watchCert    = "certificate"
	watchSilent  = "silent" // nothing answers
)

// panelWatch is one panel's outage.
type panelWatch struct {
	last  time.Time // the last check
	since time.Time // of the first failed one
	told  time.Time
}

type watchNotice struct {
	kind string // what was found, or "back"
	gone time.Duration
}

// step takes a check's result and says what to tell, if anything.
func (w *panelWatch) step(now time.Time, found string) *watchNotice {
	// Asleep, or the clock was moved: what was before says nothing now.
	if !w.last.IsZero() && (now.Sub(w.last) > 4*watchEvery || now.Before(w.last)) && w.told.IsZero() {
		w.since = time.Time{}
	}
	w.last = now
	if found == watchUp {
		told, since := w.told, w.since
		w.told, w.since = time.Time{}, time.Time{}
		if !told.IsZero() {
			return &watchNotice{"back", now.Sub(since)}
		}
		return nil
	}
	// Windows itself shows that there is no network; the panel may be fine.
	if found == watchOffline {
		if w.told.IsZero() {
			w.since = time.Time{}
		}
		return nil
	}
	if w.since.IsZero() {
		w.since = now
	}
	if now.Sub(w.since) < watchDownAfter || (!w.told.IsZero() && now.Sub(w.told) < watchAgain) {
		return nil
	}
	w.told = now
	return &watchNotice{found, now.Sub(w.since)}
}

// watchFound names a check's result.
func watchFound(online bool, code string, err error, connected bool) string {
	switch {
	case online:
		return watchUp
	case !connected:
		return watchOffline
	case code == "certificate":
		return watchCert
	case errors.Is(err, syscall.Errno(windows.WSAECONNREFUSED)):
		return watchStopped
	case err != nil:
		return watchSilent
	}
	return watchError
}

var procGetNetworkConnectivityHint = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetNetworkConnectivityHint")

// networkConnected reports whether this computer has a network at all. A
// panel in the local network needs no Internet, so local access counts.
func networkConnected() bool {
	// NL_NETWORK_CONNECTIVITY_HINT: level, cost, three booleans.
	var hint struct {
		Level, Cost int32
		Flags       [4]byte
	}
	if procGetNetworkConnectivityHint.Find() != nil {
		return true // before Windows 10 2004
	}
	if r, _, _ := procGetNetworkConnectivityHint.Call(uintptr(unsafe.Pointer(&hint))); r != 0 {
		return true
	}
	return hint.Level != 1 // NetworkConnectivityLevelHintNone
}

// watchPanels checks every open panel for the life of the client.
func (a *App) watchPanels(gateways func() []*Gateway) {
	watches := map[string]*panelWatch{}
	for {
		time.Sleep(watchEvery)
		for _, gateway := range gateways() {
			if !gateway.hasPanel {
				continue
			}
			check := gateway.checkPanel()
			<-check.done
			online, _ := check.result["online"].(bool)
			code, _ := check.result["code"].(string)
			found := watchFound(online, code, check.err, networkConnected())
			watch := watches[gateway.panel.ID]
			if watch == nil {
				watch = &panelWatch{}
				watches[gateway.panel.ID] = watch
			}
			notice := watch.step(time.Now(), found)
			if notice == nil {
				continue
			}
			logf("panel %s: %s after %s", gateway.panel.ID, notice.kind, notice.gone.Round(time.Second))
			id := gateway.panel.ID
			ui(func() {
				// Quitting, or the panel was closed or removed meanwhile.
				window := a.panelWindow(id)
				if a.quitting || a.gateways[id] == nil || (window == nil && !gateway.hasSession()) {
					return
				}
				title, body, severity := a.watchText(notice)
				if window == nil {
					// No window shows this panel: the card cannot name it.
					title = gateway.panel.label() + " · " + title
					window = a.primary()
				}
				if window == nil {
					a.tray.balloon(title, body, niifWarning)
					return
				}
				a.notify(window, title, body, severity, "", "panel-down:"+id)
			})
		}
	}
}

// panelWindow is a window that shows the panel.
func (a *App) panelWindow(panelID string) *Window {
	for _, window := range a.order {
		if window.panelID == panelID {
			return window
		}
	}
	return nil
}

func (a *App) watchText(notice *watchNotice) (title, body, severity string) {
	minutes := int(notice.gone.Round(time.Minute) / time.Minute)
	minutes = max(minutes, 1)
	if notice.kind == "back" {
		return a.t("面板已恢复", "The panel is back"),
			fmt.Sprintf(a.t("中断了约 %d 分钟，期间的告警可以在告警页查看。", "It was away for about %d minutes. Look at the alerts page for what happened meanwhile."), minutes), "info"
	}
	title = a.t("面板连不上", "The panel cannot be reached")
	switch notice.kind {
	case watchStopped:
		body = fmt.Sprintf(a.t("服务器有响应，但面板程序没有在运行（已 %d 分钟）。", "The server answers but the panel is not running (%d minutes now)."), minutes)
	case watchError:
		body = fmt.Sprintf(a.t("面板在运行但返回错误（已 %d 分钟），可能是数据库出了问题。", "The panel runs but answers with an error (%d minutes now); its database may have a problem."), minutes)
	case watchCert:
		body = fmt.Sprintf(a.t("面板的 HTTPS 证书有问题（已 %d 分钟），客户端没有连接。", "The panel's HTTPS certificate has a problem (%d minutes now), so the client does not connect."), minutes)
	default:
		body = fmt.Sprintf(a.t("这台电脑的网络正常，但服务器没有响应（已 %d 分钟）：可能关机、断网或被防火墙拦截。", "This computer's network works but the server does not answer (%d minutes now): it may be off, disconnected or blocked by a firewall."), minutes)
	}
	return title, body + a.t("恢复前收不到告警，恢复后会告诉你。", " Alerts cannot arrive until it is back; you will be told when it is."), "error"
}
