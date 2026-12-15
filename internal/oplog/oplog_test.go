package oplog

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	_ "modernc.org/sqlite"
)

type harness struct {
	store *Store
	clock time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	h := &harness{clock: time.Date(2026, 11, 18, 10, 15, 0, 0, time.UTC)}
	h.store = &Store{DB: db, Dir: filepath.Join(t.TempDir(), "logs"), Now: func() time.Time { return h.clock }}
	t.Cleanup(func() { h.store.Close(context.Background()) })
	return h
}

func (h *harness) sources(t *testing.T, host string, list ...Source) {
	t.Helper()
	if _, err := h.store.SetSources(context.Background(), host, list); err != nil {
		t.Fatal(err)
	}
}

func events(source string, from int64, messages ...string) []protocol.LogEvent {
	out := []protocol.LogEvent{}
	for index, message := range messages {
		level := "info"
		if strings.Contains(message, "error") {
			level = "error"
		}
		out = append(out, protocol.LogEvent{Source: source, Seq: from + int64(index), Severity: level, Message: message})
	}
	return out
}

func TestIngestSearchAndCollectList(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.sources(t, "host-1", Source{Kind: "service", Target: "nginx"}, Source{Kind: "docker", Target: "web"})
	accepted, collect, err := h.store.Ingest(ctx, "host-1", []protocol.LogSourceState{{Source: "service:nginx", Epoch: "e1"}},
		append(events("service:nginx", 1, "started worker", "upstream error: connection refused", "request served"), events("file:/var/log/old.log", 7, "not wanted")...))
	if err != nil {
		t.Fatal(err)
	}
	if accepted["service:nginx"] != 3 || accepted["file:/var/log/old.log"] != 7 || accepted["docker:web"] != 0 {
		t.Fatalf("accepted %v", accepted)
	}
	if len(collect) != 2 || collect[0].Source() != "docker:web" || collect[1].Source() != "service:nginx" {
		t.Fatalf("collect %v", collect)
	}
	// The same batch again is not stored twice.
	if _, _, err = h.store.Ingest(ctx, "host-1", nil, events("service:nginx", 1, "started worker", "upstream error: connection refused", "request served")); err != nil {
		t.Fatal(err)
	}
	result, err := h.store.Search(ctx, Query{})
	if err != nil || len(result.Lines) != 3 || result.Lines[0].Message != "request served" {
		t.Fatalf("search all: %+v %v", result, err)
	}
	result, _ = h.store.Search(ctx, Query{Text: "CONNECTION refused"})
	if len(result.Lines) != 1 || result.Lines[0].Level != "error" {
		t.Fatalf("words: %+v", result)
	}
	result, _ = h.store.Search(ctx, Query{Text: `"error: connection"`})
	if len(result.Lines) != 1 {
		t.Fatalf("phrase: %+v", result)
	}
	result, _ = h.store.Search(ctx, Query{Level: "warning"})
	if len(result.Lines) != 1 {
		t.Fatalf("level: %+v", result)
	}
	result, _ = h.store.Search(ctx, Query{Hosts: []string{}})
	if len(result.Lines) != 0 {
		t.Fatalf("no hosts allowed: %+v", result)
	}
	sources, _ := h.store.Sources(ctx, "host-1")
	if sources[1].Name() != "service:nginx" || sources[1].Lines != 3 || sources[1].LastSeq != 3 {
		t.Fatalf("source state %+v", sources[1])
	}
}

func TestGapsEpochsAndPaging(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.sources(t, "host-1", Source{Kind: "service", Target: "app"})
	lines := []string{}
	for i := 1; i <= 30; i++ {
		lines = append(lines, "line "+strconv.Itoa(i))
	}
	if _, _, err := h.store.Ingest(ctx, "host-1", []protocol.LogSourceState{{Source: "service:app", Epoch: "e1"}}, events("service:app", 1, lines[:10]...)); err != nil {
		t.Fatal(err)
	}
	// 11–14 never arrive: a gap of 4.
	if _, _, err := h.store.Ingest(ctx, "host-1", []protocol.LogSourceState{{Source: "service:app", Epoch: "e1"}}, events("service:app", 15, lines[14:]...)); err != nil {
		t.Fatal(err)
	}
	// A new epoch starts at one again: no gap.
	if _, _, err := h.store.Ingest(ctx, "host-1", []protocol.LogSourceState{{Source: "service:app", Epoch: "e2"}}, events("service:app", 1, "after reinstall")); err != nil {
		t.Fatal(err)
	}
	sources, _ := h.store.Sources(ctx, "host-1")
	if sources[0].Gaps != 4 || sources[0].LastSeq != 1 {
		t.Fatalf("gaps %+v", sources[0])
	}
	first, _ := h.store.Search(ctx, Query{Limit: 10})
	second, _ := h.store.Search(ctx, Query{Limit: 10, Before: first.Next})
	if len(first.Lines) != 10 || first.Lines[0].Message != "after reinstall" || len(second.Lines) != 10 || second.Lines[0].Message != "line 21" {
		t.Fatalf("paging: %v / %v", messages(first.Lines), messages(second.Lines))
	}
}

func messages(lines []Line) []string {
	out := []string{}
	for _, line := range lines {
		out = append(out, line.Message)
	}
	return out
}

func TestClosedSegmentsCompressFilterAndContext(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.sources(t, "host-1", Source{Kind: "file", Target: "/var/log/app.log"})
	lines := []string{}
	for i := 0; i < 120; i++ {
		lines = append(lines, "request "+strconv.Itoa(i)+" handled")
	}
	lines[60] = "payment gateway timeout after 30s"
	if _, _, err := h.store.Ingest(ctx, "host-1", nil, events("file:/var/log/app.log", 1, lines...)); err != nil {
		t.Fatal(err)
	}
	// The next hour closes the segment.
	h.clock = h.clock.Add(time.Hour)
	if result, err := h.store.Maintain(ctx); err != nil || result.Closed != 1 {
		t.Fatalf("maintain %+v %v", result, err)
	}
	usage, _ := h.store.Usage(ctx)
	if usage.Segments != 1 || usage.Lines != 120 {
		t.Fatalf("usage %+v", usage)
	}
	matches, _ := filepath.Glob(filepath.Join(h.store.Dir, "*", "*", "*.jsonl.gz"))
	blooms, _ := filepath.Glob(filepath.Join(h.store.Dir, "*", "*", "*.bloom"))
	if len(matches) != 1 || len(blooms) != 1 {
		t.Fatalf("files %v %v", matches, blooms)
	}
	result, err := h.store.Search(ctx, Query{Text: "gateway time"})
	if err != nil || len(result.Lines) != 1 {
		t.Fatalf("search closed: %+v %v", result, err)
	}
	// A word that is in no line is ruled out by the filter without reading.
	result, _ = h.store.Search(ctx, Query{Text: "kubernetes"})
	if len(result.Lines) != 0 || result.Scanned != 0 {
		t.Fatalf("filter did not skip: %+v", result)
	}
	around, _, err := h.store.Context(ctx, result.Next+"x", 5)
	if err == nil {
		t.Fatalf("bad id accepted: %v", around)
	}
	hit, _ := h.store.Search(ctx, Query{Text: "payment"})
	around, _, err = h.store.Context(ctx, hit.Lines[0].ID, 5)
	if err != nil || len(around) != 11 || around[5].Message != lines[60] {
		t.Fatalf("context %v %v", messages(around), err)
	}
	groups, total, _, err := h.store.Cluster(ctx, Query{})
	if err != nil || total != 120 || groups[0].Count != 119 {
		t.Fatalf("cluster %+v %d %v", groups, total, err)
	}
}

func TestFollowReturnsNewLinesInTimeOrder(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.sources(t, "host-1", Source{Kind: "service", Target: "a"}, Source{Kind: "service", Target: "b"})
	at := func(minute int) string {
		return h.clock.Add(time.Duration(minute) * time.Minute).Format(time.RFC3339Nano)
	}
	batch := []protocol.LogEvent{
		{Source: "service:a", Seq: 1, Time: at(-5), Message: "a1"},
		{Source: "service:b", Seq: 1, Time: at(-4), Message: "b1"},
		{Source: "service:a", Seq: 2, Time: at(-3), Message: "a2"},
	}
	if _, _, err := h.store.Ingest(ctx, "host-1", nil, batch); err != nil {
		t.Fatal(err)
	}
	newest, _ := h.store.Search(ctx, Query{Follow: true, Limit: 2})
	if strings.Join(messages(newest.Lines), ",") != "b1,a2" {
		t.Fatalf("newest %v", messages(newest.Lines))
	}
	if _, _, err := h.store.Ingest(ctx, "host-1", nil, []protocol.LogEvent{{Source: "service:b", Seq: 2, Time: at(-1), Message: "b2"}}); err != nil {
		t.Fatal(err)
	}
	more, _ := h.store.Search(ctx, Query{Follow: true, From: newest.Lines[1].At})
	if strings.Join(messages(more.Lines), ",") != "a2,b2" {
		t.Fatalf("follow %v", messages(more.Lines))
	}
}

func TestRetentionAndCapacity(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.sources(t, "host-1", Source{Kind: "service", Target: "app"})
	for day := 0; day < 3; day++ {
		if _, _, err := h.store.Ingest(ctx, "host-1", nil, events("service:app", int64(day*10+1), strings.Repeat("x", 100))); err != nil {
			t.Fatal(err)
		}
		h.clock = h.clock.Add(24 * time.Hour)
	}
	if err := h.store.SaveSettings(ctx, Settings{RetentionDays: 2, CapBytes: MinCapBytes}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.SaveSettings(ctx, Settings{RetentionDays: 0, CapBytes: MinCapBytes}); err != ErrInvalid {
		t.Fatalf("retention 0 accepted: %v", err)
	}
	result, err := h.store.Maintain(ctx)
	if err != nil || result.Expired != 1 {
		t.Fatalf("retention %+v %v", result, err)
	}
	usage, _ := h.store.Usage(ctx)
	if usage.Segments != 2 {
		t.Fatalf("after retention %+v", usage)
	}
	if got := effectiveCap(10<<30, 1<<30, 0); got != 1<<30/5 {
		t.Fatalf("cap from free space %d", got)
	}
	entries, _ := os.ReadDir(filepath.Join(h.store.Dir, "host-1", "service_app"))
	if len(entries) != 4 { // two segments, each a .jsonl.gz and a .bloom
		t.Fatalf("files left %d", len(entries))
	}
}

func TestAccessLogAttackSummary(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.sources(t, "host-1", Source{Kind: "access", Target: "/var/log/nginx/access.log"})
	line := func(ip, path string, status int) string {
		return ip + ` - - [18/Nov/2026:10:01:02 +0000] "GET ` + path + ` HTTP/1.1" ` + strconv.Itoa(status) + ` 153 "-" "curl/8"`
	}
	batch := []string{line("203.0.113.9", "/index.html", 200)}
	for i := 0; i < 12; i++ {
		batch = append(batch, line("198.51.100.7", "/item?id=1%20UNION%20SELECT%20password%20FROM%20users", 404))
	}
	batch = append(batch, line("198.51.100.7", "/.env", 404), line("198.51.100.7", "/../../etc/passwd", 400))
	if _, _, err := h.store.Ingest(ctx, "host-1", nil, events("access:/var/log/nginx/access.log", 1, batch...)); err != nil {
		t.Fatal(err)
	}
	summary, err := h.store.Attacks(ctx, nil, 7)
	if err != nil || summary.Sources != 1 || len(summary.Attackers) != 1 {
		t.Fatalf("summary %+v %v", summary, err)
	}
	attacker := summary.Attackers[0]
	if attacker.Client != "198.51.100.7" || !attacker.Flagged || attacker.Signatures["sqli"] != 12 || attacker.Signatures["sensitive"] != 1 || attacker.Signatures["traversal"] != 1 || attacker.NotFound != 13 || len(attacker.Paths) != 3 {
		t.Fatalf("attacker %+v", attacker)
	}
	if len(summary.Days) != 1 || summary.Days[0].Requests != 15 || summary.Days[0].Clients != 2 {
		t.Fatalf("days %+v", summary.Days)
	}
	// A second batch adds to the same day.
	if _, _, err := h.store.Ingest(ctx, "host-1", nil, events("access:/var/log/nginx/access.log", 16, line("198.51.100.7", "/wp-config.php.bak", 404))); err != nil {
		t.Fatal(err)
	}
	summary, _ = h.store.Attacks(ctx, []string{"host-1"}, 7)
	if summary.Attackers[0].NotFound != 14 || summary.Attackers[0].Signatures["sensitive"] != 2 {
		t.Fatalf("merged %+v", summary.Attackers[0])
	}
	if empty, _ := h.store.Attacks(ctx, []string{}, 7); len(empty.Attackers) != 0 {
		t.Fatal("no hosts should show nothing")
	}
}

func TestGramsCoverSubstrings(t *testing.T) {
	filter := newBloom(1 << 12)
	for _, gram := range grams("Connection refused by 数据库服务器") {
		filter.add(gram)
	}
	m := newMatcher(Query{Text: "nnect 据库服"})
	if m.skip(filter) {
		t.Fatal("a substring was ruled out")
	}
	if !newMatcher(Query{Text: "timeout"}).skip(filter) {
		t.Fatal("an absent word was not ruled out")
	}
}
