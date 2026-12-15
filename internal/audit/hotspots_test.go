package audit

import (
	"testing"
	"time"
)

func TestSummariseHotspotsGroupsOneProblem(t *testing.T) {
	now := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	events := []Event{
		{Action: "api.v8.request", Target: "/api/v8/ide/workspaces/ws_aa2823e0fbe6cdba/git", Outcome: "failed", Username: "dapeng", Message: "POST /api/v8/ide/workspaces/ws_aa2823e0fbe6cdba/git → 400 needs Git for Windows", CreatedAt: now},
		{Action: "api.v8.request", Target: "/api/v8/ide/workspaces/ws_41e6846bffbac74e/git", Outcome: "failed", Username: "dapeng", Message: "POST /api/v8/ide/workspaces/ws_41e6846bffbac74e/git → 400 needs Git for Windows", CreatedAt: now.Add(time.Minute)},
		{Action: "host_operation.exec.powershell", HostID: "h1", Outcome: "failed", Message: "exec powershell failed", CreatedAt: now.Add(-time.Hour)},
		{Action: "host_operation.exec.powershell", HostID: "h1", Outcome: "failed", Message: "exec powershell failed", CreatedAt: now.Add(-2 * time.Hour)},
		{Action: "host_operation.exec.powershell", HostID: "h1", Outcome: "failed", Message: "exec powershell failed", CreatedAt: now.Add(-3 * time.Hour)},
		{Action: "ai.host_exec", HostID: "h2", Outcome: "failed", Username: "dapeng", Message: "exit=127 transport=agent-exec duration=252ms", CreatedAt: now},
		{Action: "ai.host_exec", HostID: "h2", Outcome: "failed", Username: "dapeng", Message: "exit=127 transport=agent-exec duration=31ms", CreatedAt: now},
		{Action: "file.write", Outcome: "success", CreatedAt: now},
	}
	got := SummariseHotspots(events, 7, func(id string) string { return map[string]string{"h1": "window-10-home", "h2": "web02"}[id] })
	if got.Failed != 7 || got.Kinds != 3 {
		t.Fatalf("failed=%d kinds=%d, want 7 and 3: %+v", got.Failed, got.Kinds, got.Items)
	}
	top := got.Items[0]
	if top.Action != "host_operation.exec.powershell" || top.Count != 3 || !top.Background || len(top.Hosts) != 1 || top.Hosts[0] != "window-10-home" {
		t.Fatalf("top = %+v", top)
	}
	if !top.First.Equal(now.Add(-3*time.Hour)) || !top.Last.Equal(now.Add(-time.Hour)) {
		t.Fatalf("first/last = %v %v", top.First, top.Last)
	}
	for _, item := range got.Items {
		if item.Action == "api.v8.request" && (item.Count != 2 || item.Reason != "400 needs Git for Windows" || item.Background) {
			t.Fatalf("workspace IDs were not folded: %+v", item)
		}
		if item.Action == "ai.host_exec" && item.Count != 2 {
			t.Fatalf("timings were not folded: %+v", item)
		}
	}
}
