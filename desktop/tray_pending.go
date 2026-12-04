//go:build windows

package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// "Waiting for me" in the tray menu (plan C-11): each panel's window lists
// what needs the user (alerts to acknowledge, AI changes and external AI
// actions to approve, Agent rollouts to cancel or carry on), each with its
// steps. A step picked in the menu goes back to that panel's window, which
// carries it out signed in and answers with pendingDone.

// trayPendingItem is one item as the page sent it.
type trayPendingItem struct {
	ID    string   `json:"id"`
	Kind  string   `json:"kind"`
	Title string   `json:"title"`
	Acts  []string `json:"acts"`
	panel string
}

const (
	trayPendingFirst = 3000
	trayPendingActs  = 8
	trayPendingLimit = 12
)

var (
	pendingID    = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,80}$`)
	pendingKinds = map[string]bool{"alert": true, "ai": true, "mcp": true, "rollout": true}
	// The steps the menu offers, in the order they are shown.
	pendingActs = []string{"approve", "ack", "retry", "reject", "cancel", "open"}
)

// cleanPending keeps the items the menu can show: a known kind, a plain id,
// known steps, and a title on one short line.
func cleanPending(items []trayPendingItem) []trayPendingItem {
	out := []trayPendingItem{}
	for _, item := range items {
		if len(out) == trayPendingLimit {
			break
		}
		if !pendingKinds[item.Kind] || !pendingID.MatchString(item.ID) {
			continue
		}
		acts := []string{}
		for _, act := range pendingActs {
			for _, asked := range item.Acts {
				if asked == act {
					acts = append(acts, act)
					break
				}
			}
		}
		if len(acts) == 0 {
			continue
		}
		title := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || r == '&' {
				// & would underline the next letter in a menu.
				return ' '
			}
			return r
		}, item.Title)
		if runes := []rune(strings.TrimSpace(title)); len(runes) > 80 {
			title = string(runes[:79]) + "…"
		}
		out = append(out, trayPendingItem{ID: item.ID, Kind: item.Kind, Title: strings.TrimSpace(title), Acts: acts})
	}
	return out
}

// clipRunes cuts text to limit characters, never inside one.
func clipRunes(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return string(runes)
}

// setPending is one panel's list.
func (t *Tray) setPending(panel string, items []trayPendingItem) {
	report := t.report(panel)
	report.pending = cleanPending(items)
	t.sum()
	t.refresh()
}

// pendingActLabel is the menu line for one step.
func pendingActLabel(kind, act string) string {
	switch act {
	case "approve":
		return app.t("批准", "Approve")
	case "ack":
		return app.t("确认告警", "Acknowledge")
	case "retry":
		return app.t("继续升级剩下的主机", "Upgrade the remaining hosts")
	case "reject":
		return app.t("拒绝", "Decline")
	case "cancel":
		return app.t("取消升级", "Cancel the upgrade")
	}
	if kind == "ai" {
		return app.t("在窗口里查看…", "Open in the window…")
	}
	return app.t("查看…", "Open…")
}

// addPendingMenu adds the "Waiting for me" submenu.
func (t *Tray) addPendingMenu(menu uintptr, items []trayPendingItem) {
	if len(items) == 0 {
		return
	}
	sub, _, _ := procCreatePopupMenu.Call()
	panel := ""
	for index, item := range items {
		if len(t.reports) > 1 && item.panel != panel {
			panel = item.panel
			if config := app.config.panel(panel); config != nil {
				procAppendMenuW.Call(sub, mfString|mfGrayed, 0, up(config.label()))
			}
		}
		steps, _, _ := procCreatePopupMenu.Call()
		for action, act := range item.Acts {
			procAppendMenuW.Call(steps, mfString, uintptr(trayPendingFirst+index*trayPendingActs+action), up(pendingActLabel(item.Kind, act)))
		}
		procAppendMenuW.Call(sub, mfPopup, steps, up(item.Title))
	}
	procAppendMenuW.Call(menu, mfPopup, sub, up(fmt.Sprintf(app.t("待我处理（%d）", "Waiting for me (%d)"), len(items))))
}

// trayPendingPick is the item and step one menu command stands for.
func trayPendingPick(items []trayPendingItem, command int) (trayPendingItem, string, bool) {
	if command < trayPendingFirst {
		return trayPendingItem{}, "", false
	}
	index, action := (command-trayPendingFirst)/trayPendingActs, (command-trayPendingFirst)%trayPendingActs
	if index >= len(items) || action >= len(items[index].Acts) {
		return trayPendingItem{}, "", false
	}
	return items[index], items[index].Acts[action], true
}

// runPending hands the step to the panel's window. Only open brings the
// window up; the other steps are done where the person is.
func (t *Tray) runPending(item trayPendingItem, act string) {
	var window *Window
	if act == "open" {
		window = app.showPanel(item.panel)
	} else if window = app.panelHome(item.panel); window == nil {
		window = app.showPanel(item.panel)
	}
	if window == nil || !window.ready {
		t.balloon("Server Panel", app.t("窗口还在打开，稍后再试一次。", "The window is still opening; try again in a moment."), niifInfo)
		return
	}
	window.emit(map[string]any{"t": "pendingAct", "id": item.ID, "kind": item.Kind, "act": act})
}
