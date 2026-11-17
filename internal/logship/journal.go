package logship

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// JournalArgs reads the auth and authpriv facilities after a cursor, or the
// last quarter hour when there is no cursor yet.
func JournalArgs(cursor string, limit int) []string {
	args := []string{"--output=json", "--no-pager", "--quiet", "-n", strconv.Itoa(limit), "SYSLOG_FACILITY=4", "SYSLOG_FACILITY=10"}
	if cursor != "" {
		return append(args, "--after-cursor="+cursor)
	}
	return append(args, "--since=-15min")
}

// CursorLost reports journalctl's answer to a cursor that no longer exists
// (the journal was rotated away or vacuumed while the Agent was not reading).
func CursorLost(output string) bool {
	lower := strings.ToLower(output)
	return strings.Contains(lower, "failed to seek to cursor") || strings.Contains(lower, "failed to parse cursor")
}

// JournalRecord is one journal entry and the cursor after it.
type JournalRecord struct {
	Cursor string
	Event  protocol.LogEvent
	Wanted bool
}

// journalText reads a journal field that is a string or, for non-UTF-8
// values, an array of bytes.
func journalText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var bytes []byte
	if json.Unmarshal(raw, &bytes) == nil {
		return strings.ToValidUTF8(string(bytes), "?")
	}
	var numbers []int
	if json.Unmarshal(raw, &numbers) == nil {
		buffer := make([]byte, 0, len(numbers))
		for _, value := range numbers {
			buffer = append(buffer, byte(value))
		}
		return strings.ToValidUTF8(string(buffer), "?")
	}
	return ""
}

// ParseJournal reads `journalctl --output=json` lines.
func ParseJournal(output string) []JournalRecord {
	out := []JournalRecord{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var entry map[string]json.RawMessage
		if json.Unmarshal([]byte(line), &entry) != nil {
			continue
		}
		record := JournalRecord{Cursor: journalText(entry["__CURSOR"])}
		if record.Cursor == "" {
			continue
		}
		program := journalText(entry["SYSLOG_IDENTIFIER"])
		if program == "" {
			program = journalText(entry["_COMM"])
		}
		record.Event, record.Wanted = ParseSyslog(program, journalText(entry["MESSAGE"]))
		if record.Wanted {
			if micros, err := strconv.ParseInt(journalText(entry["__REALTIME_TIMESTAMP"]), 10, 64); err == nil {
				record.Event.Time = time.UnixMicro(micros).UTC().Format(time.RFC3339Nano)
			}
			if pid := journalText(entry["_PID"]); pid != "" {
				record.Event.Fields["pid"] = pid
			}
		}
		out = append(out, record)
	}
	return out
}

var (
	classicLine = regexp.MustCompile(`^([A-Z][a-z]{2} +\d{1,2} \d{2}:\d{2}:\d{2}) \S+ ([^\[:\s]+)(?:\[(\d+)\])?: (.*)$`)
	isoLine     = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})) \S+ ([^\[:\s]+)(?:\[(\d+)\])?: (.*)$`)
)

// ParseSyslogLine splits a classic or RFC 3339 syslog file line. Classic
// lines have no year or zone: the host's zone and the year that keeps the
// time from being more than a day in the future are used.
func ParseSyslogLine(line string, now time.Time, zone *time.Location) (program, pid, message string, at time.Time, ok bool) {
	if m := isoLine.FindStringSubmatch(line); m != nil {
		at, err := time.Parse(time.RFC3339Nano, m[1])
		if err != nil {
			at, err = time.Parse("2006-01-02T15:04:05.999999999-0700", m[1])
		}
		if err != nil {
			return "", "", "", time.Time{}, false
		}
		return m[2], m[3], m[4], at.UTC(), true
	}
	if m := classicLine.FindStringSubmatch(line); m != nil {
		if zone == nil {
			zone = time.Local
		}
		parsed, err := time.ParseInLocation("Jan _2 15:04:05 2006", strings.Join(strings.Fields(m[1]), " ")+" "+strconv.Itoa(now.In(zone).Year()), zone)
		if err != nil {
			parsed, err = time.ParseInLocation("Jan 2 15:04:05 2006", strings.Join(strings.Fields(m[1]), " ")+" "+strconv.Itoa(now.In(zone).Year()), zone)
		}
		if err != nil {
			return "", "", "", time.Time{}, false
		}
		if parsed.After(now.Add(24 * time.Hour)) {
			parsed = parsed.AddDate(-1, 0, 0)
		}
		return m[2], m[3], m[4], parsed.UTC(), true
	}
	return "", "", "", time.Time{}, false
}
