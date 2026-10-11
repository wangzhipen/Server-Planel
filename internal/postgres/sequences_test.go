package postgres

import "testing"

func TestSequenceRepairNeverRegressesOrAcceptsUnknownTable(t *testing.T) {
	for _, tc := range []struct {
		last, max, want int64
		changed         bool
	}{{16, 21, 21, true}, {30, 21, 30, false}, {1, 0, 1, false}, {21, 21, 21, false}} {
		n, c := sequenceAdvance(tc.last, tc.max)
		if n != tc.want || c != tc.changed {
			t.Fatalf("advance(%d,%d)=%d,%v", tc.last, tc.max, n, c)
		}
	}
	if !sequenceTarget("software_task_events") || sequenceTarget("users; DROP TABLE users") || sequenceTarget("external_table") {
		t.Fatal("maintenance scope is not closed")
	}
}
