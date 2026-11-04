package backupcenter

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/objstore"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
)

type fakeBucket struct {
	mu      sync.Mutex
	objects map[string][]byte
	fail    error
}

type fakeWriter struct {
	bucket  *fakeBucket
	name    string
	buffer  bytes.Buffer
	aborted bool
}

func (w *fakeWriter) Write(p []byte) (int, error) { return w.buffer.Write(p) }
func (w *fakeWriter) Abort(error) error           { w.aborted = true; return nil }
func (w *fakeWriter) Close() error {
	if w.aborted {
		return nil
	}
	w.bucket.mu.Lock()
	defer w.bucket.mu.Unlock()
	w.bucket.objects[w.name] = append([]byte(nil), w.buffer.Bytes()...)
	return nil
}

func (b *fakeBucket) Create(_ context.Context, name string) (io.WriteCloser, error) {
	if b.fail != nil {
		return nil, b.fail
	}
	return &fakeWriter{bucket: b, name: name}, nil
}

func (b *fakeBucket) Open(_ context.Context, name string) (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, ok := b.objects[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (b *fakeBucket) Remove(_ context.Context, name string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.objects, name)
	return nil
}

func (b *fakeBucket) Check(context.Context) error { return b.fail }

func (b *fakeBucket) ObjectSize(_ context.Context, name string) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fail != nil {
		return 0, b.fail
	}
	data, exists := b.objects[name]
	if !exists {
		return 0, os.ErrNotExist
	}
	return int64(len(data)), nil
}

type plainSealer struct{}

func (plainSealer) EncryptSecret(v string) (string, error) { return "sealed:" + v, nil }
func (plainSealer) DecryptSecret(v string) (string, error) {
	return strings.TrimPrefix(v, "sealed:"), nil
}

type fakePanel struct{ dir string }

func (p fakePanel) List() ([]panelbackup.Bundle, error) {
	entries, _ := os.ReadDir(p.dir)
	items := []panelbackup.Bundle{}
	for _, entry := range entries {
		info, _ := entry.Info()
		items = append(items, panelbackup.Bundle{Name: entry.Name(), Size: info.Size(), CreatedAt: info.ModTime()})
	}
	return items, nil
}

func (p fakePanel) Path(name string) (string, error) { return filepath.Join(p.dir, name), nil }

var offsiteAdmin = hosts.User{ID: "u-admin", Role: "admin"}

func newOffsiteFixture(t *testing.T) (*Offsite, *fakeBucket, string, string) {
	t.Helper()
	root := t.TempDir()
	panelDir := t.TempDir()
	center := NewService(NewMemoryRepository(root), root, []string{root}, nil)
	bucket := &fakeBucket{objects: map[string][]byte{}}
	offsite := &Offsite{Center: center, Store: NewMemoryOffsiteStore(), Sealer: plainSealer{}, Panel: fakePanel{dir: panelDir}}
	offsite.open = func(OffsiteTarget, offsiteSecret) (objstore.Store, error) { return bucket, nil }
	return offsite, bucket, root, panelDir
}

func writeArtifact(t *testing.T, center *Service, root, id string, body []byte, created time.Time) Artifact {
	t.Helper()
	path := filepath.Join(root, id+".zip")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	item := Artifact{ID: id, Name: "site files", StorageID: "local", Path: path, Format: "zip", Size: int64(len(body)), Checksum: hex.EncodeToString(sum[:]), CreatedAt: created, State: ArtifactSucceeded, Verification: VerificationVerified}
	if err := center.Repository.SaveArtifact(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	return item
}

func TestOffsiteCopiesEncryptsAndFetchesBack(t *testing.T) {
	offsite, bucket, root, panelDir := newOffsiteFixture(t)
	ctx := context.Background()
	if _, err := offsite.SaveTarget(ctx, hosts.User{ID: "u2", Role: "user"}, OffsiteTargetInput{}); err == nil {
		t.Fatal("non-admin saved a target")
	}
	if _, err := offsite.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "cos", Kind: OffsiteS3, Endpoint: "https://cos.example.com", Bucket: "b", AccessKey: "AK", Encrypt: true}, SecretKey: "SK"}); err == nil {
		t.Fatal("encryption without a passphrase was accepted")
	}
	target, err := offsite.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "cos", Kind: OffsiteS3, Endpoint: "https://cos.example.com", Bucket: "b", AccessKey: "AK", Encrypt: true, PanelBackups: true, Enabled: true}, SecretKey: "SK", Passphrase: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	if !target.HasSecret || !target.HasPassphrase || target.Scope != "all" {
		t.Fatalf("target %+v", target)
	}
	body := bytes.Repeat([]byte("backup-data "), 5000)
	writeArtifact(t, offsite.Center, root, "a1", []byte("older backup"), target.CreatedAt.Add(-time.Hour))
	item := writeArtifact(t, offsite.Center, root, "a2", body, target.CreatedAt.Add(time.Minute))
	if err := os.WriteFile(filepath.Join(panelDir, "panel-backup-20261026T030000Z.tar.gz"), []byte("panel bundle"), 0o600); err != nil {
		t.Fatal(err)
	}

	offsite.Pass(ctx)
	copies, _ := offsite.Copies(ctx, target.ID)
	if len(copies) != 2 {
		t.Fatalf("copies %+v (the backup from before the target must not be copied by itself)", copies)
	}
	var artifactCopy OffsiteCopy
	for _, c := range copies {
		if c.State != CopyUploaded || !c.Encrypted || !strings.HasSuffix(c.RemoteKey, ".spenc") {
			t.Fatalf("copy %+v", c)
		}
		if c.Kind == copyArtifact {
			artifactCopy = c
		}
	}
	stored := bucket.objects[artifactCopy.RemoteKey]
	if !panelbackup.IsEncrypted(stored) || bytes.Contains(stored, []byte("backup-data")) {
		t.Fatal("the copy is not encrypted")
	}

	// The local file is lost: fetch it back and check it.
	if err := os.Remove(item.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := offsite.FetchArtifact(ctx, offsiteAdmin, artifactCopy.ID); err != nil {
		t.Fatal(err)
	}
	if restored, _ := os.ReadFile(item.Path); !bytes.Equal(restored, body) {
		t.Fatal("fetched file differs")
	}

	// A copy of a backup deleted locally goes with it (KeepDays 0).
	if err := offsite.Center.Repository.DeleteArtifact(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	offsite.Pass(ctx)
	if _, ok := bucket.objects[artifactCopy.RemoteKey]; ok {
		t.Fatal("remote copy outlived the local backup")
	}
	if summary := offsite.Summary(ctx); summary.Targets != 1 || !summary.PanelCovered || summary.Uploaded != 1 {
		t.Fatalf("summary %+v", summary)
	}
}

func TestOffsiteRetriesWithBackoffThenFails(t *testing.T) {
	offsite, bucket, root, _ := newOffsiteFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 10, 26, 3, 0, 0, 0, time.UTC)
	offsite.Now = func() time.Time { return now }
	target, err := offsite.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "nas", Kind: OffsiteS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "AK", Enabled: true}, SecretKey: "SK"})
	if err != nil {
		t.Fatal(err)
	}
	writeArtifact(t, offsite.Center, root, "a1", []byte("x"), now.Add(time.Minute))
	bucket.fail = errors.New("connection refused")
	var notified int
	offsite.Notify = func(context.Context, string, string) { notified++ }
	offsite.Pass(ctx)
	copies, _ := offsite.Copies(ctx, target.ID)
	if len(copies) != 1 || copies[0].State != CopyPending || copies[0].Attempts != 1 || copies[0].NextAttemptAt == nil {
		t.Fatalf("after one failure %+v", copies)
	}
	offsite.Pass(ctx) // not due yet
	if copies, _ = offsite.Copies(ctx, target.ID); copies[0].Attempts != 1 {
		t.Fatal("retried before the backoff")
	}
	for i := 0; i < offsiteMaxAttempts; i++ {
		now = now.Add(7 * time.Hour)
		offsite.Pass(ctx)
	}
	copies, _ = offsite.Copies(ctx, target.ID)
	if copies[0].State != CopyFailed || notified != 1 {
		t.Fatalf("copy %+v notified %d", copies[0], notified)
	}
	bucket.fail = nil
	if _, err := offsite.RetryCopy(ctx, offsiteAdmin, copies[0].ID); err != nil {
		t.Fatal(err)
	}
	offsite.Pass(ctx)
	if copies, _ = offsite.Copies(ctx, target.ID); copies[0].State != CopyUploaded {
		t.Fatalf("after retry %+v", copies[0])
	}
}
