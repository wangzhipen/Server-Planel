//go:build windows

package main

import (
	"strings"
	"testing"
)

func TestTrayPendingKeepsOnlyWhatTheMenuCanShow(t *testing.T) {
	items := cleanPending([]trayPendingItem{
		{ID: "a1", Kind: "alert", Title: "CPU & 内存\n高", Acts: []string{"open", "ack", "format-disk"}},
		{ID: "bad id", Kind: "alert", Title: "x", Acts: []string{"ack"}},
		{ID: "x1", Kind: "shell", Title: "x", Acts: []string{"open"}},
		{ID: "w1", Kind: "ai", Title: strings.Repeat("长", 120), Acts: []string{"reject", "approve"}},
		{ID: "r1", Kind: "rollout", Title: "升级", Acts: []string{"nothing"}},
	})
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	if items[0].Title != "CPU   内存 高" || strings.Join(items[0].Acts, ",") != "ack,open" {
		t.Errorf("alert = %+v", items[0])
	}
	if got := []rune(items[1].Title); len(got) != 80 || got[79] != '…' {
		t.Errorf("long title %q", items[1].Title)
	}
	// Steps come in the menu's order, approve first.
	if strings.Join(items[1].Acts, ",") != "approve,reject" {
		t.Errorf("acts = %v", items[1].Acts)
	}
	many := make([]trayPendingItem, 30)
	for index := range many {
		many[index] = trayPendingItem{ID: "a" + strings.Repeat("1", index+1), Kind: "alert", Title: "t", Acts: []string{"ack"}}
	}
	if got := cleanPending(many); len(got) != trayPendingLimit {
		t.Errorf("%d items kept", len(got))
	}
}

func TestTrayPendingCommands(t *testing.T) {
	items := []trayPendingItem{
		{ID: "w1", Kind: "ai", Acts: []string{"approve", "reject", "open"}},
		{ID: "a1", Kind: "alert", Acts: []string{"ack", "open"}},
	}
	if item, act, ok := trayPendingPick(items, trayPendingFirst+trayPendingActs+0); !ok || item.ID != "a1" || act != "ack" {
		t.Errorf("got %+v %q %v", item, act, ok)
	}
	if item, act, ok := trayPendingPick(items, trayPendingFirst+1); !ok || item.ID != "w1" || act != "reject" {
		t.Errorf("got %+v %q %v", item, act, ok)
	}
	for _, command := range []int{0, trayShow, trayHostFirst + 5, trayPendingFirst + 3, trayPendingFirst + 2*trayPendingActs} {
		if _, _, ok := trayPendingPick(items, command); ok {
			t.Errorf("command %d picked an item", command)
		}
	}
	// The host commands stay below the pending ones.
	if trayHostFirst+trayHostLimit*trayHostActions > trayPendingFirst {
		t.Error("host and pending commands overlap")
	}
}

func TestTrayPendingSumsPanels(t *testing.T) {
	tray := &Tray{}
	tray.report("p1").pending = []trayPendingItem{{ID: "a", Kind: "alert", Acts: []string{"ack"}}}
	tray.report("p2").pending = []trayPendingItem{{ID: "b", Kind: "ai", Acts: []string{"open"}}}
	tray.sum()
	if len(tray.pending) != 2 || tray.pending[0].panel != "p1" || tray.pending[1].panel != "p2" {
		t.Errorf("pending = %+v", tray.pending)
	}
	if clipRunes("  一二三四五  ", 3) != "一二…" {
		t.Errorf("clip = %q", clipRunes("一二三四五", 3))
	}
}
