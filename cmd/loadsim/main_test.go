package main

import (
	"testing"
	"time"
)

func TestComputeSummaryPercentilesAndGzipRatio(t *testing.T) {
	lat := []time.Duration{
		10 * time.Millisecond,
		20 * time.Millisecond,
		30 * time.Millisecond,
		40 * time.Millisecond,
		100 * time.Millisecond,
	}
	s := computeSummary(lat, 0, 2000, 10000, 2*time.Second)
	if s.Requests != 5 || s.Errors != 0 {
		t.Fatalf("unexpected counts: %+v", s)
	}
	if s.P50Ms != 30 {
		t.Fatalf("expected p50=30ms, got %.2f", s.P50Ms)
	}
	if s.GzipSaved < 79.9 || s.GzipSaved > 80.1 {
		t.Fatalf("expected ~80%% gzip saved, got %.2f%%", s.GzipSaved)
	}
}
