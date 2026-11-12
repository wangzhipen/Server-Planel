package backupcenter

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestCoverage321AndAddPolicyOffsite(t *testing.T) {
	offsite, _, root, _ := newOffsiteFixture(t)
	center := offsite.Center
	center.Offsite = offsite
	ctx := context.Background()
	now := time.Now()
	for _, id := range []string{"p1", "p2", "p3"} {
		policy := Policy{ID: id, Name: "policy " + id, Source: Source{Kind: SourceFiles, Name: id, Path: root}, StorageID: "local", Schedule: "daily", Enabled: true, CreatedAt: now.AddDate(0, 0, -3)}
		if err := center.Repository.SavePolicy(ctx, policy); err != nil {
			t.Fatal(err)
		}
	}
	for _, pair := range [][2]string{{"a-old", "p1"}, {"a1", "p1"}, {"a2", "p2"}} {
		created := now.Add(-time.Hour)
		if pair[0] == "a-old" {
			created = now.Add(-30 * time.Hour)
		}
		item := writeArtifact(t, center, root, pair[0], []byte("backup "+pair[0]), created)
		item.PolicyID = pair[1]
		if err := center.Repository.SaveArtifact(ctx, item); err != nil {
			t.Fatal(err)
		}
	}

	// No offsite target at all: everything with a backup is local only.
	report, err := center.CoverageForActor(ctx, offsiteAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if report.Local != 2 || report.OK != 0 || report.Items[0].State != "local" || report.Items[2].State != "none" || report.Items[0].Copies != 2 {
		t.Fatalf("report %+v", report)
	}

	target, err := offsite.SaveTarget(ctx, offsiteAdmin, OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "cos", Kind: OffsiteS3, Endpoint: "https://cos.example.com", Bucket: "b", AccessKey: "AK", Scope: "manual", Enabled: true}, SecretKey: "SK"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := center.AddPolicyOffsite(ctx, hosts.User{ID: "u2", Role: "user"}, target.ID, "p1"); err == nil {
		t.Fatal("a non-admin changed a target")
	}
	if _, _, err := center.AddPolicyOffsite(ctx, offsiteAdmin, target.ID, "missing"); err == nil {
		t.Fatal("unknown policy accepted")
	}
	changed, copied, err := center.AddPolicyOffsite(ctx, offsiteAdmin, target.ID, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if changed.Scope != "policies" || len(changed.PolicyIDs) != 1 || copied == nil || copied.Ref != "a1" {
		t.Fatalf("target %+v copy %+v", changed, copied)
	}
	report, _ = center.CoverageForActor(ctx, offsiteAdmin)
	p1 := findCoverage(report, "p1")
	if p1.State != "stale" || p1.Pending != 1 || len(p1.Targets) != 1 {
		t.Fatalf("pending p1 %+v", p1)
	}

	offsite.Pass(ctx)
	report, _ = center.CoverageForActor(ctx, offsiteAdmin)
	p1 = findCoverage(report, "p1")
	if p1.State != "ok" || p1.Copies != 3 || len(p1.Media) != 2 || p1.OffsiteAt == nil || !p1.Offsite {
		t.Fatalf("uploaded p1 %+v", p1)
	}
	if p2 := findCoverage(report, "p2"); p2.State != "local" || len(p2.Targets) != 0 {
		t.Fatalf("p2 %+v", p2)
	}
	if report.OK != 1 || report.Local != 1 {
		t.Fatalf("counts %+v", report)
	}

	// Adding again changes nothing and keeps the list short.
	again, _, err := center.AddPolicyOffsite(ctx, offsiteAdmin, target.ID, "p1")
	if err != nil || len(again.PolicyIDs) != 1 {
		t.Fatalf("again %+v %v", again, err)
	}
	// A policy without a backup is added without a copy.
	if _, copied, err := center.AddPolicyOffsite(ctx, offsiteAdmin, target.ID, "p3"); err != nil || copied != nil {
		t.Fatalf("p3 %+v %v", copied, err)
	}

	// A disabled target is refused.
	stored, sealed, _ := offsite.Store.GetTarget(ctx, target.ID)
	stored.Enabled = false
	_ = offsite.Store.SaveTarget(ctx, stored, sealed)
	if _, _, err := center.AddPolicyOffsite(ctx, offsiteAdmin, target.ID, "p2"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disabled target: %v", err)
	}
	// Disabled targets do not count: p1 falls back to local only.
	report, _ = center.CoverageForActor(ctx, offsiteAdmin)
	if p1 := findCoverage(report, "p1"); p1.State != "local" || len(report.Targets) != 0 {
		t.Fatalf("disabled target still counted %+v", p1)
	}
}

func findCoverage(report CoverageReport, policyID string) Coverage {
	for _, item := range report.Items {
		if item.PolicyID == policyID {
			return item
		}
	}
	return Coverage{}
}
