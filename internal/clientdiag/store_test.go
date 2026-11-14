package clientdiag

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = entry.Write([]byte(content))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestStoreKeepsListsOpensAndDeletes(t *testing.T) {
	store := &Store{Dir: t.TempDir()}
	entry, err := store.Save("u1", "alice", "panel slow\nsince noon", "2.0.387", bytes.NewReader(archive(t, map[string]string{"summary.txt": "ok", "desktop.log": "x", "crash.log.1": "y"})))
	if err != nil {
		t.Fatal(err)
	}
	if entry.Note != "panel slow since noon" || len(entry.Files) != 3 || entry.ExpiresAt.Sub(entry.CreatedAt) != Retention {
		t.Fatalf("entry %+v", entry)
	}
	list, err := store.List()
	if err != nil || len(list) != 1 || list[0].ID != entry.ID {
		t.Fatalf("list %+v %v", list, err)
	}
	_, file, err := store.Open(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(file)
	file.Close()
	if !bytes.HasPrefix(raw, []byte("PK")) {
		t.Fatal("download is not the zip")
	}
	if _, err := store.Delete(entry.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Open(entry.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestStoreRefusesWhatIsNotTheClientsFile(t *testing.T) {
	store := &Store{Dir: t.TempDir()}
	cases := map[string][]byte{
		"not a zip":     []byte("hello"),
		"empty zip":     archive(t, map[string]string{}),
		"other files":   archive(t, map[string]string{"summary.txt": "ok", "../../etc/passwd": "x"}),
		"an executable": archive(t, map[string]string{"run.exe": "MZ"}),
	}
	for name, body := range cases {
		if _, err := store.Save("u1", "alice", "", "", bytes.NewReader(body)); !errors.Is(err, ErrNotZip) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := store.Save("u1", "alice", "", "", io.LimitReader(zeroes{}, MaxFile+10)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized: %v", err)
	}
	for _, id := range []string{"../x", "ABC", strings.Repeat("a", 24) + "/"} {
		if _, _, err := store.Open(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("open %q: %v", id, err)
		}
	}
	if _, err := (&Store{}).List(); !errors.Is(err, ErrNoStorage) {
		t.Fatalf("no directory: %v", err)
	}
}

type zeroes struct{}

func (zeroes) Read(buffer []byte) (int, error) {
	for index := range buffer {
		buffer[index] = 0
	}
	return len(buffer), nil
}

func TestStoreDropsExpiredUploads(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	store := &Store{Dir: t.TempDir(), Now: func() time.Time { return now }}
	entry, err := store.Save("u1", "alice", "", "", bytes.NewReader(archive(t, map[string]string{"summary.txt": "ok"})))
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(Retention + time.Minute)
	if list, _ := store.List(); len(list) != 0 {
		t.Fatalf("expired upload listed: %+v", list)
	}
	if _, _, err := store.Open(entry.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired upload opened: %v", err)
	}
}
