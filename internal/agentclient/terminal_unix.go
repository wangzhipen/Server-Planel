//go:build linux

package agentclient

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

type unixTerminal struct {
	command *exec.Cmd
	pty     *os.File
}

func startTerminal(ctx context.Context, command string, args []string, cols, rows int) (terminalProcess, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	if err = unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		_ = master.Close()
		return nil, err
	}
	ptyNumber, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		_ = master.Close()
		return nil, err
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", ptyNumber), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		return nil, err
	}
	if err = unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)}); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, err
	}
	cmd := exec.CommandContext(ctx, command, args...)
	locale := utf8Locale()
	cmd.Env = append(os.Environ(), "LANG="+locale, "LC_ALL="+locale)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err = cmd.Start(); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, err
	}
	_ = slave.Close()
	return &unixTerminal{command: cmd, pty: master}, nil
}

func (t *unixTerminal) Read(value []byte) (int, error)  { return t.pty.Read(value) }
func (t *unixTerminal) Write(value []byte) (int, error) { return t.pty.Write(value) }
func (t *unixTerminal) Close() error                    { return t.pty.Close() }
func (t *unixTerminal) Wait() error                     { return t.command.Wait() }
func (t *unixTerminal) Resize(cols, rows int) error {
	return unix.IoctlSetWinsize(int(t.pty.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
}

// utf8Locale picks a UTF-8 locale the host actually has: C.UTF-8 is missing
// on older distributions (CentOS 7), where en_US.UTF-8 is the usual one.
func utf8Locale() string {
	for _, candidate := range []struct{ name, path string }{
		{"C.UTF-8", "/usr/lib/locale/C.UTF-8"},
		{"C.UTF-8", "/usr/lib/locale/C.utf8"},
		{"en_US.UTF-8", "/usr/lib/locale/en_US.utf8"},
	} {
		if _, err := os.Stat(candidate.path); err == nil {
			return candidate.name
		}
	}
	if _, err := os.Stat("/usr/lib/locale/locale-archive"); err == nil {
		return "en_US.UTF-8"
	}
	return "C.UTF-8"
}
