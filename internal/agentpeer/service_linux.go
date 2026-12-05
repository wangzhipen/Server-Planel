//go:build linux

// Package agentpeer verifies that local privileged requests originate in the
// enrolled Agent service, rather than a terminal child sharing its Unix UID.
package agentpeer

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const primaryUnit = "server-panel-agent-v8.service"

// TrustedUnitsFile lists additional Agent units on a host that reports to
// more than one Panel (one unit per line). It is honoured only when it is a
// regular root-owned file that neither group nor others can write, so adding
// trust still requires root.
var TrustedUnitsFile = "/etc/server-panel-software-broker/trusted-units"

var unitName = regexp.MustCompile(`^server-panel-agent-[a-z0-9-]{1,40}\.service$`)

func trustedUnits() []string {
	units := []string{primaryUnit}
	info, err := os.Lstat(TrustedUnitsFile)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return units
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Uid != 0 {
		return units
	}
	file, err := os.Open(TrustedUnitsFile)
	if err != nil {
		return units
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() && len(units) < 8 {
		line := strings.TrimSpace(scanner.Text())
		if unitName.MatchString(line) && line != primaryUnit {
			units = append(units, line)
		}
	}
	return units
}

func Authorized(ctx context.Context, pid int32) bool {
	if pid <= 1 {
		return false
	}
	// systemctl answers slowly while systemd is busy, as right after an
	// upgrade restarts the panel's services: with one second the Agent's
	// first managed Docker request after an upgrade was refused (seen in the
	// Ubuntu 22.04 install check). Allow five seconds and ask twice.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// The executable and the unit names are fixed or root-controlled. No
	// request supplies an argv field.
	matched := false
	for _, unit := range trustedUnits() {
		for attempt := 0; attempt < 2 && !matched; attempt++ {
			output, err := exec.CommandContext(ctx, "/bin/systemctl", "show", "-p", "MainPID", "-p", "User", unit).Output()
			if err != nil {
				continue
			}
			matched = matchesService(string(output), pid)
			break
		}
		if matched {
			break
		}
	}
	if !matched {
		return false
	}
	// Linux changes sensitive proc-file ownership to root when dumpability is
	// disabled. Refuse old/unprotected binaries: their same-UID terminal child
	// could otherwise ptrace the trusted service into issuing a request.
	// Older kernels retain the UID of /proc/PID itself, so inspect environ's
	// metadata without ever reading its contents.
	info, err := os.Stat("/proc/" + strconv.FormatInt(int64(pid), 10) + "/environ")
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0
}

func matchesService(output string, pid int32) bool {
	var process int64
	var account string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "MainPID=") {
			var err error
			process, err = strconv.ParseInt(strings.TrimPrefix(line, "MainPID="), 10, 32)
			if err != nil {
				return false
			}
		}
		if strings.HasPrefix(line, "User=") {
			account = strings.TrimPrefix(line, "User=")
		}
	}
	return process > 1 && process == int64(pid) && account == "server-panel-v8-agent"
}
