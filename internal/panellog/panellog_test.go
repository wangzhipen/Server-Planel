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
	for message, want := range map[string]string{
		"INFO request failed (request canceled)": "info", "[WARN] cannot reach it": "warn",
		"2026/11/30 08:00:00 INFO request failed": "info", "ERROR x": "error", "request failed": "error",
	} {
		if got := Level(message); got != want {
			t.Errorf("%q is %s, want %s", message, got, want)
		}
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

func TestStructuredLinesKeepTheirRequestID(t *testing.T) {
	ring := NewRing(10, nil, false)
	_, _ = ring.Write([]byte("ERROR request failed request_id=client-req-0001 user=alice host=web-1 module=docker status=500\n"))
	_, _ = ring.Write([]byte("WARN slow request request_id=0f8c2d1e-aaaa-bbbb-cccc-123456789abc\n"))
	entries := ring.Entries(Filter{Level: "info"})
	if len(entries) != 2 || entries[0].RequestID != "client-req-0001" || entries[0].Level != "error" || entries[1].Level != "warn" || entries[1].RequestID != "0f8c2d1e-aaaa-bbbb-cccc-123456789abc" {
		t.Fatalf("entries: %+v", entries)
	}
	if found := ring.Entries(Filter{Query: "client-req-0001"}); len(found) != 1 {
		t.Fatalf("search by request ID: %+v", found)
	}
}
