package cronlog

import (
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"regexp"
	"strings"
	"time"
)

// Missed runs: a logged task whose latest due time passed (with a grace
// period) and whose log shows no start or skip since. The usual causes are a
// stopped cron daemon, a host that was off, or a crontab someone replaced.

// missedGrace is how late a run may start before it counts as missed.
const missedGrace = 10 * time.Minute

// schedulesScript lists the panel's cron lines as the connection identity
// (its own crontab, not root's) with the host's clock. Disabled system
// tasks are renamed *.disabled; disabled user lines are commented out.
const schedulesScript = `printf 'NOW %s\n' "$(date +%Y-%m-%dT%H:%M:%S)"
crontab -l 2>/dev/null | sed 's/^/U /'
for f in /etc/cron.d/server-panel-*; do case "$f" in *.disabled) continue;; esac; [ -f "$f" ] && sed 's/^/S /' "$f"; done
true`

var panelTag = regexp.MustCompile(`^(.*?)\s+# panel:([A-Za-z0-9_.@:-]{1,64})$`)

// Schedules reads the schedule of every enabled panel task, keyed by
// "<scope>:<name>", and the host's current local time.
func (s *Service) Schedules(ctx context.Context, hostID string) (map[string]string, time.Time, error) {
	if s == nil || s.Runner == nil {
		return nil, time.Time{}, ErrUnavailable
	}
	output, _, err := s.Runner(cmdledger.WithRoutine(ctx, true), hostID, schedulesScript, 30*time.Second)
	if err != nil {
		return nil, time.Time{}, err
	}
	schedules, now := parseSchedules(output)
	return schedules, now, nil
}

func parseSchedules(output string) (map[string]string, time.Time) {
	schedules := map[string]string{}
	var now time.Time
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		kind, rest, _ := strings.Cut(line, " ")
		rest = strings.TrimSpace(rest)
		switch kind {
		case "NOW":
			if parsed, err := time.Parse(markerLayout, rest); err == nil {
				now = parsed
			}
			continue
		case "U", "S":
		default:
			continue
		}
		match := panelTag.FindStringSubmatch(rest)
		if match == nil || strings.HasPrefix(rest, "#") {
			continue
		}
		fields := strings.Fields(match[1])
		count := 5
		if len(fields) > 0 && strings.HasPrefix(fields[0], "@") {
			count = 1
		}
		if len(fields) <= count {
			continue
		}
		scope := "user"
		if kind == "S" {
			scope = "system"
		}
		schedules[scope+":"+match[2]] = strings.Join(fields[:count], " ")
	}
	return schedules, now
}

// lastFired is when cron last started the task, counting runs a lock skipped.
func lastFired(run Run) (time.Time, bool) {
	latest := run.Started
	if run.LastSkip > latest {
		latest = run.LastSkip
	}
	fired, err := time.Parse(markerLayout, latest)
	return fired, err == nil
}

// missedRun says whether the task is late: due at or after since (when the
// watcher first saw this schedule) and after its last start, at least the
// grace period ago.
func missedRun(schedule Schedule, fired, since, now time.Time) (time.Time, bool) {
	due, ok := schedule.Prev(now.Add(-missedGrace))
	if !ok || due.Before(since) || !due.After(fired) {
		return time.Time{}, false
	}
	return due, true
}
