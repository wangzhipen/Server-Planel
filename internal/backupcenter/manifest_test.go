package backupcenter

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestDumpManifestMySQLAndPostgres(t *testing.T) {
	mysql := "-- dump\nCREATE TABLE `orders` (\n  `id` int\n);\nCREATE TABLE `empty` (\n `id` int);\n" +
		"INSERT INTO `orders` VALUES (1,'a'),(2,'b'),(3,'c');\nINSERT INTO `orders` VALUES (4,'d');\nCREATE TABLE `users` (id int);\nINSERT INTO `users` VALUES (1);\n"
	manifest, err := DumpManifest(context.Background(), strings.NewReader(mysql), "mysql")
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Tables["orders"] != 4 || manifest.Tables["empty"] != 0 || manifest.Tables["users"] != 1 || len(manifest.Tables) != 3 {
		t.Fatalf("mysql tables: %+v", manifest.Tables)
	}
	postgres := "CREATE TABLE public.items (\n id integer\n);\nCREATE TABLE audit.log (id int);\nCOPY public.items (id) FROM stdin;\n1\n2\n\\.\n"
	manifest, err = DumpManifest(context.Background(), strings.NewReader(postgres), "postgresql")
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Tables["items"] != 2 || len(manifest.Tables) != 1 {
		t.Fatalf("postgres tables: %+v", manifest.Tables)
	}
}

// A very long extended INSERT is read in fragments; every row still counts.
func TestDumpManifestLongInsert(t *testing.T) {
	var builder strings.Builder
	builder.WriteString("CREATE TABLE `big` (id int);\nINSERT INTO `big` VALUES ")
	for index := 0; index < 200000; index++ {
		if index > 0 {
			builder.WriteString(",")
		}
		fmt.Fprintf(&builder, "(%d)", index)
	}
	builder.WriteString(";\n")
	manifest, err := DumpManifest(context.Background(), strings.NewReader(builder.String()), "mysql")
	if err != nil {
		t.Fatal(err)
	}
	if got := manifest.Tables["big"]; !RowsWithin(200000, got) {
		t.Fatalf("rows: %d", got)
	}
}

func tarOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	_ = writer.WriteHeader(&tar.Header{Name: "site/", Typeflag: tar.TypeDir, Mode: 0o755})
	for name, body := range files {
		_ = writer.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
		_, _ = writer.Write([]byte(body))
	}
	_ = writer.Close()
	return buffer.Bytes()
}

func TestTarManifestSamplesAreStable(t *testing.T) {
	files := map[string]string{}
	for index := 0; index < 120; index++ {
		files[fmt.Sprintf("site/file-%03d.txt", index)] = fmt.Sprintf("body %d", index)
	}
	archive := tarOf(t, files)
	first, err := TarManifest(context.Background(), bytes.NewReader(archive), "seed")
	if err != nil {
		t.Fatal(err)
	}
	second, _ := TarManifest(context.Background(), bytes.NewReader(archive), "seed")
	if first.Files != 120 || first.Root != "site" || len(first.Samples) != manifestSamples {
		t.Fatalf("manifest: files=%d root=%q samples=%d", first.Files, first.Root, len(first.Samples))
	}
	for index := range first.Samples {
		sample := first.Samples[index]
		digest := sha256.Sum256([]byte(files[sample.Path]))
		if sample != second.Samples[index] || sample.SHA256 != hex.EncodeToString(digest[:]) {
			t.Fatalf("sample %d: %+v / %+v", index, sample, second.Samples[index])
		}
	}
}

// Missing tables, a row count off by more than 5% and a changed file are
// each named as the failing item.
func TestDrillChecksNameWhatFailed(t *testing.T) {
	want := map[string]int64{"orders": 1000, "users": 10, "empty": 0, "gone": 5}
	steps := TableCheck(want, map[string]int64{"orders": 1040, "users": 10, "empty": 0, "gone": 5}, 20)
	if !steps[0].OK || !steps[1].OK {
		t.Fatalf("within tolerance: %+v", steps)
	}
	steps = TableCheck(want, map[string]int64{"orders": 900, "users": 10, "empty": 3}, 20)
	if steps[0].OK || steps[0].Key != "tablesMissing" || !strings.Contains(steps[0].Detail, "gone") {
		t.Fatalf("missing table: %+v", steps[0])
	}
	if steps[1].OK || !strings.Contains(steps[1].Detail, "orders 1000 → 900") || !strings.Contains(steps[1].Detail, "empty 0 → 3") {
		t.Fatalf("rows off: %+v", steps[1])
	}
	manifest := Manifest{Files: 3, Samples: []FileSample{{Path: "site/a", SHA256: "aa"}, {Path: "site/b", SHA256: "bb"}}}
	steps = FileCheck(manifest, 3, map[string]string{"site/a": "aa", "site/b": "bb"})
	if !steps[0].OK || !steps[1].OK {
		t.Fatalf("files match: %+v", steps)
	}
	steps = FileCheck(manifest, 2, map[string]string{"site/a": "aa", "site/b": "XX"})
	if steps[0].OK || steps[1].OK || !strings.Contains(steps[1].Detail, "site/b") {
		t.Fatalf("files differ: %+v", steps)
	}
}

type mapKV map[string]string

func (m mapKV) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := m[key]
	return value, ok, nil
}

func (m mapKV) SetMany(_ context.Context, values map[string]string) error {
	for key, value := range values {
		m[key] = value
	}
	return nil
}

// Reports in the old settings key move to the table once; the table keeps
// a year, not ten per policy.
func TestDrillStoreMovesOldReportsAndKeepsAYear(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	settings := mapKV{drillsKey: `{"p1":[{"policyId":"p1","at":"2026-11-01T00:00:00Z","ok":true,"trigger":"scheduled","steps":[]}]}`}
	service := &Service{Settings: settings, DrillStore: NewSQLDrillStore(db), Now: func() time.Time { return now }}
	moved, err := service.MoveDrillsToStore(context.Background())
	if err != nil || moved != 1 || settings[drillsKey] != "{}" {
		t.Fatalf("moved %d, %v, key %q", moved, err, settings[drillsKey])
	}
	if again, _ := service.MoveDrillsToStore(context.Background()); again != 0 {
		t.Fatalf("moved twice: %d", again)
	}
	for index := 0; index < 15; index++ {
		if err := service.SaveDrillReport(context.Background(), Drill{PolicyID: "p1", At: now.Add(-time.Duration(index) * 24 * time.Hour), OK: true}); err != nil {
			t.Fatal(err)
		}
	}
	_ = service.SaveDrillReport(context.Background(), Drill{PolicyID: "p1", At: now.Add(-400 * 24 * time.Hour), OK: true})
	list, err := service.RecentDrills(context.Background(), "p1", 0)
	if err != nil || len(list) != 16 {
		t.Fatalf("kept %d (%v)", len(list), err)
	}
	if list[0].Status != DrillPassed || list[0].Mode != DrillModeArchive || list[0].ID == "" {
		t.Fatalf("normalized: %+v", list[0])
	}
	running := Drill{ID: "drill-x", PolicyID: "p1", Mode: DrillModeVM, Status: DrillRunning, At: now}
	_ = service.SaveDrillReport(context.Background(), running)
	running.Status, running.OK, running.RecoveryMs = DrillPassed, true, 90000
	_ = service.SaveDrillReport(context.Background(), running)
	got, err := service.DrillReport(context.Background(), "drill-x")
	if err != nil || got.Status != DrillPassed || got.RecoveryMs != 90000 {
		t.Fatalf("updated: %+v %v", got, err)
	}
}

func TestProtectionShowsLastRealRestore(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	store := NewMemoryDrillStore()
	_ = store.SaveDrill(context.Background(), Drill{ID: "a", PolicyID: "p", Mode: DrillModeVM, Status: DrillPassed, OK: true, At: now.Add(-48 * time.Hour), RecoveryMs: 1000})
	_ = store.SaveDrill(context.Background(), Drill{ID: "b", PolicyID: "p", Mode: DrillModeArchive, Status: DrillPassed, OK: true, At: now.Add(-24 * time.Hour)})
	_ = store.SaveDrill(context.Background(), Drill{ID: "c", PolicyID: "p", Mode: DrillModeVM, Status: DrillSkipped, At: now.Add(-time.Hour)})
	service := &Service{DrillStore: store, Now: func() time.Time { return now }}
	drills, _ := service.loadDrills(context.Background())
	list := drills["p"]
	if len(list) != 3 || list[0].ID != "a" || list[2].ID != "c" {
		t.Fatalf("order: %+v", list)
	}
}
