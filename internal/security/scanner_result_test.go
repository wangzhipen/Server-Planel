package security

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hostlimit"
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

func TestContainerWorkerReportsTrivyFailure(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	docker := "#!/bin/sh\ncase $1 in info) exit 0;; ps) case \"$*\" in *--format*) echo test-image;; *) echo c1;; esac;; inspect) printf '/demo\\tnginx\\tfalse\\tbridge\\t\\t\\t\\t\\t[]\\n';; esac\n"
	for name, body := range map[string]string{"docker": docker, "trivy": "#!/bin/sh\necho 'download failed' >&2\nexit 1\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.HasPrefix(containerJobBody, hostlimit.Prefix) {
		t.Fatal("worker preamble changed; inspect test isolation")
	}
	script := testShellPath(t, dir, filepath.Dir(sh)) + "ss() { :; }\nSPL=\"\"\n" + strings.TrimPrefix(containerJobBody, hostlimit.Prefix)
	output, err := exec.Command(sh, "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, output)
	}
	report, ok := parseContainers(string(output))
	if !ok || !report.Incomplete || report.TrivyComplete {
		t.Fatalf("worker hid scanner failure: %+v %s", report, output)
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
