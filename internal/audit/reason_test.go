package audit

import (
	"strings"
	"testing"
)

func TestReason(t *testing.T) {
	if got := Reason("\n  nginx: [emerg] unknown directive\nexit status 1", 0); got != "nginx: [emerg] unknown directive" {
		t.Fatalf("first line: %q", got)
	}
	if got := Reason("mysql -u root password=hunter2 failed", 0); strings.Contains(got, "hunter2") {
		t.Fatalf("secret kept: %q", got)
	}
	if got := Reason(strings.Repeat("é", 50), 10); got != strings.Repeat("é", 10)+"…" {
		t.Fatalf("cut: %q", got)
	}
}
