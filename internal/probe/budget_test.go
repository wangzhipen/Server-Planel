package probe

import (
	"testing"
	"time"
)

func TestErrorBudgetCountsDowntimeAgainstTheSLO(t *testing.T) {
	// 99.9 % over 30 days allows 43.2 minutes; 99.95 % used half of them.
	budget := errorBudget(99.9, 99.95, 40*24*time.Hour)
	if budget.Days != 30 || budget.AllowedMinutes != 43.2 || budget.UsedMinutes != 21.6 || budget.Remaining != 50 {
		t.Fatalf("budget = %+v", budget)
	}
	if broken := errorBudget(99.9, 99.8, 30*24*time.Hour); broken.Remaining >= 0 {
		t.Fatalf("a broken SLO has no budget left: %+v", broken)
	}
	if young := errorBudget(99, 100, 10*24*time.Hour); young.Days != 10 || young.Remaining != 100 {
		t.Fatalf("a ten-day-old check: %+v", young)
	}
}
