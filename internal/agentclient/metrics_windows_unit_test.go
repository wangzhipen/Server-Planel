//go:build windows

package agentclient

import "testing"

func TestMemoryPercentNormalizesWindowsWorkingSet(t *testing.T) {
	if got := memoryPercent(512, 2048); got != 25 {
		t.Fatalf("memory percent = %v, want 25", got)
	}
	if got := memoryPercent(512, 0); got != 0 {
		t.Fatalf("zero-total memory percent = %v, want 0", got)
	}
}
