package panellog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRingKeepsRecentLinesAndFilters(t *testing.T) {
	var out bytes.Buffer
	ring := NewRing(3, &out, true)
	_, _ = ring.Write([]byte("panel started\nbackup failed: disk full request_id=0123abcd-ef\n"))
	_, _ = ring.Write([]byte("probe slow"))
	_, _ = ring.Write([]byte(" to answer\nlast line\n"))
	entries := ring.Entries(Filter{})
	if len(entries) != 3 || entries[0].Message != "backup failed: disk full request_id=0123abcd-ef" || entries[1].Message != "probe slow to answer" {
		t.Fatalf("entries=%+v", entries)
	}
	if entries[0].Level != "error" || entries[0].RequestID != "0123abcd-ef" || entries[1].Level != "warn" || entries[2].Level != "info" {
		t.Fatalf("levels=%+v", entries)
	}
	if got := ring.Entries(Filter{Level: "warn"}); len(got) != 2 {
		t.Fatalf("warn+=%+v", got)
	}
	if got := ring.Entries(Filter{Query: "DISK full"}); len(got) != 1 {
		t.Fatalf("query=%+v", got)
	}
	if got := ring.Entries(Filter{After: entries[1].Seq}); len(got) != 1 || got[0].Message != "last line" {
		t.Fatalf("after=%+v", got)
	}
	first := strings.SplitN(out.String(), "\n", 2)[0]
	var decoded map[string]any
	if json.Unmarshal([]byte(first), &decoded) != nil || decoded["msg"] != "panel started" || decoded["level"] != "info" {
		t.Fatalf("json line %q", first)
	}
}
