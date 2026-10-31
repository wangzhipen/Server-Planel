package backupcenter

import (
	"testing"
	"time"
)

func TestPolicyPendingMakesUpAMissedRun(t *testing.T) {
	policy := Policy{ID: "p", Schedule: "daily", Enabled: true, CreatedAt: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)}
	// The panel was down at 02:00 and came back at 10:30.
	now := time.Date(2026, 7, 6, 10, 30, 0, 0, time.UTC)
	if !policyPending(policy, nil, now) {
		t.Fatal("a missed run must be made up")
	}
	done := []Artifact{{PolicyID: "p", State: ArtifactSucceeded, CreatedAt: time.Date(2026, 7, 6, 2, 1, 0, 0, time.UTC)}}
	if policyPending(policy, done, now) {
		t.Fatal("today's run is already done")
	}
	if !policyPending(policy, done, now.AddDate(0, 0, 1)) {
		t.Fatal("tomorrow's run is due")
	}
}

func TestPolicyPendingRetriesFailuresWithinABudget(t *testing.T) {
	policy := Policy{ID: "p", Schedule: "daily", Enabled: true}
	at := func(hour, minute int) time.Time { return time.Date(2026, 7, 6, hour, minute, 0, 0, time.UTC) }
	failed := []Artifact{{PolicyID: "p", State: ArtifactFailed, CreatedAt: at(2, 1)}}
	if policyPending(policy, failed, at(2, 10)) {
		t.Fatal("too soon after the failure")
	}
	if !policyPending(policy, failed, at(2, 40)) {
		t.Fatal("a failure is retried after the backoff")
	}
	failed = append(failed, Artifact{PolicyID: "p", State: ArtifactFailed, CreatedAt: at(2, 40)}, Artifact{PolicyID: "p", State: ArtifactInterrupted, CreatedAt: at(3, 20)})
	if policyPending(policy, failed, at(8, 0)) {
		t.Fatal("the retry budget is used up")
	}
	running := []Artifact{{PolicyID: "p", State: ArtifactRunning, CreatedAt: at(2, 1)}}
	if policyPending(policy, running, at(2, 40)) {
		t.Fatal("a running backup is not started twice")
	}
	cancelled := []Artifact{{PolicyID: "p", State: ArtifactCancelled, CreatedAt: at(2, 1)}}
	if policyPending(policy, cancelled, at(9, 0)) {
		t.Fatal("a cancel by the operator is respected until the next period")
	}
}

func TestLastPolicyTime(t *testing.T) {
	daily := Policy{Schedule: "daily"}
	if got := lastPolicyTime(daily, time.Date(2026, 7, 6, 1, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 7, 5, policyHour, 0, 0, 0, time.UTC)) {
		t.Fatalf("daily=%v", got)
	}
	weekly := Policy{Schedule: "weekly"} // 2026-07-06 is a Monday
	if got := lastPolicyTime(weekly, time.Date(2026, 7, 6, 1, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 6, 29, policyHour, 0, 0, 0, time.UTC)) {
		t.Fatalf("weekly before the hour=%v", got)
	}
	if got := lastPolicyTime(weekly, time.Date(2026, 7, 9, 1, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 7, 6, policyHour, 0, 0, 0, time.UTC)) {
		t.Fatalf("weekly=%v", got)
	}
	cron := Policy{Schedule: "cron", Cron: "30 4 * * *", Enabled: true}
	if got := lastPolicyTime(cron, time.Date(2026, 7, 6, 4, 29, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 7, 5, 4, 30, 0, 0, time.UTC)) {
		t.Fatalf("cron=%v", got)
	}
}

func TestPolicyPendingIgnoresTheTimeBeforeThePolicyExisted(t *testing.T) {
	policy := Policy{ID: "p", Schedule: "daily", Enabled: true, CreatedAt: time.Date(2026, 7, 6, 9, 0, 0, 0, time.UTC)}
	if policyPending(policy, nil, time.Date(2026, 7, 6, 10, 0, 0, 0, time.UTC)) {
		t.Fatal("a policy created today waits for its first scheduled time")
	}
}
