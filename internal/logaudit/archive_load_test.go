package logaudit

import (
	"context"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// LOAD_ARCHIVE=1 go test ./internal/logaudit -run ArchiveLoad -v
func TestArchiveLoad(t *testing.T) {
	if os.Getenv("LOAD_ARCHIVE") == "" {
		t.Skip("load drill: set LOAD_ARCHIVE=1")
	}
	service, _ := newService(t)
	ctx := context.Background()
	service.Store.ArchiveDir = t.TempDir()
	old := testNow.Add(-40 * 24 * time.Hour)
	service.Now = func() time.Time { return old }
	const total = 200000
	seq := int64(0)
	for batch := 0; batch < total/1000; batch++ {
		events := make([]protocol.LogEvent, 0, 1000)
		for i := 0; i < 1000; i++ {
			seq++
			item := event("auth", seq, KindLoginFailure)
			item.Time = old.Format(time.RFC3339Nano)
			item.Message = "Failed password for invalid user admin" + strconv.Itoa(i) + " from 203.0.113." + strconv.Itoa(i%250) + " port 52144 ssh2"
			events = append(events, item)
		}
		if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, events); err != nil {
			t.Fatal(err)
		}
	}
	service.Now = func() time.Time { return testNow }
	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	peak := uint64(0)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapAlloc)
			}
		}
	}()
	start := time.Now()
	moved, err := service.Store.Archive(ctx, testNow.Add(-ArchiveAfter))
	archived := time.Since(start)
	start = time.Now()
	check, verr := service.Store.Verify(ctx, "h1")
	verified := time.Since(start)
	start = time.Now()
	list, count, lerr := service.Store.List(ctx, Filter{HostID: "h1", Query: "203.0.113.7 ", Limit: 50})
	listed := time.Since(start)
	close(done)
	segments, _ := service.Store.Segments(ctx, "h1")
	size := int64(0)
	for _, seg := range segments {
		size += seg.Bytes
	}
	t.Logf("moved %d in %v; %d segments, %.1f MB; verify %v (%+v); list %d of %d in %v; peak heap %.0f MB (from %.0f)",
		moved, archived, len(segments), float64(size)/1e6, verified, check.Intact, len(list), count, listed, float64(peak)/1e6, float64(before.HeapAlloc)/1e6)
	if err != nil || verr != nil || lerr != nil || moved != total || !check.Intact || count == 0 {
		t.Fatalf("archive %v verify %v list %v", err, verr, lerr)
	}
}
