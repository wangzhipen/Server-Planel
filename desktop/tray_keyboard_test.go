//go:build windows

package main

import "testing"

func TestTrayCommandActsOnceWithAndWithoutKeyboardSupport(t *testing.T) {
	cases := []struct {
		event    uint32
		keyboard bool
		want     string
	}{
		{wmLButtonUp, false, "toggle"},
		{wmRButtonUp, false, "menu"},
		{ninSelect, false, ""},
		{wmContextMenu, false, ""},
		// With version 3 a click arrives as both; only one is acted on.
		{wmLButtonUp, true, ""},
		{ninSelect, true, "toggle"},
		{ninKeySelect, true, "toggle"},
		{wmRButtonUp, true, ""},
		{wmContextMenu, true, "menu"},
		{ninBalloonUserClik, true, "balloon"},
		{ninBalloonUserClik, false, "balloon"},
		{0x0200, true, ""},
	}
	for _, item := range cases {
		if got := trayCommand(item.event, item.keyboard); got != item.want {
			t.Errorf("event %#x keyboard %v: %q, want %q", item.event, item.keyboard, got, item.want)
		}
	}
}
