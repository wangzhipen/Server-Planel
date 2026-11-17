package logship

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// LineParser turns one log line into an event (with Time set) or false.
type LineParser func(line string, now time.Time) (protocol.LogEvent, bool)

// FileCollector follows a log file: the first of Paths that exists. Its
// cursor is "path|file id|offset". A file that got shorter under the same
// identity was truncated, which is reported as a cleared log; a new identity
// is a rotation and reading starts at its beginning.
type FileCollector struct {
	Name  string
	Paths []string
	Parse LineParser
	// MaxRead bounds one cycle's reading (default 1 MiB).
	MaxRead int64
	// StartBack is how much of an existing file is read the first time
	// (default 64 KiB), so recent events show at once.
	StartBack int64
}

func (c *FileCollector) Source() string { return c.Name }

type fileCursor struct {
	path   string
	id     string
	offset int64
}

func parseFileCursor(text string) fileCursor {
	parts := strings.Split(text, "|")
	if len(parts) != 3 {
		return fileCursor{}
	}
	offset, _ := strconv.ParseInt(parts[2], 10, 64)
	return fileCursor{path: parts[0], id: parts[1], offset: offset}
}

func (c fileCursor) String() string {
	return c.path + "|" + c.id + "|" + strconv.FormatInt(c.offset, 10)
}

var errNoFile = errors.New("no log file found")

func (c *FileCollector) Collect(ctx context.Context, cursor string, now time.Time) (Result, error) {
	var path string
	var info os.FileInfo
	for _, candidate := range c.Paths {
		if stat, err := os.Stat(candidate); err == nil && stat.Mode().IsRegular() {
			path, info = candidate, stat
			break
		}
	}
	if path == "" {
		return Result{Cursor: cursor, Mode: "file"}, errNoFile
	}
	mode := "file:" + path
	previous := parseFileCursor(cursor)
	current := fileCursor{path: path, id: fileID(info)}
	events := []protocol.LogEvent{}
	skipPartial := false
	switch {
	case previous.path == "":
		back := c.StartBack
		if back <= 0 {
			back = 64 << 10
		}
		current.offset = max(info.Size()-back, 0)
		skipPartial = current.offset > 0
	case previous.path == path && previous.id == current.id:
		current.offset = previous.offset
		if info.Size() < previous.offset {
			event := ev(KindLogCleared, "", "", path, "", "日志文件被截短（"+strconv.FormatInt(previous.offset, 10)+" → "+strconv.FormatInt(info.Size(), 10)+" 字节） / log file was truncated", map[string]string{"path": path, "reason": "truncated"})
			event.Time = now.UTC().Format(time.RFC3339Nano)
			events = append(events, event)
			current.offset = 0
		}
	default:
		// Rotated (or a different candidate now exists): start the new file.
		current.offset = 0
	}
	file, err := os.Open(path)
	if err != nil {
		return Result{Events: events, Cursor: current.String(), Mode: mode}, err
	}
	defer file.Close()
	limit := c.MaxRead
	if limit <= 0 {
		limit = 1 << 20
	}
	if _, err = file.Seek(current.offset, io.SeekStart); err != nil {
		return Result{Events: events, Cursor: current.String(), Mode: mode}, err
	}
	chunk, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return Result{Events: events, Cursor: current.String(), Mode: mode}, err
	}
	end := bytes.LastIndexByte(chunk, '\n')
	if end < 0 {
		if int64(len(chunk)) == limit {
			// One line longer than a whole read: skip it.
			current.offset += int64(len(chunk))
		}
		return Result{Events: events, Cursor: current.String(), Mode: mode}, nil
	}
	lines := strings.Split(string(chunk[:end]), "\n")
	if skipPartial && len(lines) > 0 {
		lines = lines[1:]
	}
	for _, line := range lines {
		if ctx.Err() != nil {
			break
		}
		if event, ok := c.Parse(strings.TrimRight(line, "\r"), now); ok {
			events = append(events, event)
		}
	}
	current.offset += int64(end + 1)
	return Result{Events: events, Cursor: current.String(), Mode: mode}, nil
}

// AuthLine parses auth.log / secure lines.
func AuthLine(zone *time.Location) LineParser {
	return func(line string, now time.Time) (protocol.LogEvent, bool) {
		program, pid, message, at, ok := ParseSyslogLine(line, now, zone)
		if !ok {
			return protocol.LogEvent{}, false
		}
		event, ok := ParseSyslog(program, message)
		if !ok {
			return protocol.LogEvent{}, false
		}
		event.Time = at.Format(time.RFC3339Nano)
		if pid != "" {
			event.Fields["pid"] = pid
		}
		return event, true
	}
}

// PackageLine parses dpkg.log and dnf.rpm.log lines.
func PackageLine(zone *time.Location) LineParser {
	if zone == nil {
		zone = time.Local
	}
	return func(line string, now time.Time) (protocol.LogEvent, bool) {
		event, stamp, ok := ParsePackageLine(line)
		if !ok {
			return protocol.LogEvent{}, false
		}
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05-0700", "2006-01-02T15:04:05Z0700"} {
			if at, err := time.Parse(layout, stamp); err == nil {
				event.Time = at.UTC().Format(time.RFC3339Nano)
				return event, true
			}
		}
		if at, err := time.ParseInLocation("2006-01-02 15:04:05", stamp, zone); err == nil {
			event.Time = at.UTC().Format(time.RFC3339Nano)
		}
		return event, true
	}
}
