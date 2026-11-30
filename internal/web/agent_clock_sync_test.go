package web

import (
	"context"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
)

func TestUnsyncedClockAlerts(t *testing.T) {
	ctx := context.Background()
	hub := &alerthub.Hub{Store: alerthub.NewMemoryStore()}
	clocks := &clockSkews{firing: map[string]bool{}}
	yes, no := true, false
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	open := func() bool {
		_, found, err := hub.Store.Active(ctx, "clock", clockSyncKey+"h1")
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	for _, step := range []struct {
		synced *bool
		after  time.Duration
		open   bool
	}{
		{&no, 0, false},
		{&no, time.Hour, false},
		{nil, 3 * time.Hour, false},
		{&no, 2 * time.Hour, true},
		{&no, 4 * time.Hour, true},
		{&yes, 5 * time.Hour, false},
		{&no, 6 * time.Hour, false},
		{&no, 9 * time.Hour, true},
	} {
		clocks.observeSync(hub, "h1", "web01", step.synced, at.Add(step.after))
		if open() != step.open {
			t.Fatalf("after %s: open=%v", step.after, open())
		}
	}
	if !clocks.stillOff(clockSyncKey+"h1") || !clocks.stillOff(clockSyncKey+"unknown") {
		t.Fatal("the reconcile must keep a running alert")
	}
	// A restarted panel closes the alert of a host that is in sync again.
	fresh := &clockSkews{firing: map[string]bool{}}
	fresh.observeSync(hub, "h1", "web01", &yes, at)
	if open() || fresh.stillOff(clockSyncKey+"h1") {
		t.Fatal("left open")
	}
}
