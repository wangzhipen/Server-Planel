package backupcenter

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/objstore"
)

func TestOffsiteRemoteMissingAndRecovery(t *testing.T) {
	o, b, _, panel := newOffsiteFixture(t)
	ctx := context.Background()
	target, err := o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "verify", Kind: OffsiteS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "a", Enabled: true, PanelBackups: true}, SecretKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(panel+"/latest.tar", []byte("bundle"), 0600); err != nil {
		t.Fatal(err)
	}
	o.Pass(ctx)
	copies, _ := o.Copies(ctx, target.ID)
	if len(copies) != 1 {
		t.Fatal(copies)
	}
	original := append([]byte(nil), b.objects[copies[0].RemoteKey]...)
	b.Remove(ctx, copies[0].RemoteKey)
	now := time.Now().Add(11 * time.Minute)
	o.Now = func() time.Time { return now }
	o.Pass(ctx)
	if s := o.Summary(ctx); s.Uploaded != 0 || s.PanelCovered || s.Failed != 1 {
		t.Fatal("missing remote still protected", s)
	}
	copies, _ = o.Copies(ctx, target.ID)
	if copies[0].Error == "" {
		t.Fatal("remote verification failure was not persisted")
	}
	// A transient error must not turn into an upload or lose the original
	// upload timestamp/key. A later metadata success clears the warning.
	b.objects[copies[0].RemoteKey] = original
	now = now.Add(3 * time.Minute)
	o.Pass(ctx)
	if s := o.Summary(ctx); s.Uploaded != 1 || !s.PanelCovered || s.Failed != 0 {
		t.Fatal("remote recovery not reflected", s)
	}
	b.fail = errors.New("storage unreachable")
	now = now.Add(11 * time.Minute)
	o.Pass(ctx)
	if s := o.Summary(ctx); s.Uploaded != 0 || s.PanelCovered {
		t.Fatal("unreachable remote still protected", s)
	}
	if _, err = o.RetryCopy(ctx, offsiteAdmin, copies[0].ID); err != nil {
		t.Fatal("manual repair must remain available", err)
	}
}

type inspectionOverride struct {
	objstore.Store
	inspect func(context.Context, string) (int64, error)
}

func (s inspectionOverride) ObjectSize(ctx context.Context, key string) (int64, error) {
	return s.inspect(ctx, key)
}

func TestOffsiteVerificationBudgetAndStaleOwner(t *testing.T) {
	o, b, _, _ := newOffsiteFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	o.Now = func() time.Time { return now }
	for i := 0; i < 6; i++ {
		key := string(rune('a' + i))
		uploaded := now.Add(-35 * time.Minute)
		if err := o.Store.SaveCopy(ctx, OffsiteCopy{ID: key, TargetID: "t", State: CopyUploaded, RemoteKey: key, Size: 1, UpdatedAt: uploaded, UploadedAt: &uploaded}); err != nil {
			t.Fatal(err)
		}
	}
	copies, _ := o.Store.ListCopies(ctx, "t")
	calls := 0
	store := inspectionOverride{Store: b, inspect: func(_ context.Context, key string) (int64, error) {
		calls++
		if key == copies[0].RemoteKey {
			current, _ := o.findCopy(ctx, copies[0].ID)
			next := current
			next.State = CopyPending
			next.UpdatedAt = now.Add(time.Second)
			if ok, err := o.Store.SwapCopy(ctx, current, next); !ok || err != nil {
				t.Fatal(ok, err)
			}
		}
		return 1, nil
	}}
	o.verifyRemoteCopies(copies, func() objstore.Store { return store }, &offsiteVerificationBudget{ctx: ctx, remaining: 20})
	if calls != 4 {
		t.Fatalf("metadata calls=%d want per-target maximum 4", calls)
	}
	item, _ := o.findCopy(ctx, copies[0].ID)
	if item.State != CopyPending {
		t.Fatal("obsolete inspector overwrote newer state", item)
	}
}

type raceRemovalStore struct {
	OffsiteStore
	beforeClaim func(OffsiteCopy)
}

func (s raceRemovalStore) SwapCopy(ctx context.Context, old, next OffsiteCopy) (bool, error) {
	if next.State == CopyDeleting {
		s.beforeClaim(old)
		return false, nil
	}
	return s.OffsiteStore.SwapCopy(ctx, old, next)
}

func TestOffsiteStaleRetentionCannotDeleteRepairedRemoteObject(t *testing.T) {
	o, b, root, _ := newOffsiteFixture(t)
	ctx := context.Background()
	target, err := o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "retention", Kind: OffsiteS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "a", Enabled: true}, SecretKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	a := writeArtifact(t, o.Center, root, "retention", []byte("saved"), target.CreatedAt.Add(time.Second))
	o.Pass(ctx)
	copies, _ := o.Copies(ctx, target.ID)
	if len(copies) != 1 {
		t.Fatal(copies)
	}
	if err = o.Center.Repository.DeleteArtifact(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	base := o.Store
	o.Store = raceRemovalStore{OffsiteStore: base, beforeClaim: func(old OffsiteCopy) {
		next := old
		next.State = CopyUploading
		next.UpdatedAt = old.UpdatedAt.Add(time.Second)
		if ok, err := base.SwapCopy(ctx, old, next); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}}
	o.Pass(ctx)
	if _, exists := b.objects[copies[0].RemoteKey]; !exists {
		t.Fatal("stale retention deleted the concurrently repaired object")
	}
}

func TestOffsiteExpiredCleanupResumesAfterWorkerRestart(t *testing.T) {
	o, b, _, _ := newOffsiteFixture(t)
	ctx := context.Background()
	target, err := o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "cleanup", Kind: OffsiteS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "a", Enabled: true}, SecretKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-5 * time.Minute)
	expiry := old.Add(time.Minute)
	copy := OffsiteCopy{ID: "cleanup-copy", TargetID: target.ID, Kind: copyArtifact, Ref: "gone", RemoteKey: "old-backup", State: CopyDeleting, UpdatedAt: old, NextAttemptAt: &expiry}
	if err = o.Store.SaveCopy(ctx, copy); err != nil {
		t.Fatal(err)
	}
	b.objects[copy.RemoteKey] = []byte("old")
	restarted := &Offsite{Center: o.Center, Store: o.Store, Sealer: o.Sealer, open: o.open}
	restarted.Pass(ctx)
	if copies, _ := o.Copies(ctx, target.ID); len(copies) != 0 {
		t.Fatal("expired cleanup was not resumed", copies)
	}
	if _, exists := b.objects[copy.RemoteKey]; exists {
		t.Fatal("remote cleanup did not finish")
	}
}
