package automation

import (
	"testing"
	"time"
)

func TestWorkflowDueSupportsDailyAndWeeklySchedules(t *testing.T) {
	day := time.Date(2026, 8, 24, 0, 0, 0, 0, time.UTC) // Monday
	if !(Workflow{Enabled: true, Trigger: "schedule", Schedule: "daily"}).Due(day) {
		t.Fatal("daily schedule should be due at midnight")
	}
	if !(Workflow{Enabled: true, Trigger: "schedule", Schedule: "weekly"}).Due(day) {
		t.Fatal("weekly schedule should be due on Monday midnight")
	}
	if (Workflow{Enabled: true, Trigger: "manual", Schedule: "daily"}).Due(day) {
		t.Fatal("manual workflow must not be due")
	}
}
