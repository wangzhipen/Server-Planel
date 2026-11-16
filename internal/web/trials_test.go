package web

import (
	"context"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
)

func TestTrialItemsOnTheDutyCard(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	decided := now.Add(-time.Hour)
	old := now.Add(-30 * time.Hour)
	store := &trial.MemoryStore{}
	for _, item := range []trial.Trial{
		{ID: "w", Kind: "nginx_site", HostID: "h1", Object: "a.com", State: trial.Watching, StartedAt: now.Add(-2 * time.Minute), EndsAt: now.Add(8 * time.Minute)},
		{ID: "r", Kind: "nginx_site", HostID: "h1", Object: "b.com", State: trial.Reverted, StartedAt: decided, DecidedAt: &decided, DecidedBy: "system", VerdictReason: "5xx 升高"},
		{ID: "rh", Kind: "nginx_site", HostID: "h1", Object: "c.com", State: trial.Reverted, StartedAt: decided, DecidedAt: &decided, DecidedBy: "u1"},
		{ID: "u", Kind: "nginx_site", HostID: "h1", Object: "d.com", State: trial.Undecided, StartedAt: decided, DecidedAt: &decided, DecidedBy: "system"},
		{ID: "f", Kind: "nginx_site", HostID: "h1", Object: "e.com", State: trial.RevertFailed, StartedAt: decided, DecidedAt: &decided, DecidedBy: "system"},
		{ID: "k", Kind: "nginx_site", HostID: "h1", Object: "f.com", State: trial.Kept, ActorKind: trial.ActorAI, StartedAt: decided, DecidedAt: &decided, DecidedBy: "u1"},
		{ID: "ko", Kind: "nginx_site", HostID: "h1", Object: "g.com", State: trial.Kept, StartedAt: old.Add(-time.Hour), DecidedAt: &old, DecidedBy: "system"},
	} {
		if err := store.Create(context.Background(), item); err != nil {
			t.Fatal(err)
		}
	}
	items, err := trialItems(context.Background(), &trial.Service{Store: store}, func(id string) string { return "web-" + id }, now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]duty.Item{}
	for _, item := range items {
		got[item.Key] = item
	}
	if len(items) != 5 {
		t.Fatalf("items %+v", items)
	}
	watching := got["trial:w"]
	if watching.Group != duty.GroupWatching || watching.Params["minutes"] != "8" || watching.Params["host"] != "web-h1" || watching.Undo == nil {
		t.Fatalf("watching %+v", watching)
	}
	if item := got["trial-reverted:r"]; item.Group != duty.GroupDecide || item.Actor != duty.ActorSystem || item.Params["reason"] != "5xx 升高" {
		t.Fatalf("reverted %+v", item)
	}
	if _, ok := got["trial-reverted:rh"]; ok {
		t.Fatal("a revert a person made needs no decision")
	}
	if got["trial-undecided:u"].Group != duty.GroupDecide || got["trial-failed:f"].Level != "critical" {
		t.Fatalf("undecided/failed %+v", items)
	}
	if item := got["trial-kept:k"]; item.Group != duty.GroupHandled || item.Actor != duty.ActorAI {
		t.Fatalf("kept %+v", item)
	}
}
