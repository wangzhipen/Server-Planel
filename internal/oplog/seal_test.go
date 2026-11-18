package oplog

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

func TestHoldsKeepDigestsAndImport(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.sources(t, "host-1", Source{Kind: "service", Target: "app"})
	dayStart := h.clock.Truncate(24 * time.Hour)
	for day := 0; day < 3; day++ {
		if _, _, err := h.store.Ingest(ctx, "host-1", nil, events("service:app", int64(day*10+1), "line "+strings.Repeat("y", 50), "error two")); err != nil {
			t.Fatal(err)
		}
		h.clock = h.clock.Add(24 * time.Hour)
	}
	if _, err := h.store.Maintain(ctx); err != nil { // closes everything
		t.Fatal(err)
	}
	digests, open, err := h.store.Digests(ctx, dayStart, dayStart.Add(24*time.Hour))
	if err != nil || open != 0 || len(digests) != 1 || len(digests[0].SHA256) != 64 {
		t.Fatalf("digests %+v open %d %v", digests, open, err)
	}
	first := digests[0]
	if sum, exists, err := h.store.Digest(ctx, first.ID); err != nil || !exists || sum != first.SHA256 {
		t.Fatalf("digest again %s %v %v", sum, exists, err)
	}
	// Keep the oldest segment from retention twice: a hold, then "waits
	// for the archive"; then let it go.
	if err := h.store.SaveSettings(ctx, Settings{RetentionDays: 1, CapBytes: MinCapBytes}); err != nil {
		t.Fatal(err)
	}
	expiring, err := h.store.Expiring(ctx, 0)
	if err != nil || len(expiring) == 0 {
		t.Fatalf("expiring %v %v", expiring, err)
	}
	reader, row, err := h.store.OpenSegment(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	packed, _ := io.ReadAll(reader)
	reader.Close()
	h.store.Held = func(s Segment) bool { return s.ID == first.ID }
	h.store.Keep = func(s Segment) bool { return false }
	if _, err := h.store.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, _ := h.store.HasSegment(ctx, first.ID); !ok {
		t.Fatal("held segment was removed")
	}
	h.store.Held = nil
	h.store.Keep = func(s Segment) bool { return s.ID == first.ID }
	if _, err := h.store.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, _ := h.store.HasSegment(ctx, first.ID); !ok {
		t.Fatal("kept segment was removed")
	}
	h.store.Keep = nil
	if _, err := h.store.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, _ := h.store.HasSegment(ctx, first.ID); ok {
		t.Fatal("expired segment stayed")
	}
	if _, exists, _ := h.store.Digest(ctx, first.ID); exists {
		t.Fatal("digest of a removed segment")
	}
	// Import it back: searchable again, same hash.
	h.store.Keep = func(s Segment) bool { return true }
	if err := h.store.ImportSegment(ctx, row, packed); err != nil {
		t.Fatal(err)
	}
	if sum, exists, err := h.store.Digest(ctx, first.ID); err != nil || !exists || sum != first.SHA256 {
		t.Fatalf("imported digest %s %v %v", sum, exists, err)
	}
	result, err := h.store.Search(ctx, Query{Text: "error two", From: dayStart.Add(-time.Hour), To: dayStart.Add(30 * time.Hour)})
	if err != nil || len(result.Lines) == 0 {
		t.Fatalf("imported search %+v %v", result, err)
	}
	if err := h.store.ImportSegment(ctx, row, []byte("not gzip")); err == nil {
		t.Fatal("garbage imported")
	}
}

func TestShippedHearsStoredLines(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.sources(t, "host-1", Source{Kind: "service", Target: "app"})
	var heard []ShippedLine
	h.store.Shipped = func(hostID string, lines []ShippedLine) { heard = append(heard, lines...) }
	if _, _, err := h.store.Ingest(ctx, "host-1", nil, events("service:app", 1, "one", "error two", "three")); err != nil {
		t.Fatal(err)
	}
	if len(heard) != 3 || heard[1].Level != LevelError || heard[2].Message != "three" {
		t.Fatalf("heard %+v", heard)
	}
}
