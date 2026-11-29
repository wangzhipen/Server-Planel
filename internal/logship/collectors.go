package logship

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// RunFunc runs a command and returns its combined output.
type RunFunc func(ctx context.Context, name string, args ...string) (string, error)

const journalLimit = 500

// JournalCollector reads the auth facilities from journald.
type JournalCollector struct {
	Run RunFunc
}

func (c *JournalCollector) Source() string { return "journald" }

func (c *JournalCollector) Collect(ctx context.Context, cursor string, now time.Time) (Result, error) {
	events := []protocol.LogEvent{}
	output, err := c.Run(ctx, "journalctl", JournalArgs(cursor, journalLimit)...)
	if cursor != "" && CursorLost(output) {
		// The journal no longer has our position: it was rotated away or
		// vacuumed while the Agent was not reading. What was in between is
		// gone; say so, then start again from the last quarter hour.
		event := ev(KindLogCleared, "", "", "journald", "", "系统日志中的读取位置已不存在（日志被轮转或清理），中间的记录无法读取 / the journal position no longer exists (rotated or vacuumed); records in between are lost", map[string]string{"reason": "cursor_lost"})
		event.Time = now.UTC().Format(time.RFC3339Nano)
		events = append(events, event)
		cursor = ""
		output, err = c.Run(ctx, "journalctl", JournalArgs("", journalLimit)...)
	}
	if err != nil && !strings.HasPrefix(strings.TrimSpace(output), "{") {
		return Result{Events: events, Cursor: cursor, Mode: "journald"}, errors.New(firstLine(output, err))
	}
	next := cursor
	for _, record := range ParseJournal(output) {
		next = record.Cursor
		if record.Wanted {
			events = append(events, record.Event)
		}
	}
	return Result{Events: events, Cursor: next, Mode: "journald"}, nil
}

func firstLine(output string, err error) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(output), "\n", 2)[0])
	if line == "" && err != nil {
		return err.Error()
	}
	return line
}

// WinEventCollector reads the Windows event log channels in WinChannels.
// Its cursor is a JSON object of the last record ID per channel.
type WinEventCollector struct {
	Run RunFunc
}

func (c *WinEventCollector) Source() string { return "winevent" }

func winFirstQuery(ids []int) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, "EventID="+strconv.Itoa(id))
	}
	return "*[System[(" + strings.Join(parts, " or ") + ") and TimeCreated[timediff(@SystemTime) <= 900000]]]"
}

func (c *WinEventCollector) Collect(ctx context.Context, cursor string, now time.Time) (Result, error) {
	marks := map[string]int64{}
	_ = json.Unmarshal([]byte(cursor), &marks)
	events := []protocol.LogEvent{}
	problems := []string{}
	for _, channel := range WinChannels {
		query := winFirstQuery(channel.IDs)
		if mark, ok := marks[channel.Name]; ok {
			query = WinQuery(channel.IDs, mark)
		}
		output, err := c.Run(ctx, "wevtutil", "qe", channel.Name, "/q:"+query, "/f:xml", "/c:200", "/rd:false", "/uni:true")
		output = decodeWinOutput(output)
		if err != nil && !strings.Contains(output, "<Event") {
			problems = append(problems, channel.Name+": "+firstLine(output, err))
			continue
		}
		records, parseErr := ParseWinEvents(output)
		if parseErr != nil {
			problems = append(problems, channel.Name+": "+parseErr.Error())
		}
		if _, ok := marks[channel.Name]; !ok {
			marks[channel.Name] = 0
		}
		for _, record := range records {
			if record.RecordID > marks[channel.Name] {
				marks[channel.Name] = record.RecordID
			}
			if !record.Wanted {
				continue
			}
			if at, err := time.Parse(time.RFC3339Nano, record.Time); err == nil {
				record.Event.Time = at.UTC().Format(time.RFC3339Nano)
			}
			events = append(events, record.Event)
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].Time < events[j].Time })
	raw, _ := json.Marshal(marks)
	var err error
	if len(problems) > 0 {
		err = errors.New(strings.Join(problems, "; "))
	}
	return Result{Events: events, Cursor: string(raw), Mode: "eventlog"}, err
}

// DockerFetch returns `docker events` JSON lines between two Unix times.
type DockerFetch func(ctx context.Context, since, until int64) (string, error)

// DockerCollector reads container, volume and image events.
type DockerCollector struct {
	Fetch DockerFetch
	// Repeats, when set, keeps commands that run in a container again and
	// again (health checks) from filling the log.
	Repeats *ExecRepeats
}

func (c *DockerCollector) Source() string { return "docker" }

func (c *DockerCollector) Collect(ctx context.Context, cursor string, now time.Time) (Result, error) {
	last := ParseDockerCursor(cursor)
	since := now.Add(-15 * time.Minute).Unix()
	if last > 0 {
		since = last / int64(time.Second)
	}
	until := now.Unix()
	if until <= since {
		return Result{Cursor: cursor, Mode: "docker"}, nil
	}
	output, err := c.Fetch(ctx, since, until)
	if err != nil {
		return Result{Cursor: cursor, Mode: "docker"}, err
	}
	events := []protocol.LogEvent{}
	newest := last
	for _, record := range ParseDockerEvents(output) {
		if record.TimeNano <= last {
			continue // seen in the previous window (the window starts on a whole second)
		}
		if record.TimeNano > newest {
			newest = record.TimeNano
		}
		if record.Wanted && c.Repeats.keep(&record) {
			events = append(events, record.Event)
		}
	}
	if newest == 0 {
		// Nothing yet: remember where the window ended.
		newest = until * int64(time.Second)
	}
	return Result{Events: events, Cursor: DockerCursor(newest), Mode: "docker"}, nil
}
