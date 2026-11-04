package backupcenter

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestOffsiteFetchRejectsDiskExhaustionWithoutPublishing(t *testing.T) {
	o, _, root, _ := newOffsiteFixture(t)
	ctx := context.Background()
	target, err := o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "space", Kind: OffsiteS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "a", Enabled: true}, SecretKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	a := writeArtifact(t, o.Center, root, "space", []byte("backup"), target.CreatedAt.Add(time.Second))
	o.Pass(ctx)
	copies, _ := o.Copies(ctx, target.ID)
	if len(copies) != 1 {
		t.Fatal(copies)
	}
	if err := os.Remove(a.Path); err != nil {
		t.Fatal(err)
	}
	for _, before := range []bool{true, false} {
		calls := 0
		o.freeBytes = func(string) (int64, bool) {
			calls++
			if before || calls > 1 {
				return backupReserve - 1, true
			}
			return backupReserve + 1000, true
		}
		if _, err := o.FetchArtifact(ctx, offsiteAdmin, copies[0].ID); !errors.Is(err, errBackupDiskFull) {
			t.Fatalf("before=%v: %v", before, err)
		}
		if _, err := os.Stat(a.Path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("failed fetch published an archive")
		}
	}
}

func TestOffsiteCoverageRequiresRecentCompletedPanelCopy(t *testing.T) {
	o, _, _, panelDir := newOffsiteFixture(t)
	ctx := context.Background()
	target, err := o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "coverage", Kind: OffsiteS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "a", Enabled: true, PanelBackups: true}, SecretKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if s := o.Summary(ctx); s.PanelCovered || len(s.Warnings) == 0 {
		t.Fatal("configuration alone claimed coverage")
	}
	if err := os.WriteFile(panelDir+"/panel.tar", []byte("bundle"), 0600); err != nil {
		t.Fatal(err)
	}
	o.Pass(ctx)
	if s := o.Summary(ctx); !s.PanelCovered || s.Uploaded != 1 {
		t.Fatal(s)
	}
	o.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if s := o.Summary(ctx); s.PanelCovered || s.Uploaded != 0 {
		t.Fatal("stale copy claimed coverage", s)
	}
	target.Enabled = false
	_, err = o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: target})
	if err != nil {
		t.Fatal(err)
	}
	if s := o.Summary(ctx); s.PanelCovered || s.Uploaded != 0 {
		t.Fatal("disabled target claimed coverage", s)
	}
}

func TestOffsiteKnownCorruptCopyIsExcludedFromCoverage(t *testing.T) {
	o, bucket, root, _ := newOffsiteFixture(t)
	ctx := context.Background()
	target, err := o.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "corrupt", Kind: OffsiteS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "a", Enabled: true}, SecretKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	a := writeArtifact(t, o.Center, root, "corrupt", []byte("backup"), target.CreatedAt.Add(time.Second))
	o.Pass(ctx)
	copies, _ := o.Copies(ctx, target.ID)
	if len(copies) != 1 {
		t.Fatal(copies)
	}
	bucket.objects[copies[0].RemoteKey] = []byte("broken")
	if err := os.Remove(a.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := o.FetchArtifact(ctx, offsiteAdmin, copies[0].ID); !errors.Is(err, ErrChecksum) {
		t.Fatal(err)
	}
	if s := o.Summary(ctx); s.Uploaded != 0 || s.Failed != 1 {
		t.Fatal("known corrupt object counted", s)
	}
}
