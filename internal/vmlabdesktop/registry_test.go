package vmlabdesktop

import (
	"errors"
	"testing"
	"time"
)

func TestRegistryRoundTrip(t *testing.T) {
	registry := NewRegistry()
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	registry.now = func() time.Time { return now }
	computer := "0123456789abcdef"
	machine := Machine{ID: "0123456789ab", Name: "web\x07", Status: "stopped"}
	if _, err := registry.Report("u1", computer, "DESKTOP-1", "2.0.362", []Machine{machine}, nil); err != nil {
		t.Fatal(err)
	}
	if got := registry.List("u1", false); len(got) != 1 || !got[0].Online || got[0].Machines[0].Name != "web" {
		t.Fatalf("list: %+v", got)
	}
	if got := registry.List("u2", false); len(got) != 0 {
		t.Fatal("another user sees the computer")
	}
	if got := registry.List("u2", true); len(got) != 1 {
		t.Fatal("an admin does not see the computer")
	}
	if _, err := registry.Queue("u2", false, computer, machine.ID, "start"); !errors.Is(err, ErrDenied) {
		t.Fatalf("another user queued an action: %v", err)
	}
	if _, err := registry.Queue("u1", false, computer, machine.ID, "format"); !errors.Is(err, ErrInvalid) {
		t.Fatal("an unknown action was queued")
	}
	if _, err := registry.Queue("u1", false, computer, "ffffffffffff", "start"); !errors.Is(err, ErrNotFound) {
		t.Fatal("an action for an unknown machine was queued")
	}
	action, err := registry.Queue("u1", false, computer, machine.ID, "start")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := registry.Report("u1", computer, "DESKTOP-1", "2.0.362", []Machine{machine}, nil)
	if len(got) != 1 || got[0].ID != action.ID {
		t.Fatalf("the client was not handed the action: %+v", got)
	}
	if got, _ := registry.Report("u1", computer, "DESKTOP-1", "2.0.362", []Machine{machine}, []Result{{ID: action.ID, OK: false, Error: "no memory"}}); len(got) != 0 {
		t.Fatal("an action was handed out twice")
	}
	if state := registry.List("u1", false)[0].Actions[0]; state.State != "failed" || state.Error != "no memory" {
		t.Fatalf("result: %+v", state)
	}
	if _, err := registry.Report("u2", computer, "x", "", nil, nil); !errors.Is(err, ErrDenied) {
		t.Fatal("another user took over the computer")
	}

	// Offline: no reports for a minute; actions are refused, queued ones expire.
	pending, _ := registry.Queue("u1", false, computer, machine.ID, "reboot")
	now = now.Add(3 * time.Minute)
	if got := registry.List("u1", false)[0]; got.Online {
		t.Fatal("still online")
	}
	for _, item := range registry.List("u1", false)[0].Actions {
		if item.ID == pending.ID && item.State != "failed" {
			t.Fatalf("an uncollected action did not expire: %+v", item)
		}
	}
	if _, err := registry.Queue("u1", false, computer, machine.ID, "start"); !errors.Is(err, ErrOffline) {
		t.Fatalf("an offline computer took an action: %v", err)
	}
	now = now.Add(8 * 24 * time.Hour)
	if got := registry.List("u1", true); len(got) != 0 {
		t.Fatal("a computer gone for a week is still listed")
	}
}

func TestRegistryRejectsBadReports(t *testing.T) {
	registry := NewRegistry()
	if _, err := registry.Report("u1", "../x", "", "", nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("a bad computer id was taken")
	}
	if _, err := registry.Report("u1", "0123456789abcdef", "", "", []Machine{{ID: "nope"}}, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("a bad machine id was taken")
	}
	if _, err := registry.Report("", "0123456789abcdef", "", "", nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("a report without a user was taken")
	}
}

// Drill actions are for administrators; drill.delete reaches only a
// machine the same drill made, and the made machine comes back.
func TestDrillActions(t *testing.T) {
	registry := NewRegistry()
	computer := "0123456789abcdef"
	machines := []Machine{{ID: "aaaaaaaaaaaa", Name: "web"}, {ID: "bbbbbbbbbbbb", Name: "drill-x1", Drill: "drill-x1"}}
	if _, err := registry.Report("u1", computer, "PC", "2.1", machines, nil); err != nil {
		t.Fatal(err)
	}
	registry.SetStatus("u1", computer, Status{LabReady: true, DrillAllowed: true})
	if _, err := registry.QueueDrill("u1", false, computer, "", "drill.create", map[string]string{"drill": "drill-x2"}); err != ErrDenied {
		t.Fatalf("member: %v", err)
	}
	if _, err := registry.QueueDrill("admin", true, computer, "aaaaaaaaaaaa", "drill.delete", map[string]string{"drill": "drill-x1"}); err != ErrNotFound {
		t.Fatalf("deleting a machine no drill made: %v", err)
	}
	if _, err := registry.QueueDrill("admin", true, computer, "bbbbbbbbbbbb", "drill.delete", map[string]string{"drill": "drill-other"}); err != ErrNotFound {
		t.Fatalf("deleting another drill's machine: %v", err)
	}
	if _, err := registry.QueueDrill("admin", true, computer, "", "start", map[string]string{"drill": "d"}); err != ErrInvalid {
		t.Fatalf("power action as a drill action: %v", err)
	}
	action, err := registry.QueueDrill("admin", true, computer, "", "drill.create", map[string]string{"drill": "drill-x2", "family": "debian"})
	if err != nil {
		t.Fatal(err)
	}
	sent, _ := registry.Report("u1", computer, "PC", "2.1", machines, nil)
	if len(sent) != 1 || sent[0].Params["family"] != "debian" {
		t.Fatalf("sent: %+v", sent)
	}
	_, _ = registry.Report("u1", computer, "PC", "2.1", machines, []Result{{ID: action.ID, OK: true, MachineID: "cccccccccccc"}})
	got, ok := registry.Lookup(computer, action.ID)
	if !ok || got.State != "done" || got.Made != "cccccccccccc" {
		t.Fatalf("result: %+v", got)
	}
	if info, ok := registry.Computer(computer); !ok || !info.LabReady || !info.DrillAllowed {
		t.Fatalf("status: %+v", info)
	}
}
