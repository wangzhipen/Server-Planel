package logship

// Operational logs (log audit design LA3): services, log files, containers
// and web server access logs, collected only for the sources the panel
// names. They travel in their own shipper and buffer, so a noisy service
// can never push security events out of the audit buffer.

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// Operational source kinds.
const (
	OpsService = "service"
	OpsFile    = "file"
	OpsAccess  = "access"
	OpsDocker  = "docker"
	// MaxOpsSources bounds how many operational sources one host ships.
	MaxOpsSources = 16
	// OpsCycleLimit is how many lines one host ships per collection
	// (about 200 a second); the rest are counted as dropped.
	OpsCycleLimit = 2000
	// OpsMaxBuffer bounds the operational buffer while the panel is away.
	OpsMaxBuffer = 20 << 20
	maxOpsLine   = 8 << 10
	opsJournalN  = 2000
)

var (
	unitName      = regexp.MustCompile(`^[A-Za-z0-9@._:\\-]{1,120}$`)
	containerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	logFileName   = regexp.MustCompile(`(?i)\.(log|out|err|txt)$`)
	windowsPath   = regexp.MustCompile(`^[A-Za-z]:\\[^<>:"|?*]+$`)
	// Linux log files are read only below these folders.
	linuxLogRoots = []string{"/var/log/", "/www/", "/srv/", "/opt/", "/home/", "/data/"}
)

// ValidOpsSource reports whether a source may be collected on a host of the
// given platform ("linux" or "windows"). Both the panel and the Agent check.
func ValidOpsSource(source protocol.OpsLogSource, platform string) bool {
	target := source.Target
	if target == "" || len(target) > 512 || strings.ContainsAny(target, "\x00\n\r") {
		return false
	}
	switch source.Kind {
	case OpsService:
		return platform != "windows" && unitName.MatchString(target)
	case OpsDocker:
		return containerName.MatchString(target)
	case OpsPod:
		return platform != "windows" && namespaceName.MatchString(target)
	case OpsFile, OpsAccess:
		if !logFileName.MatchString(target) {
			return false
		}
		if platform == "windows" {
			return windowsPath.MatchString(target) && !strings.Contains(target, `\..`) && !strings.Contains(target, `..\`)
		}
		if !strings.HasPrefix(target, "/") || path.Clean(target) != target {
			return false
		}
		for _, root := range linuxLogRoots {
			if strings.HasPrefix(target, root) {
				return true
			}
		}
	}
	return false
}

var (
	errorWord   = regexp.MustCompile(`(?i)\b(error|err|fatal|panic|crit(ical)?|emerg|alert|exception|failed)\b`)
	warningWord = regexp.MustCompile(`(?i)\b(warn(ing)?)\b`)
	accessCode  = regexp.MustCompile(`" (\d{3}) `)
)

// LineLevel guesses a plain log line's level from its words.
func LineLevel(line string) string {
	switch {
	case errorWord.MatchString(line):
		return "error"
	case warningWord.MatchString(line):
		return "warning"
	}
	return "info"
}

// AccessLevel reads the status of a combined-format access log line.
func AccessLevel(line string) string {
	if match := accessCode.FindStringSubmatch(line); match != nil {
		switch match[1][0] {
		case '5':
			return "error"
		case '4':
			return "warning"
		}
	}
	return "info"
}

func clipLine(line string) string {
	line = strings.ToValidUTF8(line, "?")
	if len(line) > maxOpsLine {
		return line[:maxOpsLine]
	}
	return line
}

// OpsLine turns every non-empty line of a file into an event.
func OpsLine(access bool) LineParser {
	return func(line string, _ time.Time) (protocol.LogEvent, bool) {
		if strings.TrimSpace(line) == "" {
			return protocol.LogEvent{}, false
		}
		level := LineLevel(line)
		if access {
			level = AccessLevel(line)
		}
		return protocol.LogEvent{Severity: level, Message: clipLine(line)}, true
	}
}

// ServiceCollector follows one systemd unit in the journal.
type ServiceCollector struct {
	Unit string
	Run  RunFunc
}

func (c *ServiceCollector) Source() string { return OpsService + ":" + c.Unit }

// ServiceArgs reads a unit's journal after a cursor, or its last quarter
// hour the first time.
func ServiceArgs(unit, cursor string) []string {
	args := []string{"--output=json", "--no-pager", "--quiet", "-n", strconv.Itoa(opsJournalN), "--unit=" + unit}
	if cursor != "" {
		return append(args, "--after-cursor="+cursor)
	}
	return append(args, "--since=-15min")
}

// journalLevel maps a syslog priority to a level.
func journalLevel(priority string) string {
	switch priority {
	case "0", "1", "2", "3":
		return "error"
	case "4":
		return "warning"
	case "7":
		return "debug"
	}
	return "info"
}

func (c *ServiceCollector) Collect(ctx context.Context, cursor string, now time.Time) (Result, error) {
	output, err := c.Run(ctx, "journalctl", ServiceArgs(c.Unit, cursor)...)
	if cursor != "" && CursorLost(output) {
		cursor = ""
		output, err = c.Run(ctx, "journalctl", ServiceArgs(c.Unit, "")...)
	}
	if err != nil && !strings.HasPrefix(strings.TrimSpace(output), "{") {
		return Result{Cursor: cursor, Mode: "journald"}, errors.New(firstLine(output, err))
	}
	events, next := ParseServiceJournal(output)
	if next == "" {
		next = cursor
	}
	return Result{Events: events, Cursor: next, Mode: "journald"}, nil
}

// ParseServiceJournal reads `journalctl --output=json` lines of one unit and
// returns them as events with the cursor after the last one.
func ParseServiceJournal(output string) ([]protocol.LogEvent, string) {
	events, cursor := []protocol.LogEvent{}, ""
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var entry map[string]json.RawMessage
		if json.Unmarshal([]byte(line), &entry) != nil {
			continue
		}
		next := journalText(entry["__CURSOR"])
		if next == "" {
			continue
		}
		cursor = next
		message := journalText(entry["MESSAGE"])
		if strings.TrimSpace(message) == "" {
			continue
		}
		event := protocol.LogEvent{Severity: journalLevel(journalText(entry["PRIORITY"])), Message: clipLine(message)}
		if micros, err := strconv.ParseInt(journalText(entry["__REALTIME_TIMESTAMP"]), 10, 64); err == nil {
			event.Time = time.UnixMicro(micros).UTC().Format(time.RFC3339Nano)
		}
		events = append(events, event)
	}
	return events, cursor
}

// ContainerLogFetch returns `docker logs --timestamps` output of a container
// between two Unix times.
type ContainerLogFetch func(ctx context.Context, container string, since, until int64) (string, error)

// ContainerCollector follows one container's log. Its cursor is the
// timestamp (Unix nanoseconds) of the last line shipped.
type ContainerCollector struct {
	Container string
	Fetch     ContainerLogFetch
}

func (c *ContainerCollector) Source() string { return OpsDocker + ":" + c.Container }

func (c *ContainerCollector) Collect(ctx context.Context, cursor string, now time.Time) (Result, error) {
	last, _ := strconv.ParseInt(cursor, 10, 64)
	since := now.Add(-15 * time.Minute).Unix()
	if last > 0 {
		since = last / int64(time.Second)
	}
	// A longer pause (the Agent was off) restarts at the last day.
	if floor := now.Add(-24 * time.Hour).Unix(); since < floor {
		since = floor
	}
	until := now.Unix() + 1
	output, err := c.Fetch(ctx, c.Container, since, until)
	if err != nil {
		return Result{Cursor: cursor, Mode: "docker"}, err
	}
	events, newest := ParseContainerLog(output, last)
	if newest == 0 {
		newest = last
	}
	next := cursor
	if newest > 0 {
		next = strconv.FormatInt(newest, 10)
	}
	return Result{Events: events, Cursor: next, Mode: "docker"}, nil
}

// ParseContainerLog reads `docker logs --timestamps` lines newer than after
// (Unix nanoseconds) and returns them with the newest timestamp.
func ParseContainerLog(output string, after int64) ([]protocol.LogEvent, int64) {
	events, newest := []protocol.LogEvent{}, int64(0)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		stamp, message, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			continue
		}
		nanos := at.UnixNano()
		if nanos <= after {
			continue
		}
		if nanos > newest {
			newest = nanos
		}
		if strings.TrimSpace(message) == "" {
			continue
		}
		events = append(events, protocol.LogEvent{Time: at.UTC().Format(time.RFC3339Nano), Severity: LineLevel(message), Message: clipLine(message)})
	}
	return events, newest
}

// OpsCollectors builds the collectors for the sources the panel asked for,
// skipping any this platform may not read.
func OpsCollectors(sources []protocol.OpsLogSource, platform string, run RunFunc, fetch ContainerLogFetch) []Collector {
	out := []Collector{}
	seen := map[string]bool{}
	for _, source := range sources {
		if len(out) == MaxOpsSources || seen[source.Source()] || !ValidOpsSource(source, platform) {
			continue
		}
		seen[source.Source()] = true
		switch source.Kind {
		case OpsService:
			if run != nil {
				out = append(out, &ServiceCollector{Unit: source.Target, Run: run})
			}
		case OpsDocker:
			if fetch != nil {
				out = append(out, &ContainerCollector{Container: source.Target, Fetch: fetch})
			}
		case OpsPod:
			out = append(out, &PodCollector{Namespace: source.Target})
		case OpsFile, OpsAccess:
			out = append(out, &FileCollector{Name: source.Source(), Paths: []string{source.Target}, Parse: OpsLine(source.Kind == OpsAccess), MaxRead: 2 << 20, StartBack: 256 << 10})
		}
	}
	return out
}
