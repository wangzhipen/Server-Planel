// Package cronlog reads the run logs of panel-created cron tasks. Tasks that
// opt in wrap their command so every run appends "==sp start <time>" and
// "==sp exit <code> <time>" around its output in
//   - $HOME/.server-panel-cron/<name>.log for user-scope tasks, and
//   - /var/log/server-panel-cron/<name>.log for system-scope tasks.
//
// Reading goes through the host execution channel, so no Agent change is
// needed.
package cronlog

import (
	"context"
	"encoding/base64"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ErrInvalid     = errors.New("invalid cron log request")
	ErrUnavailable = errors.New("cron logs are unavailable")
	namePattern    = regexp.MustCompile(`^[A-Za-z0-9_.@:-]{1,64}$`)
)

// Runner runs a shell script on a managed host as the connection identity.
type Runner func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error)

type Service struct{ Runner Runner }

// Run is the latest run of one task.
type Run struct {
	Name     string `json:"name"`
	Scope    string `json:"scope"` // user | system
	Started  string `json:"started,omitempty"`
	Finished string `json:"finished,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Running  bool   `json:"running"`
	// LastSkip is the last run a lock skipped because the previous was going.
	LastSkip string `json:"lastSkip,omitempty"`
	Size     int64  `json:"size"`
}

// script runs body with the log directories in $U (user) and $Y (system),
// as root when possible so system logs are readable. The caller's $HOME is
// passed in before any sudo changes it.
func script(body string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(`U="$1/.server-panel-cron"; Y=/var/log/server-panel-cron
` + body))
	return `S=""; [ "$(id -u)" = 0 ] || { sudo -n true 2>/dev/null && S="sudo -n"; }; printf '%s' '` + encoded + `' | base64 -d | $S sh -s "$HOME"`
}

const statusBody = `for scope in user system; do
  if [ "$scope" = user ]; then D="$U"; else D="$Y"; fi
  for f in "$D"/*.log; do
    [ -f "$f" ] || continue
    n=$(basename "$f" .log)
    s=$(grep -a '^==sp start ' "$f" | tail -n 1 | cut -d' ' -f3)
    e=$(grep -a '^==sp exit ' "$f" | tail -n 1 | cut -d' ' -f3,4)
    z=$(wc -c < "$f" | tr -d ' ')
    k=$(grep -a '^==sp skip ' "$f" | tail -n 1 | cut -d' ' -f3)
    printf 'run\t%s\t%s\t%s\t%s\t%s\t%s\n' "$scope" "$n" "$s" "$e" "$z" "$k"
  done
done`

// Status lists the latest run of every task that keeps a log.
func (s *Service) Status(ctx context.Context, hostID string) ([]Run, error) {
	if s == nil || s.Runner == nil {
		return nil, ErrUnavailable
	}
	output, _, err := s.Runner(cmdledger.WithRoutine(ctx, true), hostID, script(statusBody), 30*time.Second)
	if err != nil {
		return nil, err
	}
	return parseStatus(output), nil
}

func parseStatus(output string) []Run {
	runs := []Run{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Split(line, "\t")
		if (len(fields) != 6 && len(fields) != 7) || fields[0] != "run" || !namePattern.MatchString(fields[2]) {
			continue
		}
		run := Run{Scope: fields[1], Name: fields[2], Started: fields[3]}
		run.Size, _ = strconv.ParseInt(fields[5], 10, 64)
		if len(fields) == 7 {
			run.LastSkip = fields[6]
		}
		if code, finished, ok := strings.Cut(fields[4], " "); ok {
			if value, err := strconv.Atoi(code); err == nil {
				run.ExitCode, run.Finished = &value, finished
			}
		}
		// A start newer than the last exit means the run is still going (or
		// was killed before it could log its exit).
		run.Running = run.Started != "" && (run.Finished == "" || run.Started > run.Finished)
		if run.Running {
			run.ExitCode, run.Finished = nil, ""
		}
		runs = append(runs, run)
	}
	return runs
}

// Log returns the last lines of one task's log.
func (s *Service) Log(ctx context.Context, hostID, scope, name string, lines int) (string, error) {
	if s == nil || s.Runner == nil {
		return "", ErrUnavailable
	}
	if !namePattern.MatchString(name) || (scope != "user" && scope != "system") {
		return "", ErrInvalid
	}
	if lines <= 0 || lines > 1000 {
		lines = 300
	}
	dir := `"$U"`
	if scope == "system" {
		dir = `"$Y"`
	}
	output, _, err := s.Runner(cmdledger.WithRoutine(ctx, true), hostID, script(`f=`+dir+`/'`+name+`.log'; if [ -f "$f" ]; then tail -n `+strconv.Itoa(lines)+` "$f"; else echo "__NOLOG__"; fi`), 30*time.Second)
	if err != nil {
		return "", err
	}
	if strings.Contains(output, "__NOLOG__") {
		return "", nil
	}
	return output, nil
}

// Clear empties one task's log.
func (s *Service) Clear(ctx context.Context, hostID, scope, name string) error {
	if s == nil || s.Runner == nil {
		return ErrUnavailable
	}
	if !namePattern.MatchString(name) || (scope != "user" && scope != "system") {
		return ErrInvalid
	}
	dir := `"$U"`
	if scope == "system" {
		dir = `"$Y"`
	}
	_, code, err := s.Runner(ctx, hostID, script(`f=`+dir+`/'`+name+`.log'; [ ! -f "$f" ] || : > "$f"`), 30*time.Second)
	if err == nil && code != 0 {
		err = errors.New("clearing the log failed")
	}
	return err
}
