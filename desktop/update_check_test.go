//go:build windows

package main

import (
	"testing"
	"time"
)

// Coming back to the window checks for a new version, but not again within
// a minute of the last check.
func TestCheckSoonSkipsARecentCheck(t *testing.T) {
	u := newUpdater()
	u.lastCheck = time.Now()
	u.checkSoon()
	select {
	case <-u.kick:
		t.Fatal("a check a moment ago should not be repeated")
	default:
	}
	u.lastCheck = time.Now().Add(-2 * updateCheckGap)
	u.checkSoon()
	select {
	case <-u.kick:
	default:
		t.Fatal("an old check should be followed by a new one")
	}
}

func TestEachVersionIsAnnouncedOnce(t *testing.T) {
	u := newUpdater()
	if !u.shouldAnnounce("2.0.348") || u.shouldAnnounce("2.0.348") {
		t.Fatal("2.0.348 should be announced exactly once")
	}
	if !u.shouldAnnounce("2.0.349") || u.shouldAnnounce("") {
		t.Fatal("a later version is announced; nothing is announced for no version")
	}
}
