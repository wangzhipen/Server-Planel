package backup

import (
	"testing"
	"time"
)

func TestPolicyValidationAndSchedule(t *testing.T) {
	item, err := NewPolicy("daily db", Database, Daily, 7, Local, "", time.Date(2026, 8, 23, 12, 0, 0, 0, time.UTC))
	if err != nil || item.ID == "" || item.NextRun(time.Date(2026, 8, 23, 12, 0, 0, 0, time.UTC)).Day() != 24 {
		t.Fatalf("unexpected policy=%#v err=%v", item, err)
	}
	if _, err := NewPolicy("oss", Database, Daily, 7, OSS, "", time.Now()); err != ErrPolicyInvalid {
		t.Fatalf("expected OSS target validation, got %v", err)
	}
}
