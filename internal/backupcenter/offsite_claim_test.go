package backupcenter

import (
	"context"
	"testing"
	"time"
)

func TestOffsiteExpiredUploadRecoveryAndFencing(t *testing.T) {
	o, _, root, _ := newOffsiteFixture(t)
	ctx := context.Background()
	target, err := o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "lease", Kind: OffsiteS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "a", Enabled: true}, SecretKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	a := writeArtifact(t, o.Center, root, "lease-backup", []byte("backup"), target.CreatedAt.Add(time.Second))
	c, err := o.CopyArtifact(ctx, offsiteAdmin, a.ID, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	expired := time.Now().Add(-time.Minute)
	c.State = CopyUploading
	c.NextAttemptAt = &expired
	if err := o.Store.SaveCopy(ctx, c); err != nil {
		t.Fatal(err)
	}
	restarted := &Offsite{Center: o.Center, Store: o.Store, Sealer: o.Sealer, open: o.open}
	restarted.Pass(ctx)
	items, _ := o.Store.ListCopies(ctx, target.ID)
	if len(items) != 1 || items[0].State != CopyUploaded {
		t.Fatalf("restart did not recover: %+v", items)
	}
	obsolete := c
	obsolete.State = CopyFailed
	if ok, err := o.Store.SwapCopy(ctx, c, obsolete); err != nil || ok {
		t.Fatalf("stale owner finalized: %v %v", ok, err)
	}
}

func TestOffsiteStaleSnapshotCannotStealRenewedLease(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryOffsiteStore()
	now := time.Now().UTC().Truncate(time.Microsecond)
	expired := now.Add(-time.Minute)
	old := OffsiteCopy{ID: "copy", State: CopyUploading, UpdatedAt: now.Add(-time.Hour), NextAttemptAt: &expired}
	_ = s.SaveCopy(ctx, old)
	renewed := old
	future := now.Add(time.Minute)
	renewed.NextAttemptAt = &future
	if ok, err := s.SwapCopy(ctx, old, renewed); err != nil || !ok {
		t.Fatal(ok, err)
	}
	stolen := old
	stolen.UpdatedAt = now
	if ok, err := s.SwapCopy(ctx, old, stolen); err != nil || ok {
		t.Fatalf("renewed lease stolen: %v %v", ok, err)
	}
}
