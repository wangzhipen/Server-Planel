package audit

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func TestIsSensitive(t *testing.T) {
	for action, want := range map[string]bool{
		"host_operation.files.delete": true, "user.create": true, "account.api_token.create": true,
		"settings.https.update": true, "security.guard.close": true, "backup.restore": true,
		"ai.host_exec": true, "Security.Policy.Save": true,
		"service.restart": false, "auth.login": false, "file.agent.list": false, "username.view": false,
	} {
		if IsSensitive(action) != want {
			t.Fatalf("%s: want %v", action, want)
		}
	}
	if !likeMatch("%a%b", "xaxb") || likeMatch("a%", "ba") || !likeMatch("abc", "abc") || likeMatch("abc", "abcd") {
		t.Fatal("likeMatch")
	}
}

func TestSensitiveFilterAndSummary(t *testing.T) {
	db, err := migration.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(NewSQLiteStore(db.Database()))
	now := time.Now().UTC()
	for _, event := range []Event{
		{ID: "1", UserID: "alice", Action: "service.restart", Outcome: "success", CreatedAt: now},
		{ID: "2", UserID: "alice", Action: "host_operation.files.delete", Target: "/etc/x", Outcome: "success", CreatedAt: now},
		{ID: "3", UserID: "bob", Action: "settings.https.update", Outcome: "success", CreatedAt: now},
	} {
		if err := service.Record(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
	items, err := service.List(context.Background(), Filter{Sensitive: true})
	if err != nil || len(items) != 2 {
		t.Fatalf("sensitive list: %v %v", items, err)
	}
	summary, err := service.Summary(context.Background(), Filter{})
	if err != nil || summary.Total != 3 || summary.Sensitive != 2 {
		t.Fatalf("summary: %+v %v", summary, err)
	}
}
