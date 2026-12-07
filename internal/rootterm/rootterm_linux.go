//go:build linux

// Spawn starts the host's root login shell on a fresh pseudo
// terminal. Only the root software broker calls Spawn; the Agent receives the
// terminal's master descriptor over the broker socket (SCM_RIGHTS) and never
// gains root itself.
package rootterm

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Spawn opens a PTY pair and starts root's login shell on the slave side.
// The shell runs in PID 1's mount namespace so the broker unit's
// PrivateTmp/ProtectHome sandbox does not hide /root or /tmp from it.
func Spawn(cols, rows int) (*os.File, *exec.Cmd, error) {
	if os.Geteuid() != 0 {
		return nil, nil, errors.New("root terminal requires the root broker")
	}
	if cols < 1 || cols > 1000 {
		cols = 80
	}
	if rows < 1 || rows > 1000 {
		rows = 24
	}
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error, files ...*os.File) (*os.File, *exec.Cmd, error) {
		for _, file := range files {
			_ = file.Close()
		}
		return nil, nil, err
	}
	if err = unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		return fail(err, master)
	}
	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		return fail(err, master)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return fail(err, master)
	}
	if err = unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)}); err != nil {
		return fail(err, slave, master)
	}
	shell := rootShell()
	locale := utf8Locale()
	// "cd ~" happens inside the host namespace; exec -l gives the usual
	// login prompt ([root@host ~]#) and profile.
	script := `cd "$HOME" 2>/dev/null || cd /; exec "$SHELL" -l`
	command, args := "/bin/sh", []string{"-c", script}
	if nsenter := findExecutable("/usr/bin/nsenter", "/bin/nsenter", "/usr/sbin/nsenter"); nsenter != "" && os.Getpid() != 1 && otherMountNamespace() {
		command, args = nsenter, []string{"--target", "1", "--mount", "--", "/bin/sh", "-c", script}
	}
	cmd := exec.Command(command, args...)
	cmd.Dir = "/"
	cmd.Env = []string{
		"HOME=/root", "USER=root", "LOGNAME=root", "SHELL=" + shell, "TERM=xterm-256color",
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG=" + locale, "LC_ALL=" + locale,
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	// The broker runs as root but in its own group; the shell gets root's group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0, Credential: &syscall.Credential{Uid: 0, Gid: 0, Groups: []uint32{0}}}
	if err = cmd.Start(); err != nil {
		return fail(err, slave, master)
	}
	_ = slave.Close()
	return master, cmd, nil
}

// Hangup ends the shell's session: SIGHUP first, SIGKILL for anything that
// ignores it. The shell is a session leader, so its PID is the group ID.
func Hangup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGCONT)
}

// Kill force-terminates the shell's process group.
func Kill(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

func rootShell() string {
	if file, err := os.Open("/etc/passwd"); err == nil {
		defer file.Close()
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			fields := strings.Split(scanner.Text(), ":")
			if len(fields) >= 7 && fields[0] == "root" {
				shell := strings.TrimSpace(fields[6])
				if strings.HasPrefix(shell, "/") && !strings.HasSuffix(shell, "nologin") && !strings.HasSuffix(shell, "/false") {
					if info, err := os.Stat(shell); err == nil && !info.IsDir() {
						return shell
					}
				}
				break
			}
		}
	}
	if shell := findExecutable("/bin/bash", "/usr/bin/bash"); shell != "" {
		return shell
	}
	return "/bin/sh"
}

// otherMountNamespace is true when PID 1's mount namespace differs from ours
// and can be entered. Where it cannot be opened (a container without the
// right to, a locked down /proc) nsenter would fail and the shell with it, so
// the shell starts where the broker is instead.
func otherMountNamespace() bool {
	theirs, err := os.Readlink("/proc/1/ns/mnt")
	if err != nil {
		return false
	}
	if ours, err := os.Readlink("/proc/self/ns/mnt"); err == nil && ours == theirs {
		return false
	}
	file, err := os.Open("/proc/1/ns/mnt")
	if err != nil {
		return false
	}
	_ = file.Close()
	return true
}

func findExecutable(paths ...string) string {
	for _, candidate := range paths {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return ""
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
