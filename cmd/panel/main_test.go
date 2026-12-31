package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

func TestAIHostTelemetryReadsOnlyFreshAgentReports(t *testing.T) {
	for _, tc := range []struct {
		name, mode, status string
		age                time.Duration
		wantReads          int
		current            bool
	}{
		{"direct", "direct", "", 0, 0, false},
		{"recent", "agent", "online", 10 * time.Second, 1, true},
		{"offline", "agent", "offline", 10 * time.Second, 1, false},
		{"stale", "agent", "online", agent.OfflineAfter + time.Second, 1, false},
		{"future", "agent", "online", -time.Minute, 1, false},
		{"malformed", "agent", "online", 0, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			lookup := func(ctx context.Context, id string) (agent.Record, error) {
				reads++
				if _, ok := ctx.Deadline(); !ok || id != "h1" {
					t.Fatal("missing budget or wrong host")
				}
				raw, _ := json.Marshal(monitoring.Sample{
					CapturedAt: time.Now().Add(-tc.age), CPU: monitoring.CPUSample{Usage: 36},
					Disk: []monitoring.DiskSample{{Mount: "/", Usage: 18}, {Mount: "/container", Filesystem: "overlay"}},
				})
				if tc.name == "malformed" {
					raw = []byte("{")
				}
				return agent.Record{HostID: id, Version: "1.0", Status: tc.status, LatestSample: raw}, nil
			}
			got := aiHostTelemetry(context.Background(), hosts.Host{ID: "h1", ConnectionMode: tc.mode}, lookup)
			if reads != tc.wantReads || strings.Contains(got, "current: capturedAt=") != tc.current ||
				strings.Contains(got, "cpu=36.0%") != tc.current || strings.Contains(got, "mount=/ usage=18.0%") != tc.current ||
				strings.Contains(got, "/container") || strings.Contains(got, "agent: status=") != (tc.mode == "agent") {
				t.Fatalf("reads=%d context=%q", reads, got)
			}
		})
	}
}

func TestParseDirectFileRootsKeepsHostScopedAbsoluteValuesForRuntimeValidation(t *testing.T) {
	roots := parseDirectFileRoots("linux=/srv/panel| /var/www ;windows=C:/panel;ignored;linux=/tmp")
	if len(roots["linux"]) != 3 || roots["linux"][0] != "/srv/panel" || roots["linux"][1] != "/var/www" || roots["linux"][2] != "/tmp" {
		t.Fatalf("linux roots = %#v", roots["linux"])
	}
	if len(roots["windows"]) != 1 || roots["windows"][0] != "C:/panel" {
		t.Fatalf("windows roots = %#v", roots["windows"])
	}
}

func TestAITraceLogsOnlyWhatMatters(t *testing.T) {
	for _, event := range []ai.TraceEvent{{Stage: "provider_request", ElapsedMS: 300}, {Stage: "done", ElapsedMS: 2000}, {Stage: "tool_execute", ElapsedMS: 40}} {
		if aiTraceWorthLogging(event) {
			t.Fatalf("routine stage logged: %+v", event)
		}
	}
	for _, event := range []ai.TraceEvent{{Stage: "error"}, {Stage: "provider_retry"}, {Stage: "summary_degraded"}, {Stage: "done", ElapsedMS: 20000}} {
		if !aiTraceWorthLogging(event) {
			t.Fatalf("stage not logged: %+v", event)
		}
	}
}
