package web

import (
	"context"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/remedy"
)

func TestDutyFixItemsPlaceRunsInTheirGroups(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	store := remedy.NewMemoryTrackStore()
	finished := now.Add(-time.Hour)
	for _, run := range []remedy.Run{
		{ID: "ok", EventID: "e1", RunbookID: "restart-service", Category: "service", HostID: "h1", Mode: remedy.RunAuto, Outcome: remedy.OutcomeVerified, StartedAt: finished, FinishedAt: &finished},
		{ID: "bad", EventID: "e2", RunbookID: "restart-service", Category: "service", HostID: "h1", Mode: remedy.RunAuto, Outcome: remedy.OutcomeFailed, StartedAt: finished, FinishedAt: &finished},
		{ID: "dry", EventID: "e3", RunbookID: "restart-service", Category: "service", HostID: "h1", Mode: remedy.RunDryRun, Outcome: remedy.OutcomeVerified, StartedAt: finished},
		{ID: "old", EventID: "e4", RunbookID: "restart-service", Category: "service", HostID: "h1", Mode: remedy.RunAuto, Outcome: remedy.OutcomeVerified, StartedAt: now.Add(-48 * time.Hour)},
		{ID: "manual", EventID: "e5", RunbookID: "restart-service", Category: "service", HostID: "h1", Mode: "manual", Outcome: remedy.OutcomeFailed, StartedAt: finished},
	} {
		if err := store.SaveRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	_ = store.AddLadder(ctx, remedy.LadderEntry{ID: "l1", Category: "disk", From: "auto", To: "suggest", By: "boss", At: now.Add(-3 * time.Hour)})
	_ = store.AddLadder(ctx, remedy.LadderEntry{ID: "l2", Category: "service", From: "auto", To: "suggest", Reason: remedy.ReasonAutoFailed, By: remedy.PolicyActor, At: now.Add(-2 * time.Hour)})
	_ = store.AddLadder(ctx, remedy.LadderEntry{ID: "l3", Category: "disk", From: "auto", To: "suggest", By: remedy.PolicyActor, At: now.Add(-4 * time.Hour)})
	items, err := fixItems(ctx, &remedy.Service{Record: store}, now, func(id string) string { return "/alerts?event=" + id })
	if err != nil {
		t.Fatal(err)
	}
	groups := map[string]string{}
	for _, item := range items {
		groups[item.Key] = item.Group
	}
	want := map[string]string{"fix-verified:ok": duty.GroupHandled, "fix-problem:bad": duty.GroupDecide, "dry-run:dry": duty.GroupWatching, "ladder-demoted:l2": duty.GroupDecide}
	for key, group := range want {
		if groups[key] != group {
			t.Errorf("%s in %q, want %q (all: %v)", key, groups[key], group, groups)
		}
	}
	// Too old, a manual run, and a demotion a person already overrode with
	// a later change are not on the card.
	for _, key := range []string{"fix-verified:old", "fix-problem:manual", "ladder-demoted:l3"} {
		if _, ok := groups[key]; ok {
			t.Errorf("%s should not be listed", key)
		}
	}
}

func TestNewDutyWithoutServicesIsEmpty(t *testing.T) {
	service := newDuty(&Services{})
	feed, err := service.Feed(context.Background(), duty.Viewer{UserID: "u", Role: "admin"})
	if err != nil || len(feed.Groups) != 3 || len(feed.Unread) != 0 {
		t.Fatalf("feed = %+v, %v", feed, err)
	}
}
