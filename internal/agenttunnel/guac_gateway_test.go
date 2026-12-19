package agenttunnel

import (
	"sync"
	"testing"
	"time"
)

func TestAsyncGuacRecorderDoesNotBlockLivePathWhenDiskStalls(t *testing.T) {
	block := make(chan struct{})
	firstStarted := make(chan struct{})
	var mu sync.Mutex
	var written []string

	rec := newAsyncGuacRecorder(func(chunk string) {
		mu.Lock()
		isFirst := len(written) == 0
		mu.Unlock()
		if isFirst {
			close(firstStarted)
			<-block
		}
		mu.Lock()
		written = append(written, chunk)
		mu.Unlock()
	}, 2)

	if !rec.Enqueue("frame-1") {
		t.Fatal("expected first chunk to enqueue")
	}
	select {
	case <-firstStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for recorder goroutine to pick up first chunk")
	}

	// Fill the 2-slot buffer while disk write is blocked, then verify overflow
	// drops immediately instead of stalling the live frame sender.
	if !rec.Enqueue("frame-2") || !rec.Enqueue("frame-3") {
		t.Fatal("expected buffered chunks to enqueue")
	}
	done := make(chan bool, 1)
	go func() {
		done <- rec.Enqueue("frame-4-dropped")
	}()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("expected overflow chunk to be dropped when queue is full")
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("Enqueue blocked while disk writer was stalled")
	}

	close(block)
	rec.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(written) != 3 || written[0] != "frame-1" || written[1] != "frame-2" || written[2] != "frame-3" {
		t.Fatalf("unexpected drained chunks: %v", written)
	}
}
