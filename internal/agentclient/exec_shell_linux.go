//go:build linux

package agentclient

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sort"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/softwarebroker"
)

// runShellCommand runs one panel command with /bin/sh as the Agent account,
// the same identity the interactive shell has, without a terminal: no prompt
// or echo to strip, and nothing to type. stdin is empty; stderr is merged.
// The command's whole process group is killed at the deadline, and when the
// panel closes the session.
func runShellCommand(parent context.Context, command string, timeoutSeconds int) (string, int, error) {
	return runShellCommandWithEnv(parent, command, nil, timeoutSeconds)
}

func runShellCommandWithEnv(parent context.Context, command string, extraEnv map[string]string, timeoutSeconds int) (string, int, error) {
	if timeoutSeconds <= 0 {
		timeoutSeconds = 60
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	locale := utf8Locale()
	cmd.Env = append(os.Environ(), "LANG="+locale, "LC_ALL="+locale)
	if os.Getenv("HOME") == "" {
		cmd.Env = append(cmd.Env, "HOME=/")
	}
	if os.Getenv("PATH") == "" {
		cmd.Env = append(cmd.Env, "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	}
	if len(extraEnv) > 0 {
		keys := make([]string, 0, len(extraEnv))
		for k := range extraEnv {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if softwarebroker.AllowedSecretEnvKey(k) {
				cmd.Env = append(cmd.Env, k+"="+extraEnv[k])
			}
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	var output limitedOperationBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return output.String(), -1, errors.New("command cancelled")
		}
		return output.String(), -1, errors.New("command timed out")
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return output.String(), exitErr.ExitCode(), nil
	}
	// A background job still holding the output pipe does not fail the
	// command that started it; it exited successfully.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return output.String(), -1, err
	}
	return output.String(), 0, nil
}
