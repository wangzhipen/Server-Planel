//go:build linux

// Package agentpeer verifies that local privileged requests originate in the
// enrolled Agent service, rather than a terminal child sharing its Unix UID.
package agentpeer

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func Authorized(ctx context.Context, pid int32) bool {
	if pid <= 1 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	// Both the executable and unit are fixed. No request supplies an argv field.
	output, err := exec.CommandContext(ctx, "/bin/systemctl", "show", "-p", "MainPID", "-p", "User", "server-panel-agent-v8.service").Output()
	if err != nil || !matchesService(string(output), pid) {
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
