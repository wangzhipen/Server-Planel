//go:build windows

package rfbserver

import (
	"sync"
	"testing"
	"time"
)

func TestFollowScreenPrioritizesInputOverCapture(t *testing.T) {
	f := &followScreen{
		calls:      make(chan func()),
		inputCalls: make(chan func(), followInputQueueSize),
		done:       make(chan struct{}),
	}
	go f.runLoop(nil, nil)
	defer f.Close()

	inFlight := make(chan struct{})
	release := make(chan struct{})

	// Occupy the single OS-thread loop with an active capture call.
	firstDone := make(chan struct{})
	go func() {
		f.run(func() {
			close(inFlight)
			<-release
		})
		close(firstDone)
	}()
	select {
	case <-inFlight:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for first call to start")
	}

	var mu sync.Mutex
	var order []string
	record := func(name string) {
		mu.Lock()
		order = append(order, name)
		mu.Unlock()
	}

	// Queue both a regular capture call and a high-priority input call while
	// the loop is busy; once released, input must always execute first.
	captureDone := make(chan struct{})
	go func() {
		f.run(func() { record("capture") })
		close(captureDone)
	}()
	inputDone := make(chan struct{})
	go func() {
		f.runInput(func() { record("input") })
		close(inputDone)
	}()

	// Allow the input call to land in the buffered inputCalls channel before
	// releasing the active call.
	deadline := time.Now().Add(time.Second)
	for len(f.inputCalls) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	close(release)

	for _, ch := range []chan struct{}{firstDone, inputDone, captureDone} {
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for followScreen calls to complete")
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(order) != 2 || order[0] != "input" || order[1] != "capture" {
		t.Fatalf("expected input to preempt capture, got order %v", order)
	}
}

func TestFollowScreenRunInputUnblocksOnClose(t *testing.T) {
	f := &followScreen{
		calls:      make(chan func()),
		inputCalls: make(chan func(), 1),
		done:       make(chan struct{}),
	}
	// Do not start runLoop so the buffered input call stays unconsumed until Close().
	done := make(chan struct{})
	go func() {
		f.runInput(func() {})
		close(done)
	}()
	deadline := time.Now().Add(time.Second)
	for len(f.inputCalls) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	f.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("runInput hung after Close()")
	}
}
