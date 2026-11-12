package security

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// scriptOf undoes asRoot to get the script the host runs.
func scriptOf(t *testing.T, wrapped string) string {
	t.Helper()
	script := rootScript(wrapped)
	if script == wrapped {
		t.Fatalf("not an asRoot script: %.80s", wrapped)
	}
	return script
}

func TestParseClamAVState(t *testing.T) {
	state := parseClamAVState(strings.Join([]string{
		"__VERSION__ ClamAV 1.0.7/27455/Tue Nov 11 08:24:51 2026",
		"__FRESHCLAM__ yes",
		"__CONF__ /etc/clamav/freshclam.conf",
		"__DIR__ /var/lib/clamav",
		"__MIRROR__ http://10.0.0.5:8000",
		"__FILE__ main.cvd 170479789 1700000000",
		"__HEADER__ main.cvd ClamAV-VDB:22 Sep 2021 08-56 -0400:62:6647427:90:abc:sig:sigmgr:1632315365",
		"__FILE__ daily.cld 61000000 1794400000",
		"__HEADER__ daily.cld ClamAV-VDB:11 Nov 2026 07-23 +0000:27455:2071312:90:x:y:z:1",
	}, "\n"))
	if !state.Installed || !state.Freshclam || state.Directory != "/var/lib/clamav" || len(state.Mirrors) != 1 || len(state.Files) != 2 {
		t.Fatalf("%+v", state)
	}
	if state.Files[0].Version != 62 || state.Files[0].Signatures != 6647427 || !strings.HasPrefix(state.Files[0].Built, "22 Sep 2021") || state.Files[1].Version != 27455 {
		t.Fatalf("%+v", state.Files)
	}
	if missing := parseClamAVState("__MISSING__\n"); missing.Installed || missing.Files == nil || missing.Mirrors == nil {
		t.Fatalf("%+v", missing)
	}
}

func TestClamAVOfflineInputsAreChecked(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	ran := 0
	service.Runner = func(context.Context, string, string, time.Duration) (string, int, error) { ran++; return "", 0, nil }
	for _, good := range []string{"10.0.0.5", "http://10.0.0.5:8000", "https://mirror.lan/clamav", "mirror.example.com"} {
		if !ValidClamAVMirror(good) {
			t.Errorf("mirror %q refused", good)
		}
	}
	for _, bad := range []string{"http://x/ y", "http://x/?a=b", "ftp://x", "x;reboot", "$(id)", "http://x/../y", "'x'"} {
		if ValidClamAVMirror(bad) {
			t.Errorf("mirror %q accepted", bad)
		}
		if _, err := service.SetClamAVMirror(ctx, "h1", bad); !errors.Is(err, ErrClamAVInput) {
			t.Errorf("mirror %q: %v", bad, err)
		}
	}
	for _, bad := range []string{"", "relative/dir", "/root/../etc", "/root/a b", "/tmp/$(id)"} {
		if _, err := service.ImportClamAV(ctx, "h1", bad); !errors.Is(err, ErrClamAVInput) {
			t.Errorf("dir %q: %v", bad, err)
		}
	}
	if ran != 0 {
		t.Fatalf("refused requests reached the host %d times", ran)
	}
}

func TestClamAVOfflineReportsTheHost(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	answer := ""
	service.Runner = func(context.Context, string, string, time.Duration) (string, int, error) { return answer, 0, nil }
	answer = "__EMPTY__\n"
	if _, err := service.ImportClamAV(ctx, "h1", "/root/clamav-offline"); !errors.Is(err, ErrClamAVInput) {
		t.Fatalf("empty folder: %v", err)
	}
	answer = "__SKIPPED__ evil.cvd\n__OK__\n"
	if outcome, err := service.ImportClamAV(ctx, "h1", "/root/clamav-offline"); err != nil || outcome.OK || len(outcome.Skipped) != 1 {
		t.Fatalf("nothing valid: %+v %v", outcome, err)
	}
	answer = "__IMPORTED__ main.cvd\n__IMPORTED__ daily.cvd\n__OK__\n__OUT__ ClamAV 1.0.7/27455\n"
	if outcome, err := service.ImportClamAV(ctx, "h1", "/root/clamav-offline/"); err != nil || !outcome.OK || len(outcome.Imported) != 2 || !strings.Contains(outcome.Output, "27455") {
		t.Fatalf("import: %+v %v", outcome, err)
	}
	answer = "__NOFRESHCLAM__\n"
	if _, err := service.UpdateClamAV(ctx, "h1"); !errors.Is(err, ErrClamAVInput) {
		t.Fatalf("no freshclam: %v", err)
	}
	answer = "__BACKUP__ /etc/clamav/freshclam.conf.sp-bak\n__NOTOK__\n__OUT__ Can't connect to port 80 of host 10.0.0.5\n"
	if outcome, err := service.SetClamAVMirror(ctx, "h1", "http://10.0.0.5:8000"); err != nil || outcome.OK || outcome.Backup == "" || !strings.Contains(outcome.Message, "没有成功") {
		t.Fatalf("mirror down: %+v %v", outcome, err)
	}
}

func TestClamAVOfflineScriptsParse(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	scripts := []string{}
	service.Runner = func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
		scripts = append(scripts, script)
		return "", 0, nil
	}
	_, _ = service.ClamAVStatus(ctx, "h1")
	_, _ = service.SetClamAVMirror(ctx, "h1", "http://10.0.0.5:8000")
	_, _ = service.SetClamAVMirror(ctx, "h1", "")
	_, _ = service.UpdateClamAV(ctx, "h1")
	_, _ = service.ImportClamAV(ctx, "h1", "/root/clamav-offline")
	sh, lookErr := exec.LookPath("sh")
	for index, wrapped := range scripts {
		script := scriptOf(t, wrapped)
		if strings.Contains(script, "\t") {
			t.Errorf("script %d has a tab", index)
		}
		if lookErr != nil {
			continue
		}
		path := filepath.Join(t.TempDir(), "s.sh")
		if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(sh, "-n", path).CombinedOutput(); err != nil {
			t.Errorf("script %d: %v %s", index, err, output)
		}
	}
	if len(scripts) != 5 {
		t.Fatalf("%d scripts", len(scripts))
	}
}
