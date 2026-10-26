package web

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/termrec"
)

// Recheck live authorization before forwarding browser input and terminate
// idle upgraded sessions within five seconds of host/session revocation.
// It applies to both Direct and Agent transports without changing either protocol.
type hostAccessWriter struct {
	http.ResponseWriter
	allowed    func() bool
	connection *hostAccessConnection
	// recorder, when set, sees everything sent to the browser.
	recorder *termrec.Recorder
}

// recordingConn hands what the server writes, and the browser's size
// changes, to a terminal recorder.
type recordingConn struct {
	net.Conn
	recorder *termrec.Recorder
}

func (c recordingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.recorder.ClientBytes(p[:n])
	}
	return n, err
}

func (c recordingConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if n > 0 {
		c.recorder.ServerBytes(p[:n])
	}
	return n, err
}

func (w *hostAccessWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("WebSocket upgrade unavailable")
	}
	conn, buffered, err := hijacker.Hijack()
	if err != nil {
		return nil, nil, err
	}
	if buffered.Reader.Buffered() != 0 {
		_ = conn.Close()
		return nil, nil, errors.New("unexpected data before WebSocket upgrade")
	}
	guarded := newHostAccessConnection(conn, w.allowed, 5*time.Second)
	w.connection = guarded
	if w.recorder != nil {
		recorded := recordingConn{Conn: guarded, recorder: w.recorder}
		return recorded, bufio.NewReadWriter(bufio.NewReader(recorded), bufio.NewWriter(recorded)), nil
	}
	return guarded, bufio.NewReadWriter(bufio.NewReader(guarded), bufio.NewWriter(guarded)), nil
}

type hostAccessConnection struct {
	net.Conn
	allowed func() bool
	done    chan struct{}
	once    sync.Once
}

func newHostAccessConnection(conn net.Conn, allowed func() bool, interval time.Duration) *hostAccessConnection {
	c := &hostAccessConnection{Conn: conn, allowed: allowed, done: make(chan struct{})}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-c.done:
				return
			case <-ticker.C:
				if !c.allowed() {
					_ = c.Close()
					return
				}
			}
		}
	}()
	return c
}
func (c *hostAccessConnection) Read(p []byte) (int, error) {
	if !c.allowed() {
		_ = c.Close()
		return 0, net.ErrClosed
	}
	n, err := c.Conn.Read(p)
	if n > 0 && !c.allowed() {
		_ = c.Close()
		return 0, net.ErrClosed
	}
	return n, err
}
func (c *hostAccessConnection) Close() error {
	var err error
	c.once.Do(func() { close(c.done); err = c.Conn.Close() })
	return err
}
