package hostsoft

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/healthwatch"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
)

func trialSandbox(t *testing.T) {
	t.Helper()
	root, fallback := trialBackupRoot, trialBackupFallback
	dir := filepath.ToSlash(t.TempDir())
	trialBackupRoot, trialBackupFallback = dir+"/trials", dir+"/fallback"
	t.Cleanup(func() { trialBackupRoot, trialBackupFallback = root, fallback })
}

func TestConfigTrialCaptureAndRestore(t *testing.T) {
	trialSandbox(t)
	file := filepath.ToSlash(filepath.Join(t.TempDir(), "test.conf"))
	if err := os.WriteFile(file, []byte("ok = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	saved := Configs
	defer func() { Configs = saved }()
	marker := filepath.ToSlash(filepath.Join(t.TempDir(), "applied"))
	Configs = append(append([]ConfigSpec{}, saved...), ConfigSpec{ID: "test", Title: "Test", Candidates: []string{file}, Apply: `echo yes > ` + shellQuote(marker)})
	kinds := TrialKinds{Service: &Service{Run: localRunner(t), Files: localFiles{}}, User: hosts.User{ID: "system", Role: "admin"}}
	kind := configTrial{kinds}
	target := trial.Target{HostID: "h", Object: "test"}
	ctx := context.Background()

	ref, err := kind.Capture(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeRef(ref)
	if err != nil || decoded.Path != file || decoded.Files[file] == "" {
		t.Fatalf("ref %q %v", ref, err)
	}
	_ = os.WriteFile(file, []byte("broken upstream\n"), 0o644)
	if err := kind.Restore(ctx, target, ref); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); string(data) != "ok = 1\n" {
		t.Fatalf("restored %q", data)
	}
	if data, _ := os.ReadFile(marker); strings.TrimSpace(string(data)) != "yes" {
		t.Fatal("restore did not apply the file")
	}
	if spec := kind.Signals(target, ref); len(spec.Signals) != 0 {
		t.Fatalf("a config without a service watched %+v", spec.Signals)
	}
	if _, err := kind.Capture(ctx, trial.Target{HostID: "h", Object: "nope"}); err == nil {
		t.Fatal("unknown config captured")
	}
}

func TestTrialSignalsFollowWhatWasRunning(t *testing.T) {
	extra := func(string) []healthwatch.Signal { return []healthwatch.Signal{healthwatch.ErrorRatio("h")} }
	kinds := TrialKinds{Extra: extra}
	up := trialRef{Files: map[string]string{"/etc/nginx/nginx.conf": "/b/0"}, Up: true}.encode()
	down := trialRef{Files: map[string]string{"/etc/nginx/nginx.conf": "/b/0"}}.encode()
	spec := configTrial{kinds}.Signals(trial.Target{HostID: "h", Object: "nginx", Label: "Nginx"}, up)
	if len(spec.Signals) != 2 || spec.Signals[0].Name != "active:nginx.service" || spec.Signals[1].Name != "5xx:h" {
		t.Fatalf("nginx up %+v", spec.Signals)
	}
	if spec := (configTrial{kinds}).Signals(trial.Target{HostID: "h", Object: "nginx"}, down); len(spec.Signals) != 1 {
		t.Fatalf("nginx already down %+v", spec.Signals)
	}
	if spec := (configTrial{kinds}).Signals(trial.Target{HostID: "h", Object: "mysql"}, up); len(spec.Signals) != 1 {
		t.Fatalf("mysql gets no web signals %+v", spec.Signals)
	}
	if spec := (unitTrial{kinds}).Signals(trial.Target{HostID: "h", Object: "app"}, up); len(spec.Signals) != 1 || spec.Signals[0].Name != "active:'app.service'" {
		t.Fatalf("unit %+v", spec.Signals)
	}
}

func TestTrialScriptsParse(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	ref := trialRef{Files: map[string]string{"/srv/app/compose.yaml": "/b/0", "/srv/app/.env": ""}, Up: true, Path: "/srv/app/compose.yaml"}
	var scripts []string
	kinds := TrialKinds{Service: &Service{Run: func(_ context.Context, _ hosts.User, _ string, script string, _ time.Duration) (string, int, error) {
		scripts = append(scripts, script)
		return "SAVED /b/0\nNONE\nUP\n", 0, nil
	}}}
	ctx := context.Background()
	if _, err := (composeTrial{kinds}).Capture(ctx, trial.Target{HostID: "h", Object: "/srv/app/compose.yaml"}); err != nil {
		t.Fatal(err)
	}
	if err := (composeTrial{kinds}).Restore(ctx, trial.Target{HostID: "h", Object: "/srv/app/compose.yaml"}, ref.encode()); err != nil {
		t.Fatal(err)
	}
	unitRef := trialRef{Files: map[string]string{"/etc/systemd/system/app.service": "/b/0"}, Up: true}
	if err := (unitTrial{kinds}).Restore(ctx, trial.Target{HostID: "h", Object: "app"}, unitRef.encode()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := kinds.ReadServiceSignal(ctx, "h", "active:nginx.service"); err != nil {
		t.Fatal(err)
	}
	for _, script := range scripts {
		if strings.Contains(script, "\t") {
			t.Fatalf("a literal tab hangs the Agent shell:\n%s", script)
		}
		check := exec.Command(bash, "-n")
		check.Stdin = strings.NewReader(script)
		if output, err := check.CombinedOutput(); err != nil {
			t.Fatalf("script does not parse: %v %s\n%s", err, output, script)
		}
	}
	// Capture runs the copy and the "is it running" check; then the two
	// restores.
	if len(scripts) != 5 || !strings.Contains(scripts[2], "rm -f '/srv/app/.env'") || !strings.Contains(scripts[2], "up -d") || !strings.Contains(scripts[3], "systemctl restart 'app.service'") {
		t.Fatalf("restore scripts:\n%s", strings.Join(scripts, "\n----\n"))
	}
}
