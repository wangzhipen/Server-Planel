package ai

import (
	"context"
	"strings"
	"testing"
)

func TestSearchConversationsMatchesTitlesAndText(t *testing.T) {
	service, db := newTestService(t)
	ctx := context.Background()
	disk, err := service.CreateConversation(ctx, "u1", "web02 磁盘", "")
	if err != nil {
		t.Fatal(err)
	}
	nginx, _ := service.CreateConversation(ctx, "u1", "排查网站", "")
	other, _ := service.CreateConversation(ctx, "u2", "别人的 Nginx", "")
	for _, row := range [][]string{{"m1", nginx.ID, "assistant", "检查后发现 Nginx 的 upstream 超时 100% 了"}, {"m2", other.ID, "user", "nginx"}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO ai_messages (id,conversation_id,role,content,created_at) VALUES (?,?,?,?,?)`, row[0], row[1], row[2], row[3], "2026-12-14T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	found, err := service.SearchConversations(ctx, "u1", "NGINX", 10)
	if err != nil || len(found) != 1 || found[0].ID != nginx.ID || !strings.Contains(found[0].Match, "Nginx") {
		t.Fatalf("text search = %+v, %v", found, err)
	}
	if found, _ := service.SearchConversations(ctx, "u1", "磁盘", 10); len(found) != 1 || found[0].ID != disk.ID || found[0].Match != "" {
		t.Fatalf("title search = %+v", found)
	}
	if found, _ := service.SearchConversations(ctx, "u1", "0%", 10); len(found) != 1 {
		t.Fatalf("a literal %% should match only text with it: %+v", found)
	}
	if _, err := service.SearchConversations(ctx, "u1", "x", 10); err == nil {
		t.Fatal("one character searched")
	}
}
