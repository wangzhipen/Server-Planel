package deletion

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/guard"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
)

func TestBulkDeleteCard(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 11, 19, 12, 5, 0, 0, time.UTC)
	event := logaudit.Event{ID: "e1", HostID: "h1", Kind: logaudit.KindBulkDelete, Target: "/srv/site", At: at,
		Fields: map[string]string{"files": "400", "bytes": "1048576", "since": at.Add(-5 * time.Minute).Format(time.RFC3339), "sample": "a.php\nb.php",
			"actors": `[{"auid":"alice","uid":"root","comm":"rm","exe":"/usr/bin/rm","count":12}]`}}
	deps := Deps{
		Event: func(_ context.Context, id string) (logaudit.Event, bool, error) { return event, id == "e1", nil },
		Evidence: func(_ context.Context, _ string, from, to time.Time) ([]logaudit.Event, map[string]logaudit.Attribution, error) {
			if !from.Before(at.Add(-10*time.Minute)) || !to.After(at) {
				t.Fatalf("window %s – %s", from, to)
			}
			return []logaudit.Event{
				{ID: "l1", Kind: logaudit.KindLoginSuccess, Actor: "alice", Origin: "10.0.0.5", At: at.Add(-8 * time.Minute)},
				{ID: "l2", Kind: logaudit.KindLoginSuccess, Actor: "alice", Origin: "10.0.0.5", At: at.Add(-7 * time.Minute)},
				{ID: "x", Kind: logaudit.KindPackageChanged, At: at},
			}, map[string]logaudit.Attribution{}, nil
		},
		PanelAudit: func(context.Context, string, time.Time, time.Time) ([]audit.Event, error) {
			return []audit.Event{{Username: "bob", Action: "files.write", Target: "/srv/site/x"}, {Username: "system", Action: "metrics"}}, nil
		},
		GuardHost: func(context.Context, string) (guard.Host, bool) { return guard.Host{Auditd: false}, true },
		Points: func(context.Context, string) ([]recovery.Point, error) {
			return []recovery.Point{
				{ID: "p1", Kind: recovery.KindGuard, State: recovery.StateKept, Label: "/srv/site", CreatedAt: at, Meta: map[string]string{"dir": "/srv/site", "stamp": "20261119T1200Z"}},
				{ID: "p2", Kind: recovery.KindFile, State: recovery.StateKept, Object: "/srv/site/old.php", CreatedAt: at.Add(-time.Minute)},
				{ID: "p3", Kind: recovery.KindFile, State: recovery.StateKept, Object: "/home/x", CreatedAt: at},
			}, nil
		},
		Snapshots: func(context.Context, string, string) ([]guard.Snapshot, error) {
			return []guard.Snapshot{
				{Path: "/srv/site", Stamp: "20261119T1300Z", At: at.Add(time.Hour)},
				{Path: "/srv/site", Stamp: "20261119T1200Z", At: at.Add(-5 * time.Minute)},
				{Path: "/srv/site", Stamp: "20261119T1100Z", At: at.Add(-65 * time.Minute), Bytes: 2 << 20},
			}, nil
		},
		History: func(context.Context, string, string) []HistoryLine {
			return []HistoryLine{{User: "root", Line: "rm -rf /srv/site/* --password=hunter2"}}
		},
		Backups: func(context.Context, string, time.Time) []Backup {
			return []Backup{{ID: "b1", Label: "nightly", At: at.Add(-10 * time.Hour), Size: 1 << 30}}
		},
	}
	card, err := Build(ctx, deps, Request{EventID: "e1"})
	if err != nil {
		t.Fatal(err)
	}
	if card.Subject.Files != 400 || len(card.Subject.Sample) != 2 || card.Subject.Since.IsZero() {
		t.Fatalf("subject %+v", card.Subject)
	}
	sources := []string{}
	for _, clue := range card.Attribution {
		sources = append(sources, clue.Strength+":"+clue.Source)
	}
	want := []string{"certain:auditd", "likely:login", "likely:panel_activity", "clue:history"}
	if len(sources) != len(want) {
		t.Fatalf("attribution %v", sources)
	}
	for i := range want {
		if sources[i] != want[i] {
			t.Fatalf("attribution %v", sources)
		}
	}
	if line := card.Attribution[3].Params["line"]; line == "" || contains(line, "hunter2") {
		t.Fatalf("history not redacted: %q", line)
	}
	if len(card.Missing) != 1 || card.Missing[0].Code != "auditd_off" {
		t.Fatalf("missing %+v", card.Missing)
	}
	ids := []string{}
	for _, candidate := range card.Candidates {
		ids = append(ids, candidate.ID)
	}
	// The recycle bin point loses nothing; the pinned guard snapshot (5
	// minutes) is shown once, as its point; the older snapshot needs a keep.
	wantIDs := []string{"point:p2", "point:p1", "guard:20261119T1100Z", "backup:b1"}
	if len(ids) != len(wantIDs) {
		t.Fatalf("candidates %v", ids)
	}
	for i := range wantIDs {
		if ids[i] != wantIDs[i] {
			t.Fatalf("candidates %v", ids)
		}
	}
	if !card.Candidates[2].Keep || card.Candidates[1].LossSeconds != 300 || card.Candidates[3].Link == "" {
		t.Fatalf("candidates %+v", card.Candidates)
	}
}

func TestPanelAndK8sCards(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	card, err := Build(ctx, Deps{}, Request{HostID: "h1", Target: "/srv/a", At: at, Actor: "bob", Action: "files.delete"})
	if err != nil || card.Subject.Kind != SubjectPanel || len(card.Attribution) != 1 || card.Attribution[0].Who != "bob" {
		t.Fatalf("panel card %+v %v", card, err)
	}
	if _, err := Build(ctx, Deps{}, Request{HostID: "h1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("incomplete panel request: %v", err)
	}
	event := logaudit.Event{ID: "k1", HostID: "h1", Kind: logaudit.KindK8sDelete, Actor: "kubernetes-admin", Target: "shop/deployments/web", At: at,
		Fields: map[string]string{"verb": "delete", "via": "outside", "resource": "deployments", "namespace": "shop", "name": "web"}}
	deps := Deps{
		Event: func(context.Context, string) (logaudit.Event, bool, error) { return event, true, nil },
		ExportBefore: func(_ context.Context, _ string, namespace string, before time.Time) (Export, bool) {
			return Export{ID: "x1", Namespace: namespace, At: before.Add(-20 * time.Minute), Objects: 12}, namespace == "shop"
		},
	}
	card, err = Build(ctx, deps, Request{EventID: "k1"})
	if err != nil || card.Subject.Namespace != "shop" || card.Subject.Name != "web" {
		t.Fatalf("k8s card %+v %v", card.Subject, err)
	}
	if len(card.Attribution) != 1 || card.Attribution[0].Source != "k8s_audit" || card.Attribution[0].Strength != Certain {
		t.Fatalf("k8s attribution %+v", card.Attribution)
	}
	if len(card.Candidates) != 1 || card.Candidates[0].ID != "export:x1" || card.Candidates[0].LossSeconds != 1200 || !card.Candidates[0].Keep {
		t.Fatalf("k8s candidates %+v", card.Candidates)
	}
	event.Kind = logaudit.KindLoginSuccess
	if _, err := Build(ctx, deps, Request{EventID: "k1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a login is not a delete: %v", err)
	}
}

func contains(text, part string) bool {
	return len(part) > 0 && len(text) >= len(part) && (text == part || indexOf(text, part) >= 0)
}

func indexOf(text, part string) int {
	for i := 0; i+len(part) <= len(text); i++ {
		if text[i:i+len(part)] == part {
			return i
		}
	}
	return -1
}

func TestDatabaseDeleteCard(t *testing.T) {
	at := time.Date(2026, 11, 19, 8, 39, 1, 0, time.UTC)
	events := map[string]logaudit.Event{
		"e1": {ID: "e1", HostID: "h1", Kind: logaudit.KindDBDrop, Actor: "app", Target: "shop.orders", At: at, Fields: map[string]string{"engine": "postgresql", "database": "shop", "table": "orders", "statement": "DROP TABLE orders", "client": "10.0.0.5", "source": "log"}},
		"e2": {ID: "e2", HostID: "h1", Kind: logaudit.KindDBBulkDelete, Actor: "app", Target: "shop.sessions", At: at, Fields: map[string]string{"engine": "mysql", "database": "shop", "table": "sessions", "rows": "1500", "session": "true", "thread": "12"}},
	}
	asked := time.Time{}
	deps := Deps{
		Event: func(_ context.Context, id string) (logaudit.Event, bool, error) {
			event, ok := events[id]
			return event, ok, nil
		},
		PITR: func(_ context.Context, hostID, engine, database string, when time.Time) bool {
			asked = when
			return hostID == "h1" && database == "shop"
		},
		Points: func(context.Context, string) ([]recovery.Point, error) {
			return []recovery.Point{{ID: "p1", Kind: recovery.KindDatabase, Object: "shop", State: recovery.StateKept, CreatedAt: at.Add(-time.Hour)}, {ID: "p2", Kind: recovery.KindDatabase, Object: "blog", State: recovery.StateKept, CreatedAt: at}}, nil
		},
	}
	card, err := Build(context.Background(), deps, Request{EventID: "e1"})
	if err != nil {
		t.Fatal(err)
	}
	if card.Subject.Kind != SubjectDB || !card.Subject.Drop || card.Subject.Database != "shop" || card.Subject.Table != "orders" {
		t.Fatalf("subject %+v", card.Subject)
	}
	if len(card.Attribution) != 1 || card.Attribution[0].Strength != Certain || card.Attribution[0].Source != "db_log" || card.Attribution[0].Params["client"] != "10.0.0.5" || len(card.Missing) != 0 {
		t.Fatalf("attribution %+v missing %+v", card.Attribution, card.Missing)
	}
	if len(card.Candidates) != 2 || card.Candidates[0].PointID != "p1" || card.Candidates[1].Kind != FromPITR || card.Candidates[1].Database != "shop" || !card.Candidates[1].At.Equal(at.Add(-time.Second)) || !asked.Equal(at.Add(-time.Second)) {
		t.Fatalf("candidates %+v", card.Candidates)
	}
	card, err = Build(context.Background(), deps, Request{EventID: "e2"})
	if err != nil {
		t.Fatal(err)
	}
	if card.Subject.Drop || card.Subject.Rows != 1500 || len(card.Attribution) != 1 || card.Attribution[0].Strength != Likely || card.Attribution[0].Source != "db_session" {
		t.Fatalf("bulk %+v %+v", card.Subject, card.Attribution)
	}
	if len(card.Missing) != 1 || card.Missing[0].Code != "db_no_account" || card.Missing[0].Detail != "mysql" {
		t.Fatalf("missing %+v", card.Missing)
	}
}
