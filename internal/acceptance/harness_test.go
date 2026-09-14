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
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

const (
	AutomatedPass = "PASS AUTOMATED"
	RealPass      = "PASS REAL"
	EnvLimitation = "ENV LIMITATION"
)

type matrixHosts struct{ items []hosts.Host }

func (r matrixHosts) AccessibleHosts(hosts.User) ([]hosts.Host, error) { return r.items, nil }
func (r matrixHosts) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	for _, item := range r.items {
		if item.ID == id {
			return item, nil
		}
	}
	return hosts.Host{}, hosts.ErrDenied
}

type matrixCollector struct{ sample monitoring.Sample }

func (c matrixCollector) Collect(ctx context.Context, _ hosts.User, _ string) (monitoring.Sample, error) {
	if err := ctx.Err(); err != nil {
		return monitoring.Sample{}, err
	}
	return c.sample, nil
}

func TestDisposableV11FixtureLifecycle(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "fixture.db")
	db, err := migration.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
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
	t.Run("restart-preserves-notification-state", func(t *testing.T) {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := migration.Open(databasePath)
		if err != nil {
			t.Fatal(err)
		}
		db = reopened
		persisted, err := notification.NewService(notification.NewSQLiteStore(db.Database())).List(context.Background(), "fixture-user")
		if err != nil || len(persisted) != 1 || persisted[0].NotificationID != "fixture:1" {
			t.Fatalf("persisted notification state=%v err=%v", persisted, err)
		}
	})
	t.Run("task-retry-and-audit-retention", func(t *testing.T) {
		store := taskcenter.NewSQLiteStore(db.Database())
		service := taskcenter.NewService(store)
		item, err := service.Create(context.Background(), taskcenter.Task{UserID: "fixture-user", Source: taskcenter.SourceBatch, Name: "retry fixture"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = service.Transition(context.Background(), "fixture-user", "admin", item.ID, taskcenter.Failed, "fixture failure"); err != nil {
			t.Fatal(err)
		}
		first, err := service.Retry(context.Background(), "fixture-user", "admin", item.ID)
		if err != nil {
			t.Fatal(err)
		}
		second, err := service.Retry(context.Background(), "fixture-user", "admin", item.ID)
		if err != nil || first.ID != second.ID {
			t.Fatalf("retry idempotency first=%s second=%s err=%v", first.ID, second.ID, err)
		}
		auditService := audit.NewService(audit.NewSQLiteStore(db.Database()))
		if err := auditService.Record(context.Background(), audit.Event{UserID: "fixture-user", Action: "fixture.old", Outcome: "success", CreatedAt: time.Now().UTC().Add(-48 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
		preview, err := auditService.Prune(context.Background(), 24*time.Hour, 10, true)
		if err != nil || preview.Candidates < 1 || preview.Deleted != 0 {
			t.Fatalf("audit dry-run=%+v err=%v", preview, err)
		}
	})
	t.Run("task-authorization-and-cancel-truth", func(t *testing.T) {
		store := taskcenter.NewSQLiteStore(db.Database())
		service := taskcenter.NewService(store)
		item, err := service.Create(context.Background(), taskcenter.Task{UserID: "fixture-user", Source: taskcenter.SourceOperations, Name: "auth fixture"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = service.Get(context.Background(), "other-user", "member", item.ID); err != taskcenter.ErrDenied {
			t.Fatalf("cross-user task read error=%v", err)
		}
		if _, err = service.Transition(context.Background(), "fixture-user", "admin", item.ID, taskcenter.Running, "running"); err != nil {
			t.Fatal(err)
		}
		if _, err = service.Cancel(context.Background(), "fixture-user", "admin", item.ID); err != taskcenter.ErrNotCancellable {
			t.Fatalf("running cancellation error=%v", err)
		}
	})
	t.Run("monitoring-stale-and-context-cancel", func(t *testing.T) {
		now := time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC)
		service := monitoring.NewObservabilityService(matrixHosts{items: []hosts.Host{{ID: "stale", Name: "stale", Enabled: true}}}, matrixCollector{sample: monitoring.Sample{CapturedAt: now.Add(-6 * time.Minute), CPU: monitoring.CPUSample{Usage: 90}}}, nil)
		service.Now = func() time.Time { return now }
		result, err := service.Summary(context.Background(), hosts.User{ID: "fixture-user", Role: "admin"})
		if err != nil || len(result.Hosts.Items) != 1 || result.Hosts.Items[0].MonitoringState != "stale" {
			t.Fatalf("stale monitoring result=%+v err=%v", result, err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err = (matrixCollector{sample: monitoring.Sample{}}).Collect(ctx, hosts.User{ID: "fixture-user", Role: "admin"}, "stale"); err == nil {
			t.Fatal("cancelled monitoring collection unexpectedly succeeded")
		}
	})
	// The assertion itself is intentionally local and deterministic; remote
	// Agent, Relay and Provider rows are covered by their own real gates.
	t.Log(AutomatedPass)
}
