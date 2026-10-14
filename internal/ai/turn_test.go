package ai

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDropLastTurnReplacesOnlyARepeatedQuestion(t *testing.T) {
	db := streamTestDB(t)
	service := NewService(db, Config{})
	ctx := context.Background()
	conversation, err := service.CreateConversation(ctx, "u1", "t", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []Message{{Role: "user", Content: "why"}, {Role: "assistant", Content: "first answer"}, {Role: "user", Content: "why"}, {Role: "tool", Content: "{}"}, {Role: "assistant", Content: "second answer"}} {
		if _, err := addMessage(ctx, db, "u1", conversation.ID, item); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	dropLastTurn(ctx, db, "u1", conversation.ID, "something else")
	if rows, _ := listMessages(ctx, db, "u1", conversation.ID, 50, 0); len(rows) != 5 {
		t.Fatalf("a different question must not drop anything, have %d rows", len(rows))
	}
	dropLastTurn(ctx, db, "u2", conversation.ID, "why")
	if rows, _ := listMessages(ctx, db, "u1", conversation.ID, 50, 0); len(rows) != 5 {
		t.Fatalf("another user must not drop anything, have %d rows", len(rows))
	}
	dropLastTurn(ctx, db, "u1", conversation.ID, "why")
	rows, _ := listMessages(ctx, db, "u1", conversation.ID, 50, 0)
	if len(rows) != 2 || rows[1].Content != "first answer" {
		t.Fatalf("only the last turn should go, have %+v", rows)
	}
}

func TestMCPPlanSummaryShowsWhatChanges(t *testing.T) {
	summary := mcpPlanSummary("file.write", map[string]any{"path": "/root/1.txt", "data": "", "confirm": true})
	if !strings.HasPrefix(summary, "file.write /root/1.txt") || !strings.Contains(summary, "空文件") || strings.Contains(summary, "confirm") {
		t.Fatalf("summary = %q", summary)
	}
	long := mcpPlanSummary("file.write", map[string]any{"path": "/tmp/x", "data": strings.Repeat("a", 1000)})
	if !strings.Contains(long, "共 1000 字符") {
		t.Fatalf("long content should be cut: %q", long)
	}
}
