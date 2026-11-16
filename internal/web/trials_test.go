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
		{ID: "fw", Kind: trial.KindHostTimed, HostID: "h1", Object: "firewall v3", State: trial.Kept, StartedAt: decided, DecidedAt: &decided, DecidedBy: "system"},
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
	if item := got["trial-kept:fw"]; item.Undo != nil || item.Actor != duty.ActorSystem {
		t.Fatalf("host-timed %+v", item)
	}
	if len(items) != 6 {
		t.Fatalf("items %+v", items)
	}
	watching := got["trial:w"]
	if watching.Group != duty.GroupWatching || watching.Params["minutes"] != "8" || watching.Params["host"] != "web-h1" || watching.Undo == nil || len(watching.Actions) != 1 || watching.Actions[0] != duty.ActionUndo {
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

func TestCountErrorsReadsTheLogsOwnZone(t *testing.T) {
	// 12:00–12:10 UTC is 20:00–20:10 at +0800.
	from := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	to := from.Add(10 * time.Minute)
	output := "[17/Nov/2026:20:01:00 +0800] 200\r\n" +
		"[17/Nov/2026:20:02:00 +0800] 502\n" +
		"[17/Nov/2026:20:03:00 +0800] 503\n" +
		"[17/Nov/2026:20:04:00 +0800] 404\n" +
		"[17/Nov/2026:19:59:00 +0800] 500\n" + // before the window
		"[17/Nov/2026:12:05:00 +0000] 500\n" + // same window, another zone
		"garbage line\n"
	total, failed := countErrors(output, from, to)
	if total != 5 || failed != 3 {
		t.Fatalf("total %d failed %d", total, failed)
	}
}
