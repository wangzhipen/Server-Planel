package api

import (
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

func TestMCPCallStatsGroupsToolsTokensAndReasons(t *testing.T) {
	at := time.Date(2026, 11, 9, 8, 0, 0, 0, time.UTC)
	call := func(tool, token, outcome, failure string, ms int, minutes int) audit.Event {
		started := at.Add(time.Duration(minutes) * time.Minute)
		completed := started.Add(time.Duration(ms) * time.Millisecond)
		message := "MCP token " + token + " [tok-" + token + "] from 10.0.0.9"
		if failure != "" {
			message += " — error: " + failure
		}
		return audit.Event{Action: "mcp.server.call", Target: tool, Outcome: outcome, Message: message, StartedAt: &started, CompletedAt: &completed, CreatedAt: completed}
	}
	events := []audit.Event{
		call("host_metrics", "cursor", "success", "", 100, 5),
		call("host_metrics", "cursor", "success", "", 300, 4),
		call("host_service_logs", "cursor", "failed", "host host-6f8db80c-77ac-45cd-a427-19755db8ec68 is offline", 50, 3),
		call("host_metrics", "claude", "failed", "host host-11111111-2222-3333-4444-555555555555 is offline", 2000, 2),
		call("host_exec", "claude", "failed", "", 10, 1),
		{Action: "mcp.server.limited", Target: "claude", Outcome: "failed", Message: "MCP token claude [tok-claude] from 10.0.0.9 held back at 60 requests a minute", CreatedAt: at},
		{Action: "mcp.server.denied", Target: "cursor", Outcome: "failed", Message: "MCP token cursor [tok-cursor] used from 1.2.3.4, outside its allowed addresses", CreatedAt: at.Add(10 * time.Minute)},
	}
	stats := mcpCallStats(events)
	if stats.Calls != 5 || stats.Failed != 3 || stats.Limited != 1 || stats.Denied != 1 || stats.Since == nil || !stats.Since.Equal(at) {
		t.Fatalf("totals = %+v", stats)
	}
	if first := stats.Tools[0]; first.Tool != "host_metrics" || first.Calls != 3 || first.Failed != 1 || first.MaxMs != 2000 || first.AvgMs != 800 {
		t.Fatalf("tools = %+v", stats.Tools)
	}
	if first := stats.Reasons[0]; first.Reason != "host # is offline" || first.Count != 2 || len(first.Tools) != 2 {
		t.Fatalf("reasons = %+v", stats.Reasons)
	}
	if stats.Reasons[1].Reason != "unrecorded" {
		t.Fatalf("reasons = %+v", stats.Reasons)
	}
	byToken := map[string]MCPTokenStats{}
	for _, token := range stats.Tokens {
		byToken[token.Token] = token
	}
	if byToken["claude"].Calls != 2 || byToken["claude"].Limited != 1 || byToken["cursor"].Denied != 1 || byToken["cursor"].Failed != 1 {
		t.Fatalf("tokens = %+v", stats.Tokens)
	}
}
