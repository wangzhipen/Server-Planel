package auditseal

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
	_ "modernc.org/sqlite"
)

type memoryRemote struct {
	mu      sync.Mutex
	objects map[string][]byte
	broken  bool
}

func (m *memoryRemote) Targets(context.Context) ([]Target, error) {
	return []Target{{ID: "t1", Name: "bucket"}}, nil
}

func (m *memoryRemote) Put(_ context.Context, targetID, name string, data io.Reader) error {
	if m.broken {
		return errors.New("target down")
	}
	raw, _ := io.ReadAll(data)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[targetID+"/"+name] = raw
	return nil
}

func (m *memoryRemote) Get(_ context.Context, targetID, name string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.objects[targetID+"/"+name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSealCopyAndVerify(t *testing.T) {
	ctx := context.Background()
	remote := &memoryRemote{objects: map[string][]byte{}}
	panelHashes := map[int64]string{7: "p7"}
	hostHashes := map[int64]string{3: "h3"}
	segments := map[string]string{"s1": "aa"}
	now := time.Date(2026, 11, 18, 0, 30, 0, 0, time.UTC)
	failed := ""
	sealer := &Sealer{DB: openDB(t), Key: []byte("k"), Location: time.UTC, Now: func() time.Time { return now }, Remote: remote,
		PanelHead:   func(context.Context) (int64, string, error) { return 7, "p7", nil },
		PanelHashAt: func(_ context.Context, seq int64) (string, bool, error) { h, ok := panelHashes[seq]; return h, ok, nil },
		Hosts:       func(context.Context) ([]string, error) { return []string{"host-1"}, nil },
		HostHead:    func(context.Context, string) (int64, string, error) { return 3, "h3", nil },
		HostHashAt: func(_ context.Context, _ string, seq int64) (string, bool, error) {
			h, ok := hostHashes[seq]
			return h, ok, nil
		},
		Digests: func(context.Context, time.Time, time.Time) ([]oplog.SegmentDigest, int, error) {
			return []oplog.SegmentDigest{{ID: "s1", HostID: "host-1", Source: "service:app", SHA256: "aa"}}, 0, nil
		},
		Digest: func(_ context.Context, id string) (string, bool, error) { h, ok := segments[id]; return h, ok, nil },
		Events: func(_ context.Context, _, _ time.Time, w io.Writer) error {
			_, err := io.WriteString(w, `{"id":"e1"}`+"\n")
			return err
		},
		PushEvents: func(context.Context) bool { return true },
		Failed:     func(_ context.Context, title, text string) { failed = text }}
	if _, err := sealer.Seal(ctx, "2026-11-18"); err == nil {
		t.Fatal("sealed a day that is not over")
	}
	sealer.Pass(ctx)
	item, err := sealer.Get(ctx, "2026-11-17")
	if err != nil || !item.Copied() || item.Segments != 1 || item.Hosts != 1 || item.PanelSeq != 7 {
		t.Fatalf("seal %+v %v", item, err)
	}
	if _, ok := remote.objects["t1/"+EventsName("2026-11-17")]; !ok {
		t.Fatal("full events not copied")
	}
	record, signed := VerifyFile([]byte("k"), item.Envelope)
	if !signed || record.Day != "2026-11-17" || record.Previous != "" {
		t.Fatalf("file %+v %v", record, signed)
	}
	if _, signed = VerifyFile([]byte("other"), item.Envelope); signed {
		t.Fatal("wrong key verified")
	}
	// The next day links to it.
	now = now.Add(24 * time.Hour)
	second, err := sealer.Seal(ctx, "2026-11-18")
	if err != nil {
		t.Fatal(err)
	}
	record, _ = VerifyFile([]byte("k"), second.Envelope)
	if record.Previous != item.Digest {
		t.Fatal("seals are not chained")
	}
	check, err := sealer.Verify(ctx, 10)
	if err != nil || !check.Intact() || check.Compared != 2 || check.Seals != 2 {
		t.Fatalf("clean check %+v %v", check, err)
	}
	// Rewriting the database shows: a chain link, a segment and the
	// offsite copy.
	panelHashes[7] = "rewritten"
	segments["s1"] = "bb"
	remote.objects["t1/"+ObjectName("2026-11-17")] = []byte(`{"seal":{},"signature":"x"}`)
	check, _ = sealer.Verify(ctx, 10)
	kinds := map[string]int{}
	for _, problem := range check.Problems {
		kinds[problem.Kind]++
	}
	if kinds["panel"] != 2 || kinds["segment"] != 2 || kinds["offsite"] != 1 {
		t.Fatalf("tamper check %+v", check.Problems)
	}
	// Retention removing a sealed segment is not a problem.
	panelHashes[7] = "p7"
	delete(segments, "s1")
	delete(remote.objects, "t1/"+ObjectName("2026-11-17"))
	check, _ = sealer.Verify(ctx, 10)
	if check.Removed != 2 || len(check.Problems) != 1 || check.Problems[0].Kind != "offsite_missing" {
		t.Fatalf("after retention %+v", check)
	}
	// A target that is down is reported.
	remote.broken = true
	now = now.Add(24 * time.Hour)
	third, err := sealer.Seal(ctx, "2026-11-19")
	if err != nil || third.Copied() || !strings.Contains(failed, "target down") {
		t.Fatalf("failed copy %+v %v %q", third, err, failed)
	}
	remote.broken = false
	sealer.Pass(ctx)
	if third, _ = sealer.Get(ctx, "2026-11-19"); !third.Copied() {
		t.Fatal("failed copy was not retried")
	}
	// A stored seal edited in the database fails its signature.
	if _, err := sealer.DB.Exec(`UPDATE audit_seals SET envelope = replace(envelope, 'host-1', 'host-2') WHERE day = '2026-11-19'`); err != nil {
		t.Fatal(err)
	}
	check, _ = sealer.Verify(ctx, 1)
	if len(check.Problems) == 0 || check.Problems[0].Kind != "signature" {
		t.Fatalf("edited seal %+v", check.Problems)
	}
	var value map[string]int
	if found, _ := sealer.LoadState(ctx, 9, &value); found {
		t.Fatal("state before save")
	}
	_ = sealer.SaveState(ctx, 9, map[string]int{"a": 1})
	_ = sealer.SaveState(ctx, 9, map[string]int{"a": 2})
	if found, _ := sealer.LoadState(ctx, 9, &value); !found || value["a"] != 2 {
		t.Fatalf("state %v", value)
	}
}

func TestArchiveAndImport(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	clock := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	logs := &oplog.Store{DB: db, Dir: filepath.Join(t.TempDir(), "logs"), Now: func() time.Time { return clock }}
	if _, err := logs.SetSources(ctx, "host-1", []oplog.Source{{Kind: "service", Target: "app"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := logs.Ingest(ctx, "host-1", nil, []protocol.LogEvent{{Source: "service:app", Seq: 1, Severity: "error", Message: "disk full on /data"}}); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(2 * time.Hour)
	if _, err := logs.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if err := logs.SaveSettings(ctx, oplog.Settings{RetentionDays: 1, CapBytes: oplog.MinCapBytes}); err != nil {
		t.Fatal(err)
	}
	remote := &memoryRemote{objects: map[string][]byte{}}
	settings := ArchiveSettings{Enabled: true, TargetID: "t1"}
	archiver := &Archiver{DB: db, Key: []byte("panel-key"), Logs: logs, Remote: remote, Now: func() time.Time { return clock }, Settings: func(context.Context) ArchiveSettings { return settings }}
	logs.Keep = archiver.Keep
	clock = clock.Add(24 * time.Hour) // the segment expires within the day
	// While the target is down the segment is kept back.
	remote.broken = true
	if count, _ := archiver.Pass(ctx); count != 0 {
		t.Fatal("archived to a broken target")
	}
	clock = clock.Add(24 * time.Hour)
	if _, err := logs.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	list, _ := logs.Expiring(ctx, 0)
	if len(list) != 1 {
		t.Fatalf("segment waiting for its archive was removed: %v", list)
	}
	id := list[0].ID
	remote.broken = false
	if count, err := archiver.Pass(ctx); err != nil || count != 1 {
		t.Fatalf("archive %d %v", count, err)
	}
	for key, raw := range remote.objects {
		if bytes.Contains(raw, []byte("disk full")) {
			t.Fatalf("archive %s is not encrypted", key)
		}
	}
	if _, err := logs.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, _ := logs.HasSegment(ctx, id); ok {
		t.Fatal("archived segment stayed past retention")
	}
	archived, err := archiver.List(ctx, ArchiveFilter{HostID: "host-1"})
	if err != nil || len(archived) != 1 || len(archived[0].SHA256) != 64 {
		t.Fatalf("archive list %+v %v", archived, err)
	}
	item, err := archiver.Import(ctx, id)
	if err != nil || item.ImportUntil == nil {
		t.Fatalf("import %+v %v", item, err)
	}
	if _, err := logs.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	result, err := logs.Search(ctx, oplog.Query{Text: "disk full", From: clock.Add(-72 * time.Hour), To: clock})
	if err != nil || len(result.Lines) != 1 {
		t.Fatalf("imported search %+v %v", result, err)
	}
	if sum, exists, _ := logs.Digest(ctx, id); !exists || sum != archived[0].SHA256 {
		t.Fatal("imported segment hashes differently")
	}
	// After the import period it goes again.
	clock = clock.Add(8 * 24 * time.Hour)
	if _, err := logs.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, _ := logs.HasSegment(ctx, id); ok {
		t.Fatal("imported segment stayed after its period")
	}
	// A damaged archive is refused.
	for key := range remote.objects {
		remote.objects[key] = append([]byte{}, remote.objects[key][:len(remote.objects[key])-1]...)
	}
	if _, err := archiver.Import(ctx, id); !errors.Is(err, ErrArchiveDamaged) {
		t.Fatalf("damaged archive: %v", err)
	}
	if _, err := archiver.Import(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown archive: %v", err)
	}
}
