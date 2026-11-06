package security

import (
	"context"
	"testing"
)

func TestClamAVNonzeroWithoutStderrIsNotClean(t *testing.T) {
	for _, text := range []string{"__SCAN__ 2\n", "__SCAN__ invalid\n", "__SCAN__ 2\n__ERROR__\n"} {
		report, ok := parseClamAV(text, "quick")
		if !ok || report.Verified || report.Error == "" {
			t.Fatalf("failed scanner accepted: %+v", report)
		}
	}
	for _, text := range []string{"__SCAN__ 0\n", "__SCAN__ 1\n"} {
		report, ok := parseClamAV(text, "quick")
		if !ok || !report.Verified {
			t.Fatalf("valid result rejected: %+v", report)
		}
	}
}

func TestIncompleteImageScanPreservesPreviousVulnerability(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	_, _, err := s.Record(ctx, Event{HostID: "h", Rule: "ctr.image", Fingerprint: "ctr|h|ctr.image|old", Title: "image CVE", Severity: High})
	if err != nil {
		t.Fatal(err)
	}
	report, ok := parseContainers("TRIVY\nTRIVY_ERROR\timage\nTRIVY_FINISHED\n__END__\n")
	if !ok || !report.Incomplete || report.TrivyComplete {
		t.Fatalf("failed scan accepted %+v", report)
	}
	if err := s.recordContainerResults(ctx, "h", report); err != nil {
		t.Fatal(err)
	}
	events, _, _ := s.List(ctx, Filter{Status: "open"})
	if len(events) != 1 {
		t.Fatal("failed image scan closed prior CVE")
	}
	complete, ok := parseContainers("TRIVY\nTRIVY_FINISHED\n__END__\n")
	if !ok || !complete.TrivyComplete || complete.Incomplete {
		t.Fatalf("valid scan rejected: %+v", complete)
	}
	if err := s.recordContainerResults(ctx, "h", complete); err != nil {
		t.Fatal(err)
	}
	events, _, _ = s.List(ctx, Filter{Status: "open"})
	if len(events) != 0 {
		t.Fatal("verified clean image scan did not close old risk")
	}
}
