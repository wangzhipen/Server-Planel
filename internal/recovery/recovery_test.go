package recovery

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/recovery.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type fakeHandler struct {
	restored, reverted, discarded int
	restoreErr                    error
}

func (h *fakeHandler) Preview(context.Context, hosts.User, Point, []byte) (Preview, error) {
	return Preview{Items: []PreviewItem{{Name: "x", State: "missing"}}}, nil
}

func (h *fakeHandler) Restore(_ context.Context, _ hosts.User, point *Point, payload []byte, options Options) (Restoration, error) {
	if h.restoreErr != nil {
		return Restoration{}, h.restoreErr
	}
	h.restored++
	return Restoration{Mode: options.Mode, Target: point.Object + ":" + string(payload), Verified: true, Undo: map[string]string{"k": "v"}}, nil
}

func (h *fakeHandler) Revert(_ context.Context, _ hosts.User, _ *Point, restoration Restoration) error {
	if restoration.Undo["k"] != "v" {
		return errors.New("undo data lost")
	}
	h.reverted++
	return nil
}

func (h *fakeHandler) Discard(context.Context, Point) error { h.discarded++; return nil }

var admin = hosts.User{ID: "u1", Role: "admin"}

func newTestService(t *testing.T) (*Service, *fakeHandler) {
	t.Helper()
	handler := &fakeHandler{}
	svc := &Service{Store: NewStore(testDB(t)),
		Seal:      func(text string) (string, error) { return "sealed:" + text, nil },
		Open:      func(text string) (string, error) { return strings.TrimPrefix(text, "sealed:"), nil },
		ItemLimit: 100, TotalLimit: 250}
	svc.Register(KindPanel, handler)
	return svc, handler
}

func capture(object string, size int) Capture {
	return Capture{Kind: KindPanel, Object: object, Take: func(context.Context) (Taken, error) {
		return Taken{Payload: []byte(strings.Repeat("a", size)), Manifest: Manifest{Items: 1}}, nil
	}}
}

func TestProtectKeepsSealedPointAndCollects(t *testing.T) {
	svc, handler := newTestService(t)
	ctx, kept := WithCollector(WithSource(context.Background(), SourceAI))
	ticket, err := svc.Protect(ctx, admin, "alice", capture("site.example", 10))
	if err != nil {
		t.Fatal(err)
	}
	ticket.Done(nil)
	if len(kept.IDs) != 1 || kept.IDs[0] != ticket.PointID() {
		t.Fatalf("collector = %v, want the point", kept.IDs)
	}
	point, err := svc.Store.Get(context.Background(), ticket.PointID())
	if err != nil || point.State != StateKept || !point.Encrypted || point.Source != SourceAI || point.Actor != "alice" {
		t.Fatalf("point = %+v, %v", point, err)
	}
	if want := point.CreatedAt.Add(Retention(KindPanel)); !point.ExpiresAt.Equal(want) {
		t.Fatalf("expires %v, want %v", point.ExpiresAt, want)
	}
	stored, _ := svc.Store.Payload(context.Background(), point.ID)
	if !strings.HasPrefix(stored, "sealed:") {
		t.Fatalf("payload not sealed: %q", stored)
	}
	restored, err := svc.Restore(context.Background(), admin, "alice", point.ID, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if restored.State != StateRestored || restored.Restore == nil || restored.Restore.Target != "site.example:"+strings.Repeat("a", 10) || handler.restored != 1 {
		t.Fatalf("restore = %+v", restored)
	}
	if _, err := svc.Restore(context.Background(), admin, "alice", point.ID, Options{}); !errors.Is(err, ErrGone) {
		t.Fatalf("second restore err = %v, want ErrGone", err)
	}
	if err := svc.revert(context.Background(), point.ID); err != nil || handler.reverted != 1 {
		t.Fatalf("revert = %v (reverted %d)", err, handler.reverted)
	}
	back, _ := svc.Store.Get(context.Background(), point.ID)
	if back.State != StateKept || back.Restore == nil || !back.Restore.Reverted {
		t.Fatalf("after revert = %+v", back)
	}
}

func TestFailedDeleteDropsPoint(t *testing.T) {
	svc, handler := newTestService(t)
	ticket, err := svc.Protect(context.Background(), admin, "alice", capture("x", 5))
	if err != nil {
		t.Fatal(err)
	}
	ticket.Done(errors.New("delete failed"))
	if _, err := svc.Store.Get(context.Background(), ticket.PointID()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("point kept after a failed delete: %v", err)
	}
	if handler.discarded != 0 {
		t.Fatal("a panel point has nothing on a host to discard")
	}
}

func TestOverLimitNeedsTypedName(t *testing.T) {
	svc, _ := newTestService(t)
	too := capture("/srv/data/big.iso", 500)
	_, err := svc.Protect(context.Background(), admin, "alice", too)
	failure, ok := AsUnprotected(err)
	if !ok || failure.Reason != "item_limit" || failure.Object != "/srv/data/big.iso" {
		t.Fatalf("err = %v, want item_limit refusal", err)
	}
	ctx, refusal := WithRefusal(context.Background())
	estimate := too
	estimate.Estimate = 500
	if _, err := svc.Protect(ctx, admin, "alice", estimate); err == nil || refusal.Err == nil {
		t.Fatal("the refusal was not noted for the gateway")
	}
	// The last path element counts as the typed name.
	ticket, err := svc.Protect(WithConfirm(context.Background(), "big.iso"), admin, "alice", estimate)
	if err != nil || ticket.PointID() != "" {
		t.Fatalf("typed name: ticket %q, err %v", ticket.PointID(), err)
	}
	if !Confirmed(WithConfirm(context.Background(), "/srv/data/big.iso"), "/srv/data/big.iso") || Confirmed(WithConfirm(context.Background(), "other"), "/srv/data/big.iso") {
		t.Fatal("Confirmed matches the wrong names")
	}
}

func TestCaptureFailureAndNothing(t *testing.T) {
	svc, _ := newTestService(t)
	failing := Capture{Kind: KindPanel, Object: "db1", Take: func(context.Context) (Taken, error) { return Taken{}, errors.New("dump failed") }}
	if _, err := svc.Protect(context.Background(), admin, "alice", failing); err == nil {
		t.Fatal("a failed capture must refuse the delete")
	} else if failure, ok := AsUnprotected(err); !ok || failure.Reason != "capture_failed" || failure.Detail != "dump failed" {
		t.Fatalf("err = %v", err)
	}
	nothing := Capture{Kind: KindPanel, Object: "gone", Take: func(context.Context) (Taken, error) { return Taken{}, ErrNothing }}
	if ticket, err := svc.Protect(context.Background(), admin, "alice", nothing); err != nil || ticket.PointID() != "" {
		t.Fatalf("nothing to keep: %q, %v", ticket.PointID(), err)
	}
	if ticket, err := svc.Protect(WithoutProtection(context.Background()), admin, "alice", failing); err != nil || ticket.PointID() != "" {
		t.Fatalf("a restore's own undo keeps no point: %q, %v", ticket.PointID(), err)
	}
}

func TestMakeRoomAndExpire(t *testing.T) {
	svc, _ := newTestService(t)
	now := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	svc.Now = func() time.Time { return now }
	var ids []string
	for i := 0; i < 3; i++ {
		c := capture("obj", 90)
		c.Estimate = 90
		ticket, err := svc.Protect(context.Background(), admin, "alice", c)
		if err != nil {
			t.Fatal(err)
		}
		ticket.Done(nil)
		ids = append(ids, ticket.PointID())
		now = now.Add(time.Minute)
	}
	// 3 × 90 > 250: the oldest made room for the third.
	if oldest, err := svc.Store.Get(context.Background(), ids[0]); err != nil || oldest.State != StatePurged {
		t.Fatalf("oldest point = %q, %v; want purged to make room", oldest.State, err)
	}
	if payload, _ := svc.Store.Payload(context.Background(), ids[0]); payload != "" {
		t.Fatal("a purged point keeps its payload")
	}
	if svc.Expire(context.Background()) != 0 {
		t.Fatal("nothing has expired yet")
	}
	now = now.Add(31 * 24 * time.Hour)
	if n := svc.Expire(context.Background()); n != 2 {
		t.Fatalf("expired %d, want 2", n)
	}
}

func TestPanelPointsAreAdminOnly(t *testing.T) {
	svc, _ := newTestService(t)
	ticket, _ := svc.Protect(context.Background(), admin, "alice", capture("x", 1))
	ticket.Done(nil)
	operator := hosts.User{ID: "u2", Role: "operator"}
	if _, _, err := svc.List(context.Background(), operator, "", ""); !errors.Is(err, ErrDenied) {
		t.Fatalf("list err = %v", err)
	}
	if _, err := svc.Restore(context.Background(), operator, "bob", ticket.PointID(), Options{}); !errors.Is(err, ErrDenied) {
		t.Fatalf("restore err = %v", err)
	}
	if _, err := svc.Restore(context.Background(), hosts.User{ID: "u3", Role: "readonly"}, "carol", ticket.PointID(), Options{}); !errors.Is(err, ErrDenied) {
		t.Fatalf("readonly restore err = %v", err)
	}
	if err := svc.Purge(context.Background(), operator, "bob", ticket.PointID()); !errors.Is(err, ErrDenied) {
		t.Fatalf("purge err = %v", err)
	}
	points, usage, err := svc.List(context.Background(), admin, "", "")
	if err != nil || len(points) != 1 || usage.PanelUsed != 1 {
		t.Fatalf("admin list = %d points, %+v, %v", len(points), usage, err)
	}
	if err := svc.Purge(context.Background(), admin, "alice", ticket.PointID()); err != nil {
		t.Fatal(err)
	}
}

func TestRowsSnapshotRestoreRevert(t *testing.T) {
	db := testDB(t)
	for _, statement := range []string{
		`CREATE TABLE host_tags (id TEXT PRIMARY KEY, name TEXT NOT NULL, color TEXT NOT NULL DEFAULT '', weight INTEGER, ratio REAL)`,
		`CREATE TABLE host_tag_bindings (host_id TEXT NOT NULL, tag_id TEXT NOT NULL, PRIMARY KEY(host_id, tag_id))`,
		`INSERT INTO host_tags VALUES ('t1', 'prod', '#f00', 3, 0.5)`,
		`INSERT INTO host_tag_bindings VALUES ('h1', 't1'), ('h2', 't1')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	object := PanelObject{Type: "host_tag", Label: "name", Rows: []RowSet{{Table: "host_tags", Column: "id"}, {Table: "host_tag_bindings", Column: "tag_id"}}}
	taken, label, err := SnapshotRows(context.Background(), db, object, "t1")
	if err != nil || label != "prod" || taken.Manifest.Items != 3 {
		t.Fatalf("snapshot = %q, %+v, %v", label, taken.Manifest, err)
	}
	if _, _, err := SnapshotRows(context.Background(), db, object, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing object err = %v", err)
	}
	if _, err := db.Exec(`DELETE FROM host_tags WHERE id='t1'; DELETE FROM host_tag_bindings WHERE host_id='h2'`); err != nil {
		t.Fatal(err)
	}
	point := Point{ID: "p1", Kind: KindPanel, Object: "t1", Label: label, Manifest: taken.Manifest, Meta: map[string]string{"tables": TablesMeta(object)}}
	handler := RowsHandler{DB: db}
	restoration, err := handler.Restore(context.Background(), admin, &point, taken.Payload, Options{})
	if err != nil || !restoration.Verified {
		t.Fatalf("restore = %+v, %v", restoration, err)
	}
	var name string
	var weight int
	var ratio float64
	if err := db.QueryRow(`SELECT name, weight, ratio FROM host_tags WHERE id='t1'`).Scan(&name, &weight, &ratio); err != nil || name != "prod" || weight != 3 || ratio != 0.5 {
		t.Fatalf("restored row = %q %d %v, %v", name, weight, ratio, err)
	}
	var bindings int
	_ = db.QueryRow(`SELECT COUNT(*) FROM host_tag_bindings WHERE tag_id='t1'`).Scan(&bindings)
	if bindings != 2 {
		t.Fatalf("bindings = %d, want the kept 2 (leftover row replaced)", bindings)
	}
	if _, err := handler.Restore(context.Background(), admin, &point, taken.Payload, Options{}); err == nil {
		t.Fatal("restoring over an existing object must be refused")
	}
	if err := handler.Revert(context.Background(), admin, &point, restoration); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM host_tags`).Scan(&bindings)
	if bindings != 0 {
		t.Fatal("revert left the restored row")
	}
}

func TestManifestAndVerify(t *testing.T) {
	manifest, ok := parseManifest("noise\nSPMANIFEST 3 1200 abc123\n")
	if !ok || manifest.Files != 3 || manifest.Bytes != 1200 || manifest.Hash != "abc123" {
		t.Fatalf("manifest = %+v, %v", manifest, ok)
	}
	if ok, _ := verify(manifest, manifest); !ok {
		t.Fatal("same manifest must verify")
	}
	if ok, detail := verify(manifest, Manifest{Files: 2, Bytes: 1200, Hash: "abc123"}); ok || detail == "" {
		t.Fatal("a missing file must not verify")
	}
	if _, err := relPaths([]string{"/etc/nginx/a.conf", "../etc"}); err == nil {
		t.Fatal("relative paths must be refused")
	}
}

type countingHandler struct{ *fakeHandler }

func (countingHandler) Preview(context.Context, hosts.User, Point, []byte) (Preview, error) {
	return Preview{Conflicts: 1, Items: []PreviewItem{{Name: "a", State: "exists"}, {Name: "b", State: "missing"}}}, nil
}

// A handler that already counted its conflicts is not counted twice.
func TestPreviewCountsConflictsOnce(t *testing.T) {
	svc, _ := newTestService(t)
	svc.Register(KindPanel, countingHandler{&fakeHandler{}})
	ticket, err := svc.Protect(context.Background(), admin, "alice", capture("row", 5))
	if err != nil {
		t.Fatal(err)
	}
	ticket.Done(nil)
	preview, err := svc.Preview(context.Background(), admin, "alice", ticket.PointID())
	if err != nil || preview.Conflicts != 1 {
		t.Fatalf("preview conflicts = %d, %v; want 1", preview.Conflicts, err)
	}
}
