package backupcenter

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWindowsPath(t *testing.T) {
	good := map[string]string{
		`C:\www\site`:     "C:/www/site",
		"d:/data/app/":    "D:/data/app",
		"E:/a/./b":        "E:/a/b",
		`C:\Users\me\x y`: "C:/Users/me/x y",
	}
	for input, want := range good {
		if got, err := windowsPath(input); err != nil || got != want {
			t.Errorf("windowsPath(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, bad := range []string{"/var/www", "C:/", "C:", "C:/www/../Windows", "C:/Windows/System32", "c:/programdata/serverpanel/agent/x", "1:/x", "C:/a\"b"} {
		if _, err := windowsPath(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("windowsPath(%q) accepted: %v", bad, err)
		}
	}
	if windowsDir("C:/www") != "C:/" || windowsDir("C:/www/site") != "C:/www" {
		t.Fatal("windowsDir")
	}
}

// Runs the generated archive script with this machine's tar.exe and checks
// the archive with the same reader the backup center verifies with.
func TestWindowsTarCreateRuns(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("needs Windows")
	}
	work := t.TempDir()
	site := filepath.Join(work, "site")
	for name, body := range map[string]string{"index.html": "hello", "logs/a.log": "log", "conf/app.conf": "x=1", "node_modules/m.js": "big"} {
		file := filepath.Join(site, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(file), 0o755)
		_ = os.WriteFile(file, []byte(body), 0o644)
	}
	staging := filepath.ToSlash(filepath.Join(work, "staging"))
	run := func(includes, excludes []string) archiveSummary {
		t.Helper()
		output := staging + "/out.tar.gz"
		_ = os.Remove(output)
		script := strings.ReplaceAll(windowsTarCreate(filepath.ToSlash(site), includes, excludes, output), windowsStagingDir, staging)
		file := filepath.Join(work, "run.ps1")
		_ = os.WriteFile(file, append([]byte{0xEF, 0xBB, 0xBF}, script...), 0o600)
		raw, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", file).CombinedOutput()
		if err != nil {
			t.Fatalf("script failed: %v\n%s\n%s", err, raw, script)
		}
		summary, err := inspectArchive(output)
		if err != nil {
			t.Fatalf("archive: %v", err)
		}
		return summary
	}
	all := run(nil, []string{"node_modules"})
	if all.topLevel != "site" || all.files != 3 {
		t.Fatalf("whole site: %+v", all)
	}
	picked := run([]string{"*.conf"}, nil)
	if picked.files != 1 {
		t.Fatalf("wildcard include: %+v", picked)
	}
}
