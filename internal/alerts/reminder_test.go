package alerts

import (
	"testing"
	"time"
)

func TestRemindersDue(t *testing.T) {
	cases := map[time.Duration]int{
		30 * time.Minute: 0,
		time.Hour:        1,
		5 * time.Hour:    2,
		13 * time.Hour:   3,
		25 * time.Hour:   4,
		49 * time.Hour:   5,
		73 * time.Hour:   6,
	}
	for elapsed, want := range cases {
		if got := remindersDue(elapsed); got != want {
			t.Errorf("remindersDue(%v) = %d, want %d", elapsed, got, want)
		}
	}
}
