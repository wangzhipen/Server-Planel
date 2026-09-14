// Package acceptance contains deterministic, disposable Phase 1 fixtures.
// Real remote/Provider checks remain separate and are never reported as
// passing merely because this harness passed.
package acceptance

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

const (
	AutomatedPass = "PASS AUTOMATED"
	RealPass      = "PASS REAL"
	EnvLimitation = "ENV LIMITATION"
)

func TestDisposableV11FixtureLifecycle(t *testing.T) {
	db, err := migration.Open(filepath.Join(t.TempDir(), "fixture.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('fixture-user','fixture','admin','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	notifications := notification.NewService(notification.NewSQLiteStore(db.Database()))
	if err := notifications.MarkRead(context.Background(), "fixture-user", "fixture:1", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	states, err := notifications.List(context.Background(), "fixture-user")
	if err != nil || len(states) != 1 {
		t.Fatalf("notification fixture states=%+v err=%v", states, err)
	}
	if err := audit.NewService(audit.NewSQLiteStore(db.Database())).Record(context.Background(), audit.Event{UserID: "fixture-user", Action: "fixture", Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	tasks := taskcenter.NewService(taskcenter.NewSQLiteStore(db.Database()))
	if _, err := tasks.Create(context.Background(), taskcenter.Task{UserID: "fixture-user", Source: taskcenter.SourceBatch, Name: "fixture task"}); err != nil {
		t.Fatal(err)
	}
	// The assertion itself is intentionally local and deterministic; remote
	// Agent, Relay and Provider rows are covered by their own real gates.
	t.Log(AutomatedPass)
}
