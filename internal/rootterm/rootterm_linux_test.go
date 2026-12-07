//go:build linux

package rootterm

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSpawnNeedsRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	if _, _, err := Spawn(80, 24); err == nil || !strings.Contains(err.Error(), "root broker") {
		t.Fatalf("Spawn as a normal user: %v, want the root broker error", err)
	}
}

// screen keeps everything the terminal shows, read as it comes so the shell
// never waits on a full terminal.
type screen struct {
	mu   sync.Mutex
	seen bytes.Buffer
}

func watch(master *os.File) *screen {
	s := &screen{}
	go func() {
		buffer := make([]byte, 4096)
		for {
			n, err := master.Read(buffer)
			s.mu.Lock()
			s.seen.Write(buffer[:n])
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return s
}

// until waits for want to show up on the terminal.
func (s *screen) until(t *testing.T, want string, within time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		s.mu.Lock()
		out := s.seen.String()
		s.mu.Unlock()
		if strings.Contains(out, want) {
			return out
		}
		if time.Now().After(deadline) {
			t.Fatalf("waiting for %q; the terminal showed:\n%s", want, out)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSpawnRootShell(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (scripts/ci.sh go-root)")
	}
	master, cmd, err := Spawn(132, 40)
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	defer master.Close()
	terminal := watch(master)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer Kill(cmd)

	// The size given, root, root's home, UTF-8 and a working shell.
	if _, err := master.WriteString("stty size; id -u; pwd; echo \"$LANG\"; echo $((6 * 7))-done\n"); err != nil {
		t.Fatal(err)
	}
	out := terminal.until(t, "42-done", 15*time.Second)
	for _, want := range []string{"40 132", "\n0\r", "UTF-8"} {
		if !strings.Contains(out, want) {
			t.Errorf("the terminal does not show %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "/root") && !strings.Contains(out, "\n/\r") {
		t.Errorf("the shell did not start in root's home:\n%s", out)
	}

	// Hangup ends the session.
	Hangup(cmd)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the shell is still running after Hangup")
	}
}

func TestSpawnOutOfRangeSize(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (scripts/ci.sh go-root)")
	}
	master, cmd, err := Spawn(0, 5000)
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	defer master.Close()
	terminal := watch(master)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if _, err := master.WriteString("stty size; echo size-$((2 + 3))-done\n"); err != nil {
		t.Fatal(err)
	}
	out := terminal.until(t, "size-5-done", 15*time.Second) // not the echoed command
	if !strings.Contains(out, "24 80") {
		t.Errorf("an out of range size should fall back to 80x24:\n%s", out)
	}
	// Kill ends even a shell that ignores the hangup.
	if _, err := master.WriteString("trap '' HUP; echo trapped-$((3 + 4))\n"); err != nil {
		t.Fatal(err)
	}
	terminal.until(t, "trapped-7", 15*time.Second)
	Kill(cmd)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the shell is still running after Kill")
	}
}

func TestHangupAndKillWithoutProcess(t *testing.T) {
	Hangup(nil)
	Kill(nil)
}

func TestFindExecutable(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	runnable := filepath.Join(dir, "runnable")
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runnable, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findExecutable(filepath.Join(dir, "missing"), dir, plain, runnable); got != runnable {
		t.Fatalf("findExecutable = %q, want the first runnable file %q", got, runnable)
	}
	if got := findExecutable(plain, dir); got != "" {
		t.Fatalf("findExecutable with nothing runnable = %q, want empty", got)
	}
}

func TestRootShellAndLocale(t *testing.T) {
	shell := rootShell()
	if !strings.HasPrefix(shell, "/") || strings.HasSuffix(shell, "nologin") || strings.HasSuffix(shell, "false") {
		t.Fatalf("rootShell = %q, want a real shell", shell)
	}
	if info, err := os.Stat(shell); err != nil || info.IsDir() {
		t.Fatalf("rootShell = %q, which is not a file: %v", shell, err)
	}
	if locale := utf8Locale(); !strings.HasSuffix(locale, ".UTF-8") {
		t.Fatalf("utf8Locale = %q, want a UTF-8 locale", locale)
	}
}
