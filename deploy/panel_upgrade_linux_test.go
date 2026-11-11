//go:build linux

package deploy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// panel-upgrade.sh in a disposable tree: a fake verifier stands in for
// server-panelctl (whose checks have their own tests) and the package's
// upgrade.sh only switches the current pointer.
type upgradeFixture struct {
	root, base, dir, work string
}

func newUpgradeFixture(t *testing.T, verifierExit int, upgradeExit int) upgradeFixture {
	t.Helper()
	root := t.TempDir()
	f := upgradeFixture{root: root, base: filepath.Join(root, "opt"), dir: filepath.Join(root, "upgrade"), work: filepath.Join(root, "work")}
	old := filepath.Join(f.base, "releases", "v1.0.0-a-r1")
	must(t, os.MkdirAll(old, 0o755))
	must(t, os.MkdirAll(filepath.Join(f.dir, "incoming"), 0o755))
	must(t, os.Symlink(old, filepath.Join(f.base, "current")))
	verifier := "#!/bin/sh\n[ \"$1\" = release-verify ] || exit 9\n[ \"$2\" = --current ] && [ \"$3\" = v1.0.0-a-r1 ] || exit 8\n"
	if verifierExit == 0 {
		verifier += "echo v1.0.0-b-r2\n"
	} else {
		verifier += "echo 'the package does not match the signed release'\nexit 1\n"
	}
	must(t, os.WriteFile(filepath.Join(old, "server-panelctl"), []byte(verifier), 0o755))

	// The package: deploy/upgrade.sh switches current to the new release.
	pkg := filepath.Join(root, "pkg")
	must(t, os.MkdirAll(filepath.Join(pkg, "deploy"), 0o755))
	script := "#!/bin/bash\n[ \"$RELEASE\" = v1.0.0-b-r2 ] || exit 7\n[ \"$SERVER_PANEL_UPGRADE_DETACHED\" = 1 ] || exit 6\n"
	if upgradeExit == 0 {
		script += "mkdir -p " + f.base + "/releases/$RELEASE && ln -sfn " + f.base + "/releases/$RELEASE " + f.base + "/current\necho upgraded\n"
	} else {
		script += "echo 'health check failed; rolled back'\nexit 1\n"
	}
	must(t, os.WriteFile(filepath.Join(pkg, "deploy", "upgrade.sh"), []byte(script), 0o755))
	tarball := filepath.Join(f.dir, "incoming", "v1.0.0-b-r2.tar.gz")
	if out, err := exec.Command("tar", "-czf", tarball, "-C", pkg, ".").CombinedOutput(); err != nil {
		t.Fatalf("tar: %v %s", err, out)
	}
	must(t, os.WriteFile(filepath.Join(f.dir, "incoming", "v1.0.0-b-r2.json"), []byte(`{"version":"v1.0.0-b-r2"}`), 0o640))
	must(t, os.WriteFile(filepath.Join(f.dir, "upgrade.request"), []byte(`{"version":"v1.0.0-b-r2","user":"admin"}`), 0o640))
	return f
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f upgradeFixture) run(t *testing.T) map[string]string {
	t.Helper()
	cmd := exec.Command("bash", "panel-upgrade.sh")
	cmd.Env = append(os.Environ(), "PANEL_UPGRADE_TEST=1", "PANEL_UPGRADE_BASE="+f.base, "PANEL_UPGRADE_DIR="+f.dir, "PANEL_UPGRADE_WORK="+f.work)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("panel-upgrade.sh: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "upgrade.request")); err == nil {
		t.Fatal("the request must be consumed")
	}
	if _, err := os.Stat(f.work); err == nil {
		t.Fatal("the staging copy must be removed")
	}
	data, err := os.ReadFile(filepath.Join(f.dir, "upgrade-status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var status map[string]string
	if err := json.Unmarshal(data, &status); err != nil {
		t.Fatalf("status %s: %v", data, err)
	}
	return status
}

func (f upgradeFixture) current() string {
	target, _ := os.Readlink(filepath.Join(f.base, "current"))
	return filepath.Base(target)
}

func TestPanelUpgradeInstallsAVerifiedRelease(t *testing.T) {
	f := newUpgradeFixture(t, 0, 0)
	status := f.run(t)
	if status["state"] != "succeeded" || status["from"] != "v1.0.0-a-r1" || status["to"] != "v1.0.0-b-r2" || f.current() != "v1.0.0-b-r2" {
		t.Fatalf("status %v current %s", status, f.current())
	}
	if entries, _ := os.ReadDir(filepath.Join(f.dir, "incoming")); len(entries) != 0 {
		t.Fatalf("the download must be removed once installed: %v", entries)
	}
}

func TestPanelUpgradeRefusesAPackageThatFailsVerification(t *testing.T) {
	f := newUpgradeFixture(t, 1, 0)
	status := f.run(t)
	if status["state"] != "failed" || !strings.Contains(status["message"], "verification") || f.current() != "v1.0.0-a-r1" {
		t.Fatalf("status %v current %s", status, f.current())
	}
}

func TestPanelUpgradeReportsAFailedUpgrade(t *testing.T) {
	f := newUpgradeFixture(t, 0, 1)
	status := f.run(t)
	if status["state"] != "failed" || !strings.Contains(status["message"], "rolled back") || f.current() != "v1.0.0-a-r1" {
		t.Fatalf("status %v current %s", status, f.current())
	}
}

func TestPanelUpgradeRejectsBadRequests(t *testing.T) {
	f := newUpgradeFixture(t, 0, 0)
	must(t, os.WriteFile(filepath.Join(f.dir, "upgrade.request"), []byte(`{"version":"../../etc"}`), 0o640))
	if status := f.run(t); status["state"] != "failed" || f.current() != "v1.0.0-a-r1" {
		t.Fatalf("bad version: %v", status)
	}

	f = newUpgradeFixture(t, 0, 0)
	pkg := filepath.Join(f.dir, "incoming", "v1.0.0-b-r2.tar.gz")
	must(t, os.Remove(pkg))
	must(t, os.Symlink("/etc/hostname", pkg))
	if status := f.run(t); status["state"] != "failed" || !strings.Contains(status["message"], "missing") {
		t.Fatalf("symlinked package: %v", status)
	}

	f = newUpgradeFixture(t, 0, 0)
	must(t, os.Remove(filepath.Join(f.dir, "incoming", "v1.0.0-b-r2.json")))
	if status := f.run(t); status["state"] != "failed" || f.current() != "v1.0.0-a-r1" {
		t.Fatalf("no feed: %v", status)
	}
}
