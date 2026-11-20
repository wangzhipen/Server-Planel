package agenttunnel

import (
	"context"
	"sync"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// terminalBacklogMax bounds the shell output waiting for a slow browser. Past
// it the oldest output is dropped and the browser is told how much (T-01,
// 2026-11 inspection): a browser that cannot keep up must not hold up the
// Agent's tunnel, or Ctrl+C and the Agent's other sessions wait behind it.
const terminalBacklogMax = 256 << 10

// terminalOutbox holds frames from the Agent until the browser takes them.
type terminalOutbox struct {
	mu      sync.Mutex
	frames  []protocol.TunnelFrame
	size    int
	dropped int
	closed  bool
	wake    chan struct{}
}

func newTerminalOutbox() *terminalOutbox { return &terminalOutbox{wake: make(chan struct{}, 1)} }

func (b *terminalOutbox) push(frame protocol.TunnelFrame) {
	b.mu.Lock()
	b.frames = append(b.frames, frame)
	if frame.Type == "data" {
		b.size += len(frame.Payload)
	}
	for b.size > terminalBacklogMax {
		oldest := -1
		for index, item := range b.frames {
			if item.Type == "data" {
				oldest = index
				break
			}
		}
		if oldest < 0 {
			break
		}
		b.size -= len(b.frames[oldest].Payload)
		b.dropped += len(b.frames[oldest].Payload)
		b.frames = append(b.frames[:oldest], b.frames[oldest+1:]...)
	}
	b.mu.Unlock()
	b.signal()
}

func (b *terminalOutbox) close() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.signal()
}

func (b *terminalOutbox) signal() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// take waits for frames and returns them with the bytes dropped before them;
// open is false once the Agent side ended and nothing is left.
func (b *terminalOutbox) take(ctx context.Context) (frames []protocol.TunnelFrame, dropped int, open bool) {
	for {
		b.mu.Lock()
		if len(b.frames) > 0 || b.dropped > 0 || b.closed {
			frames, dropped, open = b.frames, b.dropped, !b.closed
			b.frames, b.size, b.dropped = nil, 0, 0
			if !open && len(frames) > 0 {
				// Deliver what is left first; report closed on the next call.
				open = true
			}
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
		select {
		case <-b.wake:
		case <-ctx.Done():
			return nil, 0, false
		}
	}
}

// relayTerminal moves a shell's frames from the Agent to the browser. Taking
// from the Agent never waits for the browser.
func relayTerminal(ctx context.Context, receive func(context.Context) (protocol.TunnelFrame, error), write func(any) error) {
	box := newTerminalOutbox()
	go func() {
		defer box.close()
		for {
			frame, err := receive(ctx)
			if err != nil {
				return
			}
			box.push(frame)
		}
	}()
	for {
		frames, dropped, open := box.take(ctx)
		if dropped > 0 {
			if write(map[string]any{"type": "omitted", "bytes": dropped}) != nil {
				return
			}
		}
		for _, frame := range frames {
			if write(frame) != nil {
				return
			}
		}
		if !open {
			return
		}
	}
}
