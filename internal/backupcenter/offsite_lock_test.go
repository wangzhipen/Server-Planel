package backupcenter

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

func TestOffsiteLockSettingsAreValidated(t *testing.T) {
	offsite, _, _, _ := newOffsiteFixture(t)
	ctx := context.Background()
	s3 := OffsiteTarget{Name: "cos", Kind: OffsiteS3, Endpoint: "https://cos.example.com", Bucket: "b", AccessKey: "AK", Enabled: true}
	bad := []OffsiteTarget{s3, s3, {Name: "box", Kind: OffsiteSFTP, Host: "h", Username: "u", Path: "/b", LockDays: 7}}
	bad[0].LockDays = 3651
	bad[1].LockDays, bad[1].LockMode = 7, "forever"
	for _, target := range bad {
		if _, err := offsite.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: target, SecretKey: "SK", Password: "pw"}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v accepted: %v", target, err)
		}
	}
	s3.LockDays = 30
	saved, err := offsite.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: s3, SecretKey: "SK"})
	if err != nil || saved.LockMode != LockGovernance {
		t.Fatalf("%+v %v", saved, err)
	}
	s3.ID, s3.LockDays, s3.LockMode = saved.ID, 0, LockCompliance
	saved, err = offsite.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: s3})
	if err != nil || saved.LockMode != "" {
		t.Fatalf("without lock days the mode must clear: %+v %v", saved, err)
	}
}

func TestOffsiteRotationLeavesLockedCopies(t *testing.T) {
	offsite, bucket, root, _ := newOffsiteFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 9, 8, 0, 0, 0, time.UTC)
	offsite.Now = func() time.Time { return now }
	target, err := offsite.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "cos", Kind: OffsiteS3, Endpoint: "https://cos.example.com", Bucket: "b", AccessKey: "AK", Enabled: true, LockDays: 10, LockMode: LockCompliance}, SecretKey: "SK"})
	if err != nil {
		t.Fatal(err)
	}
	item := writeArtifact(t, offsite.Center, root, "a1", bytes.Repeat([]byte("x"), 100), now.Add(time.Minute))
	now = now.Add(2 * time.Minute)
	offsite.Pass(ctx)
	copies, _ := offsite.Copies(ctx, target.ID)
	if len(copies) != 1 || copies[0].State != CopyUploaded {
		t.Fatalf("copies %+v", copies)
	}
	key := copies[0].RemoteKey
	if err := offsite.Center.Repository.DeleteArtifact(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	// The local backup is gone, but the copy is locked for 10 days.
	now = now.Add(9 * 24 * time.Hour)
	offsite.Pass(ctx)
	offsite.Pass(ctx)
	if _, ok := bucket.objects[key]; !ok {
		t.Fatal("a locked copy was deleted")
	}
	if err := offsite.DeleteTarget(ctx, offsiteAdmin, target.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := bucket.objects[key]; !ok {
		t.Fatal("removing the target deleted a locked copy")
	}
}

func TestOffsiteRotationRemovesCopiesOnceTheLockEnds(t *testing.T) {
	offsite, bucket, root, _ := newOffsiteFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 9, 8, 0, 0, 0, time.UTC)
	offsite.Now = func() time.Time { return now }
	target, err := offsite.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "cos", Kind: OffsiteS3, Endpoint: "https://cos.example.com", Bucket: "b", AccessKey: "AK", Enabled: true, LockDays: 3}, SecretKey: "SK"})
	if err != nil {
		t.Fatal(err)
	}
	item := writeArtifact(t, offsite.Center, root, "a1", []byte("data"), now.Add(time.Minute))
	now = now.Add(2 * time.Minute)
	offsite.Pass(ctx)
	copies, _ := offsite.Copies(ctx, target.ID)
	if len(copies) != 1 {
		t.Fatalf("copies %+v", copies)
	}
	if err := offsite.Center.Repository.DeleteArtifact(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	now = now.Add(4 * 24 * time.Hour)
	// The first pass re-verifies the day-old copy; the next one removes it.
	offsite.Pass(ctx)
	offsite.Pass(ctx)
	if _, ok := bucket.objects[copies[0].RemoteKey]; ok {
		after, _ := offsite.Copies(ctx, target.ID)
		t.Fatalf("the copy outlived its lock and its local backup: %+v", after)
	}
}
