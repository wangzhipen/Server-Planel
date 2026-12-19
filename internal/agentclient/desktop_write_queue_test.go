package agentclient

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

type blockingDesktopConn struct {
	writeStarted chan struct{}
	writeOnce    sync.Once
	closed       chan struct{}
	closeOnce    sync.Once
	writeErr     error
}

func newBlockingDesktopConn(writeErr error) *blockingDesktopConn {
	return &blockingDesktopConn{
		writeStarted: make(chan struct{}),
		closed:       make(chan struct{}),
		writeErr:     writeErr,
	}
}

func (c *blockingDesktopConn) Read([]byte) (int, error) {
	<-c.closed
	return 0, io.EOF
}

func (c *blockingDesktopConn) Write(p []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	c.writeOnce.Do(func() { close(c.writeStarted) })
	<-c.closed
	return 0, net.ErrClosed
}

func (c *blockingDesktopConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return nil
}

func (c *blockingDesktopConn) LocalAddr() net.Addr                { return stubAddr("local") }
func (c *blockingDesktopConn) RemoteAddr() net.Addr               { return stubAddr("remote") }
func (c *blockingDesktopConn) SetDeadline(time.Time) error        { return nil }
func (c *blockingDesktopConn) SetReadDeadline(time.Time) error    { return nil }
func (c *blockingDesktopConn) SetWriteDeadline(time.Time) error   { return nil }

type stubAddr string

func (a stubAddr) Network() string { return "tcp" }
func (a stubAddr) String() string  { return string(a) }

func TestDesktopDataWritesAsynchronouslyInOrder(t *testing.T) {
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{t.TempDir()}})
	clientSide, serverSide := net.Pipe()
	defer serverSide.Close()

	op.desktopDial = func(context.Context, string) (net.Conn, error) {
		return clientSide, nil
	}

	opened := make(chan struct{}, 1)
	send := func(frame protocol.TunnelFrame) error {
		if frame.Type == "opened" {
			select {
			case opened <- struct{}{}:
			default:
			}
		}
		return nil
	}

	op.Handle(context.Background(), protocol.TunnelFrame{
		Type:       "open",
		SessionID:  "desk-fifo",
		Generation: 1,
		Purpose:    "vnc",
	}, send)

	select {
	case <-opened:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for desktop opened frame")
	}

	op.Handle(context.Background(), protocol.TunnelFrame{
		Type:       "data",
		SessionID:  "desk-fifo",
		Generation: 1,
		Purpose:    "vnc",
		Binary:     []byte("hello-"),
	}, send)
	op.Handle(context.Background(), protocol.TunnelFrame{
		Type:       "data",
		SessionID:  "desk-fifo",
		Generation: 1,
		Purpose:    "vnc",
		Binary:     []byte("world"),
	}, send)

	want := []byte("hello-world")
	got := make([]byte, len(want))
	_ = serverSide.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(serverSide, got); err != nil {
		t.Fatalf("failed reading piped desktop bytes: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	op.closeWithGeneration("desk-fifo", 1)
}

func TestDesktopDataQueueOverflowClosesSessionWithoutBlockingTunnelLoop(t *testing.T) {
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{t.TempDir()}})
	conn := newBlockingDesktopConn(nil)
	op.desktopDial = func(context.Context, string) (net.Conn, error) {
		return conn, nil
	}

	var mu sync.Mutex
	var errorsSent []string
	opened := make(chan struct{}, 1)
	send := func(frame protocol.TunnelFrame) error {
		switch frame.Type {
		case "opened":
			select {
			case opened <- struct{}{}:
			default:
			}
		case "error":
			mu.Lock()
			errorsSent = append(errorsSent, frame.Error)
			mu.Unlock()
		}
		return nil
	}

	op.Handle(context.Background(), protocol.TunnelFrame{
		Type:       "open",
		SessionID:  "desk-backpressure",
		Generation: 2,
		Purpose:    "vnc",
	}, send)
	select {
	case <-opened:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for opened frame")
	}

	// First frame enters conn.Write and blocks; subsequent frames must not block
	// the caller and should close the session once the bounded queue overflows.
	op.Handle(context.Background(), protocol.TunnelFrame{
		Type:       "data",
		SessionID:  "desk-backpressure",
		Generation: 2,
		Purpose:    "vnc",
		Binary:     []byte("first"),
	}, send)
	select {
	case <-conn.writeStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("writer goroutine never invoked conn.Write")
	}

	done := make(chan struct{})
	go func() {
		for i := 0; i < desktopWriteQueueSize+5; i++ {
			op.Handle(context.Background(), protocol.TunnelFrame{
				Type:       "data",
				SessionID:  "desk-backpressure",
				Generation: 2,
				Purpose:    "vnc",
				Binary:     []byte("x"),
			}, send)
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("desktopData blocked when local desktop socket stalled")
	}

	select {
	case <-conn.closed:
	case <-time.After(time.Second):
		t.Fatal("expected stalled desktop session to be closed on queue overflow")
	}

	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, msg := range errorsSent {
		if msg == "desktop write queue full" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected desktop write queue full error, got %v", errorsSent)
	}
}

func TestDesktopWriterErrorEmitsErrorAndClosesSession(t *testing.T) {
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{t.TempDir()}})
	conn := newBlockingDesktopConn(errors.New("broken pipe"))
	op.desktopDial = func(context.Context, string) (net.Conn, error) {
		return conn, nil
	}

	opened := make(chan struct{}, 1)
	errCh := make(chan string, 4)
	send := func(frame protocol.TunnelFrame) error {
		switch frame.Type {
		case "opened":
			select {
			case opened <- struct{}{}:
			default:
			}
		case "error":
			errCh <- frame.Error
		}
		return nil
	}

	op.Handle(context.Background(), protocol.TunnelFrame{
		Type:       "open",
		SessionID:  "desk-err",
		Generation: 3,
		Purpose:    "rdp",
	}, send)
	select {
	case <-opened:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for opened frame")
	}

	op.Handle(context.Background(), protocol.TunnelFrame{
		Type:       "data",
		SessionID:  "desk-err",
		Generation: 3,
		Purpose:    "rdp",
		Binary:     []byte("boom"),
	}, send)

	select {
	case msg := <-errCh:
		if msg != "desktop write failed" {
			t.Fatalf("unexpected error frame: %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for desktop write failed error")
	}
	select {
	case <-conn.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("expected session connection to close after write failure")
	}
}
