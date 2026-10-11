package web

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

// Recheck live authorization before forwarding browser input and terminate
// idle upgraded sessions within five seconds of host/session revocation.
// It applies to both Direct and Agent transports without changing either protocol.
type hostAccessWriter struct {
	http.ResponseWriter
	allowed    func() bool
	connection *hostAccessConnection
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
