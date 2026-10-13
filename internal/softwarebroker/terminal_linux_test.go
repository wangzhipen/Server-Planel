//go:build linux

package softwarebroker

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// fakePTYShell runs /bin/cat on a PTY as the test user, standing in for the
// root login shell.
func fakePTYShell(cols, rows int) (*os.File, *exec.Cmd, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	if err = unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		return nil, nil, err
	}
	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		return nil, nil, err
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	_ = unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
	cmd := exec.Command("/bin/cat")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err = cmd.Start(); err != nil {
		return nil, nil, err
	}
	_ = slave.Close()
	return master, cmd, nil
}

func serveBroker(t *testing.T, h *handler) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "broker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: h, ConnContext: peerContext, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return socket
}

func TestRootTerminalHandsOverPTYAndHangsUpOnClose(t *testing.T) {
	var spawned *exec.Cmd
	spawnTerminal = func(cols, rows int) (*os.File, *exec.Cmd, error) {
		if cols != 100 || rows != 30 {
			t.Errorf("size = %dx%d", cols, rows)
		}
		master, cmd, err := fakePTYShell(cols, rows)
		spawned = cmd
		return master, cmd, err
	}
	t.Cleanup(func() { spawnTerminal = defaultSpawnTerminal })
	socket := serveBroker(t, &handler{uid: uint32(os.Getuid()), busy: make(chan struct{}, 1)})

	terminal, handled, err := OpenRootTerminal(context.Background(), socket, 100, 30)
	if !handled || err != nil {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	if _, err = terminal.PTY.Write([]byte("hello-pty\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var seen strings.Builder
	buffer := make([]byte, 256)
	for time.Now().Before(deadline) && !strings.Contains(seen.String(), "hello-pty") {
		_ = terminal.PTY.SetReadDeadline(time.Now().Add(time.Second))
		n, _ := terminal.PTY.Read(buffer)
		seen.Write(buffer[:n])
	}
	if !strings.Contains(seen.String(), "hello-pty") {
		t.Fatalf("PTY echo missing: %q", seen.String())
	}
	waited := make(chan error, 1)
	go func() { waited <- terminal.Wait() }()
	if err = terminal.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-waited:
	case <-time.After(6 * time.Second):
		t.Fatal("Wait did not return after Close")
	}
	exited := make(chan struct{})
	go func() {
		for spawned.ProcessState == nil && syscall.Kill(spawned.Process.Pid, 0) == nil {
			time.Sleep(50 * time.Millisecond)
		}
		close(exited)
	}()
	select {
	case <-exited:
	case <-time.After(6 * time.Second):
		t.Fatal("broker did not hang up the shell after the Agent closed the session")
	}
}

func TestRootTerminalReportsShellExit(t *testing.T) {
	spawnTerminal = fakePTYShell
	t.Cleanup(func() { spawnTerminal = defaultSpawnTerminal })
	socket := serveBroker(t, &handler{uid: uint32(os.Getuid()), busy: make(chan struct{}, 1)})
	terminal, handled, err := OpenRootTerminal(context.Background(), socket, 80, 24)
	if !handled || err != nil {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	defer terminal.Close()
	// Ctrl-D at the start of a line ends cat with status 0.
	if _, err = terminal.PTY.Write([]byte{4}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- terminal.Wait() }()
	select {
	case err = <-done:
		if err != nil {
			t.Fatalf("clean exit reported as %v", err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("exit status was not reported")
	}
}

func TestRootTerminalRejectsOtherAccountsAndFallsBack(t *testing.T) {
	spawnTerminal = func(int, int) (*os.File, *exec.Cmd, error) {
		t.Fatal("a rejected caller must not spawn a shell")
		return nil, nil, nil
	}
	t.Cleanup(func() { spawnTerminal = defaultSpawnTerminal })
	socket := serveBroker(t, &handler{uid: uint32(os.Getuid()) + 1, busy: make(chan struct{}, 1)})
	terminal, handled, err := OpenRootTerminal(context.Background(), socket, 80, 24)
	if handled || err != nil || terminal != nil {
		t.Fatalf("rejected caller: handled=%v err=%v", handled, err)
	}
	if _, handled, _ = OpenRootTerminal(context.Background(), filepath.Join(t.TempDir(), "missing.sock"), 80, 24); handled {
		t.Fatal("a missing broker must fall back")
	}
}
