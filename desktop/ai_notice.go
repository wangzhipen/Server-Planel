//go:build windows

package main

import (
	"regexp"
	"strconv"
	"strings"
)

// AI changes waiting for confirmation, in the notification card (plan CA7).
// The panel's page announces each new one; the card says what it does and to
// which host. For an L1/L2 change the card offers Approve and Decline, which
// go back to the page that announced it and are carried out there, in the
// signed-in session, as in the inbox. A high-risk (L3) change is only opened
// in the main window, where it is confirmed twice; the card never approves
// one, and the page and the panel refuse it too.

var waitingActionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

// cardDecision says whether a card button may act on a notice: only on an AI
// notice, and Approve only when it is not high risk.
func cardDecision(notice cardNotice, approve bool) bool {
	return notice.ai != "" && !(approve && notice.high)
}

// notifyAI announces one waiting AI change from w's panel.
func (a *App) notifyAI(w *Window, id, title, body, risk string) {
	if !waitingActionID.MatchString(id) || !a.config.Notify || a.muted() {
		return
	}
	high := strings.EqualFold(strings.TrimSpace(risk), "L3")
	// A locked client says something waits, not what, and decides nothing.
	locked := a.locked
	if locked {
		title, body = a.t("AI 有修改等你确认", "The AI has a change waiting for you"), a.t("解锁客户端后查看。", "Unlock the client to see it.")
	}
	ui(func() {
		if card := a.card(); card != nil {
			card.showAI(w, id, title, body, high, locked)
			a.flashIfAway(w)
			return
		}
		a.balloonNotice(w, title, body, "warning", "")
	})
}

// showAI adds an AI change to the card. It stays until it is dealt with.
func (c *Card) showAI(window *Window, id, title, body string, high, locked bool) {
	c.seq++
	key := strconv.Itoa(c.seq)
	waiting := id
	if locked {
		id = "" // nothing is decided on a locked client
	}
	c.notices[key] = cardNotice{window: window, ai: id, waiting: waiting, high: high}
	panel := ""
	if window != nil && window.panel != nil && len(c.app.config.Panels) > 1 {
		panel = window.panel.label()
	}
	c.send(map[string]any{"t": "notice", "id": key, "title": title, "body": body, "severity": "warning", "panel": panel,
		"canOpen": window != nil, "canDecide": window != nil && !locked, "high": high, "ai": true,
		"pinned": true, "dark": c.app.config.Theme.Dark, "lang": c.app.config.Lang})
}

// decide passes the card's Approve or Decline to the page that announced
// the change; its answer comes back with aiDecided.
func (c *Card) decide(id string, approve bool) {
	notice, ok := c.notices[id]
	if !ok || !cardDecision(notice, approve) {
		return
	}
	a := c.app
	ui(func() {
		if notice.window == nil || a.windows[notice.window.hwnd] != notice.window {
			c.send(map[string]any{"t": "noticeResult", "id": id, "ok": false, "text": a.t("面板窗口已关闭，请在客户端里处理", "The panel's window is closed; deal with it in the client")})
			return
		}
		notice.window.emit(map[string]any{"t": "aiDecide", "id": notice.ai, "approve": approve, "card": id})
	})
}

// decided is the page's answer for a card notice; only the window the
// notice came from can answer it.
func (c *Card) decided(w *Window, id string, ok bool, text string) {
	notice, found := c.notices[id]
	if !found || notice.ai == "" || notice.window != w {
		return
	}
	c.send(map[string]any{"t": "noticeResult", "id": id, "ok": ok, "text": truncateRunes(text, 200)})
}

// withdrawAI takes back the notices for a change that is no longer waiting:
// it was approved or declined in the page, expired, or ran (found in
// acceptance, r390, where a card stayed after the change was handled). Only
// the window that announced the change can withdraw it.
func (c *Card) withdrawAI(w *Window, id string) {
	if !waitingActionID.MatchString(id) {
		return
	}
	for key, notice := range c.notices {
		if notice.waiting == id && notice.window == w {
			delete(c.notices, key)
			c.send(map[string]any{"t": "noticeGone", "id": key})
		}
	}
}

// withdrawAlert takes back the card of an alert that stopped firing, so its
// Acknowledge button never acts on an alert that is over (C-02). Only the
// window that raised it can withdraw it.
func (c *Card) withdrawAlert(w *Window, ack string) {
	if ack == "" || len(ack) > 300 {
		return
	}
	for key, notice := range c.notices {
		if notice.ack == ack && notice.window == w {
			delete(c.notices, key)
			c.send(map[string]any{"t": "noticeGone", "id": key})
		}
	}
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return text
}
