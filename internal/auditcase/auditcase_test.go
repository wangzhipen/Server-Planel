package auditcase

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return &Store{DB: db}
}

func TestInvestigationLifecycle(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)
	from := time.Date(2026, 11, 17, 8, 0, 0, 0, time.UTC)
	if _, err := store.Create(ctx, Input{Name: " ", From: from, To: from.Add(time.Hour)}, "u1"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blank name: %v", err)
	}
	if _, err := store.Create(ctx, Input{Name: "x", From: from, To: from}, "u1"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty range: %v", err)
	}
	item, err := store.Create(ctx, Input{Name: "SSH 爆破", HostIDs: []string{"h1", "h1", ""}, From: from, To: from.Add(time.Hour)}, "u1")
	if err != nil || len(item.HostIDs) != 1 {
		t.Fatalf("create: %+v %v", item, err)
	}
	at := from.Add(2 * time.Hour)
	got, err := store.AddItems(ctx, item.ID, []Item{
		{Layer: LayerHost, RefID: "e1", HostID: "h2", At: at, Summary: "root login"},
		{Layer: LayerHost, RefID: "e1", HostID: "h2", At: at},
	}, "u1")
	if err != nil || len(got.Items) != 1 || len(got.HostIDs) != 2 || !got.To.After(at) {
		t.Fatalf("add: %+v %v", got, err)
	}
	if _, err := store.AddItems(ctx, item.ID, []Item{{Layer: "bogus", RefID: "x", At: at}}, "u1"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad layer: %v", err)
	}
	closed := true
	got, err = store.Update(ctx, item.ID, Input{Name: "renamed", HostIDs: got.HostIDs, From: got.From, To: got.To, Closed: &closed})
	if err != nil || got.Name != "renamed" || got.ClosedAt == nil {
		t.Fatalf("update: %+v %v", got, err)
	}
	list, err := store.List(ctx)
	if err != nil || len(list) != 1 || list[0].ItemCount != 1 {
		t.Fatalf("list: %+v %v", list, err)
	}
	got, err = store.RemoveItem(ctx, item.ID, got.Items[0].ID)
	if err != nil || len(got.Items) != 0 {
		t.Fatalf("remove: %+v %v", got, err)
	}
	if _, err := store.Get(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func buildPackage(t *testing.T, key []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	parts := []Part{
		TextPart("README.txt", "hello"),
		JSONPart("investigation.json", map[string]string{"name": "x"}),
		LinesPart("host-events.jsonl", []map[string]int{{"a": 1}, {"a": 2}}),
	}
	if err := WritePackage(&buffer, "investigation", "x", "admin", time.Now(), key, parts); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func rewrite(t *testing.T, raw []byte, change func(name string, body []byte) ([]byte, bool)) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, file := range reader.File {
		body, _ := file.Open()
		data, _ := io.ReadAll(body)
		body.Close()
		data, keep := change(file.Name, data)
		if !keep {
			continue
		}
		entry, _ := writer.Create(file.Name)
		entry.Write(data)
	}
	writer.Close()
	return out.Bytes()
}

func TestEvidencePackageVerify(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	raw := buildPackage(t, key)
	check, err := Verify(bytes.NewReader(raw), int64(len(raw)), key)
	if err != nil || !check.Intact || check.Signature != "valid" || check.Files != 3 || check.Kind != "investigation" {
		t.Fatalf("clean package: %+v %v", check, err)
	}
	if check, _ := Verify(bytes.NewReader(raw), int64(len(raw)), []byte("other-key-other-key-other-key-00")); check.Signature != "invalid" {
		t.Fatalf("wrong key: %+v", check)
	}
	if check, _ := Verify(bytes.NewReader(raw), int64(len(raw)), nil); check.Signature != "unchecked" || !check.Intact {
		t.Fatalf("no key: %+v", check)
	}
	tampered := rewrite(t, raw, func(name string, body []byte) ([]byte, bool) {
		if name == "host-events.jsonl" {
			return append(body, []byte("{\"a\":3}\n")...), true
		}
		if name == "README.txt" {
			return nil, false
		}
		return body, true
	})
	tampered = rewrite(t, tampered, func(name string, body []byte) ([]byte, bool) { return body, true })
	check, err = Verify(bytes.NewReader(tampered), int64(len(tampered)), key)
	if err != nil || check.Intact || len(check.Changed) != 1 || len(check.Missing) != 1 {
		t.Fatalf("tampered: %+v %v", check, err)
	}

	if _, err := Verify(bytes.NewReader([]byte("not a zip")), 9, key); !errors.Is(err, ErrNotPackage) {
		t.Fatalf("garbage: %v", err)
	}
	if err := WritePackage(io.Discard, "k", "t", "u", time.Now(), key, []Part{TextPart(manifestName, "x")}); err == nil {
		t.Fatal("reserved name accepted")
	}
}
