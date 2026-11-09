package security

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hostlimit"
)

func TestInstallDoesNotGuessAlibaba4EPEL(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	for _, name := range []string{"dnf", "rpm", "apt-get", "yum", "apk"} {
		body := "#!/bin/sh\nexit 1\n"
		if name == "dnf" {
			body = "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + shellQuote(filepath.ToSlash(calls)) + "\nexit 1\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	body, err := installJobBody("fail2ban")
	if err != nil {
		t.Fatal(err)
	}
	body = strings.Replace(body, hostlimit.Prefix, "SPL=\"\"\n", 1)
	// Ensure this test cannot recover or write a real repository configuration.
	body = strings.ReplaceAll(body, "/etc/server-panel-repo-backup", filepath.ToSlash(filepath.Join(dir, "backup")))
	body = strings.ReplaceAll(body, "/etc/yum.repos.d", filepath.ToSlash(filepath.Join(dir, "repos")))
	body = strings.ReplaceAll(body, ". /etc/os-release", "ID=alinux; VERSION_ID=4.0")
	// This is the RPM path; hide apt/apk selection in this synthetic host.
	body = strings.ReplaceAll(body, "command -v apt-get", "command -v no-test-apt")
	body = strings.ReplaceAll(body, "command -v apk", "command -v no-test-apk")
	// Without python3 the source fallback has nothing to run on either.
	body = strings.ReplaceAll(body, "command -v python3", "command -v no-test-python3")
	output, err := exec.Command(sh, "-c", testShellPath(t, dir, filepath.Dir(sh))+body).CombinedOutput()
	if err == nil || !strings.Contains(string(output), "__REPO_INCOMPATIBLE__") || !strings.Contains(string(output), "__NOPYTHON__") {
		t.Fatalf("%v %s", err, output)
	}
	got, _ := os.ReadFile(calls)
	if !strings.Contains(string(got), "--disablerepo=epel*") || strings.Contains(string(got), "epel-release") {
		t.Fatalf("wrong repository fallback: %s", got)
	}
}

func TestInstallAcceptsVirtualRPMProvides(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"dnf": "#!/bin/sh\nexit 0\n", "rpm": "#!/bin/sh\ncase \"$*\" in *--whatprovides*) exit 0;; *) exit 1;; esac\n",
		"clamscan": "#!/bin/sh\nexit 0\n", "freshclam": "#!/bin/sh\nexit 0\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	body, _ := installJobBody("clamav")
	body = strings.Replace(body, hostlimit.Prefix, "SPL=\"\"\n", 1)
	body = strings.ReplaceAll(body, "/etc/server-panel-repo-backup", filepath.ToSlash(filepath.Join(dir, "backup")))
	body = strings.ReplaceAll(body, "/etc/yum.repos.d", filepath.ToSlash(filepath.Join(dir, "repos")))
	body = strings.ReplaceAll(body, ". /etc/os-release", "ID=alinux; VERSION_ID=4.0")
	body = strings.ReplaceAll(body, "command -v apt-get", "command -v no-test-apt")
	body = strings.ReplaceAll(body, "command -v apk", "command -v no-test-apk")
	output, err := exec.Command(sh, "-c", testShellPath(t, dir, filepath.Dir(sh))+body).CombinedOutput()
	if err != nil || !strings.Contains(string(output), "__INSTALLED__") {
		t.Fatalf("valid virtual package rejected: %v %s", err, output)
	}
}

// Where no repository has fail2ban (Alibaba Cloud Linux 4), it comes from
// source: pip first, then GitHub, and a clear message when neither answers.
func TestFail2banFallsBackToSource(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	calls := filepath.ToSlash(filepath.Join(dir, "calls"))
	for name, body := range map[string]string{
		"dnf": "#!/bin/sh\nexit 1\n", "rpm": "#!/bin/sh\nexit 1\n",
		"python3": "#!/bin/sh\nprintf 'python3 %s\n' \"$*\" >> " + shellQuote(calls) + "\nexit 1\n",
		"curl":    "#!/bin/sh\nprintf 'curl %s\n' \"$*\" >> " + shellQuote(calls) + "\nexit 22\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	body, _ := installJobBody("fail2ban")
	body = strings.Replace(body, hostlimit.Prefix, "SPL=\"\"\n", 1)
	body = strings.ReplaceAll(body, "/etc/server-panel-repo-backup", filepath.ToSlash(filepath.Join(dir, "backup")))
	body = strings.ReplaceAll(body, "/etc/yum.repos.d", filepath.ToSlash(filepath.Join(dir, "repos")))
	body = strings.ReplaceAll(body, ". /etc/os-release", "ID=alinux; VERSION_ID=4.0")
	body = strings.ReplaceAll(body, "command -v apt-get", "command -v no-test-apt")
	body = strings.ReplaceAll(body, "command -v apk", "command -v no-test-apk")
	output, err := exec.Command(sh, "-c", testShellPath(t, dir, filepath.Dir(sh))+body).CombinedOutput()
	if err == nil || !strings.Contains(string(output), "__SOURCE_UNAVAILABLE__") {
		t.Fatalf("%v %s", err, output)
	}
	got, _ := os.ReadFile(calls)
	if !strings.Contains(string(got), "pip download") || !strings.Contains(string(got), "fail2ban=="+fail2banSourceVersion) || !strings.Contains(string(got), "github.com/fail2ban/fail2ban/archive/refs/tags/"+fail2banSourceVersion) {
		t.Fatalf("source fallback not tried in order: %s", got)
	}
}
