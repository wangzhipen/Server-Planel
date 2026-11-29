package logship

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

type fakeCollector struct {
	name   string
	events []protocol.LogEvent
	calls  int
}

func (c *fakeCollector) Source() string { return c.name }
func (c *fakeCollector) Collect(ctx context.Context, cursor string, now time.Time) (Result, error) {
	c.calls++
	events := c.events
	c.events = nil
	return Result{Events: events, Cursor: cursor + "x", Mode: "fake"}, nil
}

type fakePanel struct {
	stored  map[string]int64
	events  []protocol.LogEvent
	sources []protocol.LogSourceState
	down    bool
}

func (p *fakePanel) send(ctx context.Context, sources []protocol.LogSourceState, events []protocol.LogEvent) (map[string]int64, error) {
	if p.down {
		return nil, errors.New("panel unreachable")
	}
	if p.stored == nil {
		p.stored = map[string]int64{}
	}
	p.sources = sources
	for _, event := range events {
		if event.Seq > p.stored[event.Source] {
			p.stored[event.Source] = event.Seq
			p.events = append(p.events, event)
		}
	}
	accepted := map[string]int64{}
	for _, source := range sources {
		accepted[source.Source] = p.stored[source.Source]
	}
	return accepted, nil
}

func sshLogin(user string) protocol.LogEvent {
	event, _ := ParseSyslog("sshd", "Accepted publickey for "+user+" from 203.0.113.1 port 1 ssh2")
	return event
}

func TestShipperNumbersBuffersAndResumesAfterRestart(t *testing.T) {
	dir := t.TempDir()
	panel := &fakePanel{down: true}
	collector := &fakeCollector{name: "journald", events: []protocol.LogEvent{sshLogin("a"), sshLogin("b")}}
	shipper := &Shipper{Dir: dir, Collectors: []Collector{collector}, Send: panel.send}
	if err := shipper.Cycle(context.Background()); err == nil {
		t.Fatal("an unreachable panel is an error")
	}
	// Restart: a new Shipper reads the buffer and the cursor back.
	collector.events = []protocol.LogEvent{sshLogin("c")}
	panel.down = false
	restarted := &Shipper{Dir: dir, Collectors: []Collector{collector}, Send: panel.send}
	if err := restarted.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(panel.events) != 3 || panel.events[0].Seq != 1 || panel.events[2].Seq != 3 || panel.events[2].Actor != "c" {
		t.Fatalf("panel got %+v", panel.events)
	}
	if len(restarted.pending) != 0 {
		t.Fatalf("acknowledged events stay buffered: %d", len(restarted.pending))
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "spool.jsonl")); len(strings.TrimSpace(string(raw))) != 0 {
		t.Fatalf("spool not emptied: %s", raw)
	}
	if restarted.state.Sources["journald"].Cursor != "xx" {
		t.Fatalf("cursor not kept: %+v", restarted.state.Sources["journald"])
	}
	if len(panel.sources) != 1 || panel.sources[0].Epoch == "" || panel.sources[0].Mode != "fake" {
		t.Fatalf("source states: %+v", panel.sources)
	}
}

func TestShipperDropsOldestBeyondTheBufferLimit(t *testing.T) {
	panel := &fakePanel{down: true}
	collector := &fakeCollector{name: "journald"}
	for i := 0; i < 50; i++ {
		collector.events = append(collector.events, sshLogin("user"))
	}
	shipper := &Shipper{Dir: t.TempDir(), Collectors: []Collector{collector}, Send: panel.send, MaxBuffer: 4096}
	_ = shipper.Cycle(context.Background())
	if shipper.buffered > 4096 || shipper.dropped["journald"] == 0 {
		t.Fatalf("buffer %d, dropped %d", shipper.buffered, shipper.dropped["journald"])
	}
	panel.down = false
	if err := shipper.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if panel.events[0].Seq == 1 || panel.sources[0].Dropped == 0 {
		t.Fatalf("oldest events should be gone and the drop reported: first seq %d, %+v", panel.events[0].Seq, panel.sources)
	}
}

func TestShipperEmitsAgentEventsAndBatches(t *testing.T) {
	panel := &fakePanel{}
	collector := &fakeCollector{name: "journald"}
	for i := 0; i < maxBatchEvents+20; i++ {
		collector.events = append(collector.events, sshLogin("user"))
	}
	shipper := &Shipper{Dir: t.TempDir(), Collectors: []Collector{collector}, Send: panel.send}
	if err := shipper.Emit(ev(KindAgentStart, "", "", "", "", "started", nil)); err != nil {
		t.Fatal(err)
	}
	if err := shipper.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if panel.stored["agent"] != 1 || panel.stored["journald"] != maxBatchEvents+20 {
		t.Fatalf("stored %+v", panel.stored)
	}
}

func TestFileCollectorFollowsTruncatesAndRotates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.log")
	line := func(user string) string {
		return "2026-11-17T10:00:00Z web1 sshd[1]: Accepted publickey for " + user + " from 203.0.113.1 port 1 ssh2\n"
	}
	if err := os.WriteFile(path, []byte(line("old")), 0o600); err != nil {
		t.Fatal(err)
	}
	collector := &FileCollector{Name: "auth", Paths: []string{filepath.Join(dir, "missing"), path}, Parse: AuthLine(time.UTC)}
	now := time.Date(2026, 11, 17, 11, 0, 0, 0, time.UTC)
	result, err := collector.Collect(context.Background(), "", now)
	if err != nil || len(result.Events) != 1 || result.Events[0].Actor != "old" {
		t.Fatalf("first read: %+v %v", result, err)
	}
	file, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	file.WriteString(line("new") + "half a line")
	file.Close()
	result, _ = collector.Collect(context.Background(), result.Cursor, now)
	if len(result.Events) != 1 || result.Events[0].Actor != "new" {
		t.Fatalf("appended read: %+v", result.Events)
	}
	// Truncated in place: reported, then read from the start.
	if err = os.WriteFile(path, []byte(line("after")), 0o600); err != nil {
		t.Fatal(err)
	}
	result, _ = collector.Collect(context.Background(), result.Cursor, now)
	if len(result.Events) != 2 || result.Events[0].Kind != KindLogCleared || result.Events[1].Actor != "after" {
		t.Fatalf("truncation: %+v", result.Events)
	}
	if _, err = (&FileCollector{Name: "auth", Paths: []string{filepath.Join(dir, "none")}, Parse: AuthLine(time.UTC)}).Collect(context.Background(), "", now); err == nil {
		t.Fatal("a missing file is an error the source reports")
	}
}

func TestJournalCollectorRecoversFromALostCursor(t *testing.T) {
	calls := [][]string{}
	run := func(ctx context.Context, name string, args ...string) (string, error) {
		calls = append(calls, args)
		if strings.Contains(strings.Join(args, " "), "--after-cursor=old") {
			return "Failed to seek to cursor: Invalid argument", errors.New("exit status 1")
		}
		return `{"__CURSOR":"new","__REALTIME_TIMESTAMP":"1763380800000000","SYSLOG_IDENTIFIER":"sshd","MESSAGE":"Accepted publickey for a from 203.0.113.1 port 1 ssh2"}`, nil
	}
	result, err := (&JournalCollector{Run: run}).Collect(context.Background(), "old", time.Now())
	if err != nil || len(calls) != 2 || result.Cursor != "new" {
		t.Fatalf("result %+v err %v calls %v", result, err, calls)
	}
	if len(result.Events) != 2 || result.Events[0].Kind != KindLogCleared || result.Events[1].Kind != KindLoginSuccess {
		t.Fatalf("events: %+v", result.Events)
	}
	failing := func(ctx context.Context, name string, args ...string) (string, error) {
		return "No journal files were found.", errors.New("exit status 1")
	}
	if _, err = (&JournalCollector{Run: failing}).Collect(context.Background(), "", time.Now()); err == nil || !strings.Contains(err.Error(), "No journal") {
		t.Fatalf("journal errors are reported: %v", err)
	}
}

func TestWinEventCollectorKeepsABookmarkPerChannel(t *testing.T) {
	queries := []string{}
	run := func(ctx context.Context, name string, args ...string) (string, error) {
		queries = append(queries, args[1]+" "+args[2])
		if args[1] == "Security" {
			return `<Event><System><EventID>4720</EventID><TimeCreated SystemTime='2026-11-17T04:00:00Z'/><EventRecordID>77</EventRecordID><Channel>Security</Channel></System><EventData><Data Name='TargetUserName'>new</Data><Data Name='SubjectUserName'>admin</Data></EventData></Event>`, nil
		}
		return "", nil
	}
	collector := &WinEventCollector{Run: run}
	result, err := collector.Collect(context.Background(), "", time.Now())
	if err != nil || len(result.Events) != 1 || result.Events[0].Kind != KindAccountCreated {
		t.Fatalf("first: %+v %v", result, err)
	}
	if !strings.Contains(queries[0], "timediff") {
		t.Fatalf("first read should look back a quarter hour: %s", queries[0])
	}
	queries = nil
	if _, err = collector.Collect(context.Background(), result.Cursor, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(queries[0], "EventRecordID>77") || !strings.Contains(queries[1], "EventRecordID>0") {
		t.Fatalf("bookmarks: %v", queries)
	}
}

func TestDockerCollectorSkipsWhatItHasSeen(t *testing.T) {
	now := time.Unix(1763380900, 0)
	fetch := func(ctx context.Context, since, until int64) (string, error) {
		return `{"Type":"container","Action":"start","Actor":{"ID":"abc","Attributes":{"name":"web"}},"timeNano":1763380800000000000}
{"Type":"container","Action":"stop","Actor":{"ID":"abc","Attributes":{"name":"web"}},"timeNano":1763380850000000000}`, nil
	}
	collector := &DockerCollector{Fetch: fetch}
	result, _ := collector.Collect(context.Background(), "", now)
	if len(result.Events) != 2 || result.Cursor != "1763380850000000000" {
		t.Fatalf("first: %+v", result)
	}
	result, _ = collector.Collect(context.Background(), "1763380800000000000", now)
	if len(result.Events) != 1 || result.Events[0].Fields["action"] != "stop" {
		t.Fatalf("second: %+v", result.Events)
	}
}

func TestRepeatedContainerCommandsAreFolded(t *testing.T) {
	repeats := &ExecRepeats{}
	start := time.Unix(1763380800, 0)
	run := func(at time.Duration, command string) (DockerRecord, bool) {
		record := DockerRecord{TimeNano: start.Add(at).UnixNano(), Wanted: true}
		record.Event = ev(KindContainerExec, "", "", "db", success, "docker exec into db: "+command, map[string]string{"id": "abc", "command": command})
		return record, repeats.keep(&record)
	}
	kept := 0
	var last DockerRecord
	for at := time.Duration(0); at < 3*time.Hour; at += 10 * time.Second {
		if record, ok := run(at, "/bin/sh -c pg_isready"); ok {
			kept++
			last = record
		}
	}
	if kept != 5 || last.Event.Fields["repeated"] != "359" {
		t.Fatalf("kept %d, last %+v", kept, last.Event)
	}
	for index := 0; index < 10; index++ {
		if _, ok := run(time.Duration(index)*time.Second, "bash"); !ok {
			t.Fatal("a shell must always be reported")
		}
	}
	if _, ok := run(0, "rm -rf /data"); !ok {
		t.Fatal("another command must be reported")
	}
}

func TestShipperReportsWhatStaysBufferedAfterTheBatch(t *testing.T) {
	panel := &fakePanel{}
	collector := &fakeCollector{name: "journald", events: []protocol.LogEvent{sshLogin("a")}}
	shipper := &Shipper{Dir: t.TempDir(), Collectors: []Collector{collector}, Send: panel.send}
	if err := shipper.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if panel.sources[0].BufferBytes != 0 {
		t.Fatalf("the batch being sent is not waiting: %+v", panel.sources)
	}
}
