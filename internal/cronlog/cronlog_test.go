package cronlog

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseStatus(t *testing.T) {
	runs := parseStatus("run\tuser\tbackup\t2026-10-16T02:00:00\t0 2026-10-16T02:00:05\t120\nrun\tsystem\tsync\t2026-10-16T03:00:00\t1 2026-10-16T02:00:09\t9\nrun\tuser\t../x\t\t\t1\nnoise\n")
	if len(runs) != 2 {
		t.Fatalf("runs %+v", runs)
	}
	if runs[0].Running || runs[0].ExitCode == nil || *runs[0].ExitCode != 0 || runs[0].Finished != "2026-10-16T02:00:05" || runs[0].Size != 120 {
		t.Fatalf("finished run %+v", runs[0])
	}
	if !runs[1].Running || runs[1].ExitCode != nil {
		t.Fatalf("a start after the last exit is a running task: %+v", runs[1])
	}
}

// TestScriptsAgainstAShell runs the real status and log scripts against a
// temporary HOME holding a log written in the wrapper's format.
func TestScriptsAgainstAShell(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".server-panel-cron")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "backup.log"), []byte("==sp start 2026-10-16T02:00:00\nhello\n==sp exit 3 2026-10-16T02:00:01\n"), 0o600)
	s := &Service{Runner: func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error) {
		command := exec.CommandContext(ctx, "sh", "-c", strings.Replace(script, `S=""; [ "$(id -u)" = 0 ] || { sudo -n true 2>/dev/null && S="sudo -n"; }; `, `S=""; `, 1))
		command.Env = append(os.Environ(), "HOME="+home)
		output, err := command.CombinedOutput()
		return string(output), 0, err
	}}
	runs, err := s.Status(context.Background(), "h")
	if err != nil || len(runs) != 1 || runs[0].Name != "backup" || runs[0].ExitCode == nil || *runs[0].ExitCode != 3 {
		t.Fatalf("status %+v %v", runs, err)
	}
	text, err := s.Log(context.Background(), "h", "user", "backup", 10)
	if err != nil || !strings.Contains(text, "hello") {
		t.Fatalf("log %q %v", text, err)
	}
	if text, _ := s.Log(context.Background(), "h", "user", "missing", 10); text != "" {
		t.Fatalf("missing log must be empty: %q", text)
	}
	if _, err := s.Log(context.Background(), "h", "user", "../etc/passwd", 10); err != ErrInvalid {
		t.Fatal("names must be validated")
	}
}
