package operations

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Safe Cron command wrapper: prevents overlapping cron pile-ups using `flock -n`
// and bounds runaway executions with `timeout`, with optional log capture.

var cronLockNameRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,48}$`)

type SafeCronSpec struct {
	Name           string `json:"name"`
	Schedule       string `json:"schedule"` // 5-field cron expression
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty"`
	NoOverlap      bool   `json:"noOverlap"`
	LogFile        string `json:"logFile,omitempty"`
}

type SafeCronResult struct {
	Schedule       string `json:"schedule"`
	WrappedCommand string `json:"wrappedCommand"`
	CrontabLine    string `json:"crontabLine"`
}

func WrapSafeCronCommand(spec SafeCronSpec) (SafeCronResult, error) {
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		name = "job"
	}
	if !cronLockNameRe.MatchString(name) {
		return SafeCronResult{}, errors.New("invalid cron job name")
	}
	schedule := strings.TrimSpace(spec.Schedule)
	if len(strings.Fields(schedule)) != 5 {
		return SafeCronResult{}, errors.New("schedule must be a 5-field cron expression")
	}
	cmd := strings.TrimSpace(spec.Command)
	if cmd == "" || strings.ContainsAny(cmd, "\r\n") {
		return SafeCronResult{}, errors.New("command is required and must be single-line")
	}
	timeout := spec.TimeoutSeconds
	if timeout < 0 || timeout > 86400 {
		return SafeCronResult{}, errors.New("timeoutSeconds must be between 0 and 86400")
	}

	wrapped := cmd
	if timeout > 0 {
		wrapped = fmt.Sprintf("timeout %ds /bin/sh -c '%s'", timeout, strings.ReplaceAll(wrapped, "'", `'\''`))
	}
	if timeout == 0 && (spec.NoOverlap || strings.TrimSpace(spec.LogFile) != "") {
		// One shell for the whole command: without it "a; b" would lock and
		// log only one of the two.
		wrapped = fmt.Sprintf("/bin/sh -c '%s'", strings.ReplaceAll(wrapped, "'", `'\''`))
	}
	if spec.NoOverlap {
		wrapped = fmt.Sprintf("flock -n /run/lock/sp-cron-%s.lock %s", name, wrapped)
	}
	if logFile := strings.TrimSpace(spec.LogFile); logFile != "" && !strings.ContainsAny(logFile, "\r\n;&|`$<>'\"") {
		wrapped = fmt.Sprintf("%s >> '%s' 2>&1", wrapped, logFile)
	}
	return SafeCronResult{
		Schedule:       schedule,
		WrappedCommand: wrapped,
		CrontabLine:    schedule + " " + wrapped,
	}, nil
}
