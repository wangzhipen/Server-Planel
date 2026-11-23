//go:build windows

package main

import "testing"

// The card never approves a high-risk change; it can decline one, and it can
// approve or decline an L1/L2 change. A plain notice decides nothing.
func TestCardDecidesOnlyWhatItMay(t *testing.T) {
	cases := []struct {
		notice  cardNotice
		approve bool
		want    bool
	}{
		{cardNotice{ai: "act_1"}, true, true},
		{cardNotice{ai: "act_1"}, false, true},
		{cardNotice{ai: "act_1", high: true}, true, false},
		{cardNotice{ai: "act_1", high: true}, false, true},
		{cardNotice{ack: "alert-1"}, true, false},
		{cardNotice{}, false, false},
	}
	for _, item := range cases {
		if got := cardDecision(item.notice, item.approve); got != item.want {
			t.Errorf("%+v approve=%v: %v", item.notice, item.approve, got)
		}
	}
}

// Only the window that announced a change can answer for its card notice,
// and a locked client's notice cannot be decided at all.
func TestCardAnswersComeOnlyFromTheAnnouncingWindow(t *testing.T) {
	a, _ := consentFixture(t, true)
	prod := &Window{app: a, id: "main", panelID: "p1"}
	other := &Window{app: a, id: "p2x", panelID: "p2"}
	card := &Card{app: a, notices: map[string]cardNotice{}}
	card.showAI(prod, "act_0123", "AI 等你确认：重启服务 nginx", "主机：web01", false, false)
	card.showAI(prod, "act_4567", "AI 有修改等你确认", "", false, true)
	if card.notices["2"].ai != "" {
		t.Fatal("a locked client's notice can be decided")
	}
	card.decided(other, "1", true, "已执行")
	card.decided(prod, "9", true, "已执行")
	before := len(card.waiting)
	card.decided(prod, "1", true, "已执行")
	if len(card.waiting) != before+1 || card.waiting[len(card.waiting)-1]["t"] != "noticeResult" {
		t.Fatalf("answers %v", card.waiting)
	}
	if before != 2 {
		t.Fatalf("another window's answer reached the card: %d events before", before)
	}
	shown := card.waiting[0]
	if shown["canDecide"] != true || shown["high"] != false || shown["pinned"] != true {
		t.Fatalf("notice %v", shown)
	}
	if card.waiting[1]["canDecide"] != false {
		t.Fatal("a locked client's card offered a decision")
	}
}

func TestAINoticeIDsAreChecked(t *testing.T) {
	for _, bad := range []string{"", "../x", "a b", "act_1;rm", string(make([]byte, 81))} {
		if waitingActionID.MatchString(bad) {
			t.Fatalf("accepted %q", bad)
		}
	}
	if !waitingActionID.MatchString("act_0a1b2c3d4e5f60718") {
		t.Fatal("refused a real id")
	}
}

// A card stayed after its change was approved in the page (found in
// acceptance, r390). The announcing window withdraws it, also on a locked
// client; another window cannot, and a bad id does nothing.
func TestHandledChangesLeaveTheCard(t *testing.T) {
	a, _ := consentFixture(t, true)
	prod := &Window{app: a, id: "main", panelID: "p1"}
	other := &Window{app: a, id: "p2x", panelID: "p2"}
	card := &Card{app: a, notices: map[string]cardNotice{}}
	card.showAI(prod, "act_1", "AI 等你确认", "", false, false)
	card.showAI(prod, "act_2", "AI 有修改等你确认", "", false, true)
	card.withdrawAI(other, "act_1")
	card.withdrawAI(prod, "../x")
	if len(card.notices) != 2 {
		t.Fatalf("withdrawn by the wrong window or a bad id: %v", card.notices)
	}
	card.withdrawAI(prod, "act_1")
	card.withdrawAI(prod, "act_2")
	if len(card.notices) != 0 {
		t.Fatalf("still showing %v", card.notices)
	}
	last := card.waiting[len(card.waiting)-2:]
	if last[0]["t"] != "noticeGone" || last[0]["id"] != "1" || last[1]["id"] != "2" {
		t.Fatalf("events %v", last)
	}
}

// The page saying it shows nothing before the first notice reaches it keeps
// that notice; a notice the page received and dropped is forgotten (found in
// acceptance, r423, where the first card after a start ignored its buttons).
func TestCardForgetsOnlyNoticesThePageDropped(t *testing.T) {
	c := &Card{notices: map[string]cardNotice{"1": {ai: "act_1"}}}
	c.forget(nil, 0)
	if _, ok := c.notices["1"]; !ok {
		t.Fatal("a notice on its way to a new page was forgotten")
	}
	c.notices["2"] = cardNotice{ai: "act_2"}
	c.notices["3"] = cardNotice{ai: "act_3"}
	c.forget([]string{"2"}, 2)
	if _, ok := c.notices["1"]; ok {
		t.Fatal("a dropped notice was kept")
	}
	if _, ok := c.notices["2"]; !ok {
		t.Fatal("a shown notice was forgotten")
	}
	if _, ok := c.notices["3"]; !ok {
		t.Fatal("a notice newer than the page's newest was forgotten")
	}
}
