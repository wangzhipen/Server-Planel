package ai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/mcp"
)

func delegationFixture(kind string) map[string]any {
	text := strings.Repeat("确认结果\n\"<>🚦", 250)
	if kind == "agents" {
		var rows []AgentResult
		for i := 0; i < 8; i++ {
			rows = append(rows, AgentResult{ID: fmt.Sprintf("agent-%02d", i), Agent: "general", Title: fmt.Sprintf("项目任务%d", i), Status: "done", Answer: text, ElapsedMS: 44, Tokens: 100, Tools: []string{"read"}, Worktree: &AgentWorktree{WorkspaceID: fmt.Sprintf("ws_%02d", i), Branch: fmt.Sprintf("feature/AI-%d", i), Root: "/srv/repo"}})
		}
		rows[7].Status, rows[7].Error = "failed", "测试未通过"
		return map[string]any{"agents": rows, "statusCounts": map[string]int{"done": 7, "failed": 1}, "total": 8, "tokens": 800, "tokenBudgetEach": 200}
	}
	var rows []FanoutResult
	for i := 0; i < 30; i++ {
		id := fmt.Sprintf("00000000-1111-2222-3333-%012d", i)
		rows = append(rows, FanoutResult{HostID: id, Status: "ok", Summary: text, Tokens: 100, ElapsedMS: 997})
	}
	rows[0].Status, rows[0].Issues = "issues", true
	rows[0].Changes = []FanoutProposal{
		{Tool: "fix", Arguments: map[string]any{"hostId": rows[0].HostID, "note": text, "password": "bad-value"}},
		{Tool: "restart", Arguments: map[string]any{"hostId": rows[0].HostID, "unit": "a"}},
	}
	rows[29].Status, rows[29].Error = "failed", "请求超时"
	return map[string]any{"hosts": rows, "statusCounts": map[string]int{"ok": 28, "issues": 1, "failed": 1}, "total": 30, "tokens": 3000, "tokenBudgetEach": 200}
}

func TestDelegationEvidenceKeepsEveryResult(t *testing.T) {
	for _, tc := range []struct {
		kind, id, text, last string
		n                    int
	}{
		{"agents", "id", "answer", "agent-07", 8},
		{"hosts", "hostId", "summary", "00000000-1111-2222-3333-000000000029", 30},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			source := mcp.FilterSensitive(delegationFixture(tc.kind)).(map[string]any)
			before, _ := marshalPlain(source)
			got := boundedToolResult(source, maxToolEvidence)
			encoded, _ := marshalPlain(got)
			after, _ := marshalPlain(source)
			if !bytes.Equal(before, after) {
				t.Fatal("changed the full result")
			}
			if len(encoded) > maxToolEvidence || !utf8.Valid(encoded) || bytes.Contains(encoded, []byte("bad-value")) || bytes.Contains(encoded, []byte("\\ufffd")) {
				t.Errorf("unsafe or oversized evidence (%d bytes)", len(encoded))
			}
			var result map[string]any
			if err := json.Unmarshal(encoded, &result); err != nil {
				t.Fatal(err)
			}
			rows, _ := result[tc.kind].([]any)
			if len(rows) != tc.n || result["truncated"] != true || result["complete"] != false || result["tokens"] != float64(tc.n*100) {
				t.Fatalf("got %d of %d rows, %d bytes", len(rows), tc.n, len(encoded))
			}
			for i, v := range rows {
				row := v.(map[string]any)
				prev := source[tc.kind].([]any)[i].(map[string]any)
				text, _ := row[tc.text].(string)
				if row[tc.id] != prev[tc.id] || row["status"] != prev["status"] || row["tokens"] != prev["tokens"] || row["truncated"] != true || row["error"] != prev["error"] || text == "" || !strings.HasPrefix(prev[tc.text].(string), text) {
					t.Fatalf("row %d missing details: %v", i, row)
				}
				if tc.kind == "agents" {
					tree, _ := row["worktree"].(map[string]any)
					if tree["workspaceId"] != fmt.Sprintf("ws_%02d", i) || tree["branch"] != fmt.Sprintf("feature/AI-%d", i) || row["title"] != prev["title"] {
						t.Fatalf("lost worktree or title: %v", row)
					}
				} else if i == 0 {
					changes, _ := row["proposedChanges"].([]any)
					if row["omittedChanges"] != float64(2-len(changes)) || len(changes) > 1 {
						t.Fatal("partial proposal", row)
					}
					for _, v := range changes {
						change := v.(map[string]any)
						if change["tool"] != "restart" || change["arguments"].(map[string]any)["unit"] != "a" {
							t.Fatal("truncated arguments", change)
						}
					}
				}
			}
			messages := []map[string]any{{"role": "tool", "content": string(encoded)}}
			for _, limit := range []int{1500, 400, 200, 200} {
				compactToolMessages(messages, limit)
				text := messages[0]["content"].(string)
				var old map[string]any
				if err := json.Unmarshal([]byte(text), &old); err != nil {
					t.Fatal(err)
				}
				counts, _ := old["statusCounts"].(map[string]any)
				if counts["failed"] != float64(1) || len(text) > limit || strings.Contains(text, "rerun") || strings.Contains(text, "preview") || (limit >= 400 && !strings.Contains(text, tc.last)) {
					t.Fatalf("lost batch evidence at %d: %s", limit, text)
				}
			}
			t.Logf("filtered %d bytes, bounded %d bytes, %d rows", len(before), len(encoded), len(rows))
		})
	}
}

func TestDelegationEvidenceDoesNotInventShorterIDs(t *testing.T) {
	src := mcp.FilterSensitive(delegationFixture("hosts")).(map[string]any)
	src["hosts"].([]any)[1].(map[string]any)["hostId"] = strings.Repeat("LONG-ID", 1500)
	result, _ := marshalPlain(boundedToolResult(src, maxToolEvidence))
	if bytes.Contains(result, []byte("LONG-ID")) || len(result) > maxToolEvidence || !bytes.Contains(result, []byte(`"failed":1`)) {
		t.Fatalf("unsafe identity fallback (%d bytes)", len(result))
	}
}

func BenchmarkDelegationEvidence(b *testing.B) {
	for _, kind := range []string{"hosts", "agents"} {
		b.Run(kind, func(b *testing.B) {
			src := mcp.FilterSensitive(delegationFixture(kind))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = boundedToolResult(src, maxToolEvidence)
			}
		})
	}
}
