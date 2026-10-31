package backupcenter

import (
	"os"
	"testing"
	"time"
)

func TestPolicyCronValidationAndDue(t *testing.T) {
	base := Policy{Enabled: true, Name: "nightly", Source: Source{Kind: SourceFiles, Name: "files", Path: "/data/files"}, StorageID: "local", Schedule: "cron", Cron: "15 2 * * 1-5", RetentionCount: 7}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	if !PolicyDue(base, time.Date(2026, time.July, 6, 2, 15, 0, 0, time.UTC)) {
		t.Fatal("weekday cron should be due")
	}
	if PolicyDue(base, time.Date(2026, time.July, 5, 2, 15, 0, 0, time.UTC)) {
		t.Fatal("weekend cron should not be due")
	}
	base.Cron = "2; rm -rf /"
	if base.Validate() == nil {
		t.Fatal("unsafe cron accepted")
	}
}

func TestMain(m *testing.M) {
	policyZone = time.UTC
	os.Exit(m.Run())
}

func TestNextPolicyRunUsesPanelZoneAndManualHasNoRun(t *testing.T) {
	policy := Policy{Enabled: true, Name: "daily", Source: Source{Kind: SourceFiles, Name: "files", Path: "/data/files"}, StorageID: "local", Schedule: "daily", RetentionCount: 1}
	next := NextPolicyRun(policy, time.Date(2026, time.July, 6, 12, 30, 0, 0, time.FixedZone("CST", 8*60*60)))
	if next == nil || !next.Equal(time.Date(2026, time.July, 7, policyHour, 0, 0, 0, time.UTC)) {
		t.Fatalf("next daily run = %v", next)
	}
	policy.Schedule = "manual"
	if NextPolicyRun(policy, time.Now()) != nil {
		t.Fatal("manual policy unexpectedly has a next run")
	}
}
