package backupcenter

import (
	"bytes"
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"os"
	"testing"
	"time"
)

func TestOffsiteRotationKeepsOldAndNewBackupKeys(t *testing.T) {
	o, bucket, root, _ := newOffsiteFixture(t)
	ctx := context.Background()
	target, err := o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "rotation", Kind: OffsiteS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "a", Encrypt: true, Enabled: true}, SecretKey: "secret", Passphrase: "first passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	first := writeArtifact(t, o.Center, root, "old", []byte("old backup"), target.CreatedAt.Add(time.Second))
	o.Pass(ctx)
	copies, err := o.Copies(ctx, target.ID)
	if err != nil || len(copies) != 1 || copies[0].State != CopyUploaded {
		t.Fatalf("initial copy=%+v %v", copies, err)
	}
	old := copies[0]
	target, err = o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: target, Passphrase: "second passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	second := writeArtifact(t, o.Center, root, "new", []byte("new backup"), target.CreatedAt.Add(2*time.Second))
	o.Pass(ctx)
	copies, _ = o.Copies(ctx, target.ID)
	if len(copies) != 2 {
		t.Fatal(copies)
	}
	// Reconstruct the worker so no in-memory key can make the test pass.
	restarted := &Offsite{Center: o.Center, Store: o.Store, Sealer: o.Sealer, open: o.open}
	for _, artifact := range []Artifact{first, second} {
		if err := os.Remove(artifact.Path); err != nil {
			t.Fatal(err)
		}
		var copy OffsiteCopy
		for _, c := range copies {
			if c.Ref == artifact.ID {
				copy = c
			}
		}
		if copy.State != CopyUploaded {
			t.Fatal(copy)
		}
		if _, err := restarted.FetchArtifact(ctx, offsiteAdmin, copy.ID); err != nil {
			t.Fatal(err)
		}
		body, _ := os.ReadFile(artifact.Path)
		if !bytes.Contains(body, []byte(artifact.ID+" backup")) {
			t.Fatal("wrong restored content")
		}
	}
	if len(bucket.objects[old.RemoteKey]) == 0 {
		t.Fatal("old encrypted copy lost")
	}
}

func TestHistoricalPassphraseFetchDoesNotOverwriteStoredKeys(t *testing.T) {
	o, bucket, root, _ := newOffsiteFixture(t)
	ctx := context.Background()
	target, err := o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "legacy", Kind: OffsiteS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "a", Encrypt: true, Enabled: true}, SecretKey: "secret", Passphrase: "replacement passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("historical plaintext")
	artifact := writeArtifact(t, o.Center, root, "legacy", body, time.Now())
	var sealed bytes.Buffer
	if err := panelbackup.Encrypt(&sealed, bytes.NewReader(body), "historical passphrase"); err != nil {
		t.Fatal(err)
	}
	copy := OffsiteCopy{ID: "legacy-copy", TargetID: target.ID, Kind: copyArtifact, Ref: artifact.ID, RemoteKey: "artifacts/legacy.spenc", Encrypted: true, State: CopyUploaded}
	bucket.objects[copy.RemoteKey] = sealed.Bytes()
	if err := o.Store.SaveCopy(ctx, copy); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(artifact.Path); err != nil {
		t.Fatal(err)
	}
	_, before, _ := o.Store.GetTarget(ctx, target.ID)
	if _, err := o.FetchArtifact(ctx, offsiteAdmin, copy.ID); !errors.Is(err, ErrOffsitePassphrase) {
		t.Fatalf("missing key result: %v", err)
	}
	if _, err := o.FetchArtifactWithPassphrase(ctx, offsiteAdmin, copy.ID, "wrong old passphrase"); !errors.Is(err, ErrOffsitePassphrase) {
		t.Fatal("wrong historical passphrase was accepted")
	}
	if _, err := os.Stat(artifact.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid plaintext published")
	}
	if _, err := o.FetchArtifactWithPassphrase(ctx, offsiteAdmin, copy.ID, "historical passphrase"); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(artifact.Path)
	if !bytes.Equal(restored, body) {
		t.Fatal("historical recovery differs")
	}
	_, after, _ := o.Store.GetTarget(ctx, target.ID)
	if before != after {
		t.Fatal("one-use passphrase changed saved keyring")
	}
}
