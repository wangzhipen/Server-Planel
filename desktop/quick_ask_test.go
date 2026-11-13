//go:build windows

package main

import "testing"

func TestQuickAskWindowsAreSmallAndNotKept(t *testing.T) {
	for id, want := range map[string]bool{"q1731000000000": true, "quick": false, "q": false, "main": false, "m123": false, "w123": false} {
		if got := (&Window{id: id}).quick(); got != want {
			t.Errorf("%q quick %v", id, got)
		}
	}
	if !(&Window{id: "q1"}).small() || !(&Window{id: "m1"}).small() || (&Window{id: "main"}).small() {
		t.Fatal("small windows are the mini monitor and quick ask")
	}
	if keptWindowID.MatchString("q1731000000000") {
		t.Fatal("the quick-ask window came back after a restart")
	}
}

// Only the quick-ask window hands a conversation to the main window, and only
// a conversation id: a page elsewhere cannot steer the main window with it.
func TestOnlyTheQuickWindowContinuesInMain(t *testing.T) {
	quick := &Window{id: "q1"}
	if !quick.mayContinue("c_8f3a-1") || !quick.mayContinue("") {
		t.Fatal("the quick window could not hand over its conversation")
	}
	for _, bad := range []string{"../settings", "c1?x=1", "<script>", "a b", string(make([]byte, 81))} {
		if quick.mayContinue(bad) {
			t.Fatalf("accepted %q", bad)
		}
	}
	for _, id := range []string{"main", "d1", "m1", "w1"} {
		if (&Window{id: id}).mayContinue("c1") {
			t.Fatalf("window %s handed over a conversation", id)
		}
	}
}
