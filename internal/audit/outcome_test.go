package audit

import (
	"context"
	"testing"
)

// Events written with another spelling of an outcome used to be rejected
// and silently lost; they are now stored under the canonical word.
func TestRecordNormalizesOutcomeSpellings(t *testing.T) {
	cases := map[string]string{
		"success": "success", "succeeded": "success",
		"failed": "failed", "failure": "failed", "timeout": "failed", "failed_data_retained": "failed",
		"denied": "denied", "unverified": "unverified", "planned": "planned",
		"started": "started", "accepted": "started", "cancelled": "cancelled", "canceled": "cancelled",
	}
	for given, want := range cases {
		store := &memoryStore{}
		if err := NewService(store).Record(context.Background(), Event{UserID: "u", Action: "a", Outcome: given}); err != nil {
			t.Fatalf("%s: %v", given, err)
		}
		if got := store.events[0].Outcome; got != want {
			t.Fatalf("%s stored as %q, want %q", given, got, want)
		}
	}
	for _, outcome := range []string{"failed", "denied", "unverified"} {
		if !IsFailedOutcome(outcome) {
			t.Fatalf("%s is a failure", outcome)
		}
	}
	for _, outcome := range []string{"success", "planned", "started", "cancelled"} {
		if IsFailedOutcome(outcome) {
			t.Fatalf("%s is not a failure", outcome)
		}
	}
}
