package agenttunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// AgentOpener is the slice of hostconnection.Manager that DialTCP needs.
type AgentOpener interface {
	OpenAgent(context.Context, hosts.User, string, agentsession.Purpose, ...func(*agentsession.Session)) (agentsession.Session, *Channel, error)
	CloseAgent(string)
}

// ErrTargetRefused reports that the Agent rejected or could not reach the target.
var ErrTargetRefused = errors.New("agent could not open the target")

const tcpChunk = 48 << 10

// DialTCP opens a TCP stream from the Agent host to target ("host:port") and
// returns it as a net.Conn. lan selects the Agent's private-network policy.
func DialTCP(ctx context.Context, opener AgentOpener, user hosts.User, hostID, target string, lan bool) (net.Conn, error) {
	mode := ""
	if lan {
		mode = "lan"
	}
	return dialAgent(ctx, opener, user, hostID, target, mode, agentsession.TCP, false)
}

// DialRDP opens an RDP stream from the Agent host to target ("host:port").
// Standard port 3389 uses the dedicated agentsession.RDP purpose (higher Relay
// priority, 256-slot desktop queue, 256 KiB reads); custom non-3389 ports fall
// back to agentsession.TCP because the Agent desktop policy pins RDP to 3389.
func DialRDP(ctx context.Context, opener AgentOpener, user hosts.User, hostID, target string, lan bool) (net.Conn, error) {
	mode := ""
	if lan {
		mode = "lan"
	}
	purpose := agentsession.TCP
	if _, port, err := net.SplitHostPort(strings.TrimSpace(target)); err == nil && port == "3389" {
		purpose = agentsession.RDP
	}
	return dialAgent(ctx, opener, user, hostID, target, mode, purpose, false)
}

// ErrUDPUnsupported means the Agent is too old to relay datagrams.
var ErrUDPUnsupported = errors.New("the Agent on this host does not support UDP forwarding; upgrade the Agent")

// DialUDP opens a datagram relay from the Agent host to target. Each Write is
// sent as one datagram and each Read returns one datagram.
func DialUDP(ctx context.Context, opener AgentOpener, user hosts.User, hostID, target string, lan bool) (net.Conn, error) {
	mode := "udp"
	if lan {
		mode = "lan-udp"
	}
	return dialAgent(ctx, opener, user, hostID, target, mode, agentsession.TCP, true)
}

func dialAgent(ctx context.Context, opener AgentOpener, user hosts.User, hostID, target, mode string, purpose agentsession.Purpose, datagram bool) (net.Conn, error) {
	if opener == nil {
		return nil, ErrSession
	}
	// The caller's context bounds opening only (the wait below): a WebSocket
	// dialer cancels its handshake context as soon as the handshake ends,
	// and a Relay channel bound to it closed right after, so K8s terminals
	// through remote Agents ended at once. The conn's Close ends the session.
	session, channel, err := opener.OpenAgent(context.WithoutCancel(ctx), user, hostID, purpose, func(s *agentsession.Session) {
		s.Target, s.TargetMode = target, mode
	})
	if err != nil {
		return nil, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for {
		frame, receiveErr := channel.Receive(waitCtx)
		if receiveErr != nil {
			opener.CloseAgent(session.ID)
			return nil, receiveErr
		}
		switch frame.Type {
		case "opened":
			if datagram && !strings.Contains(string(frame.Payload), `"udp"`) {
				_ = channel.Send(protocol.TunnelFrame{Type: "close", SessionID: session.ID, Purpose: string(purpose)})
				opener.CloseAgent(session.ID)
				return nil, ErrUDPUnsupported
			}
			connCtx, connCancel := context.WithCancel(context.Background())
			return &agentConn{channel: channel, sessionID: session.ID, purpose: purpose, close: func() { opener.CloseAgent(session.ID) }, ctx: connCtx, cancel: connCancel, target: target, datagram: datagram}, nil
		case "error", "closed":
			opener.CloseAgent(session.ID)
			if frame.Error != "" {
				return nil, errors.Join(ErrTargetRefused, errors.New(frame.Error))
			}
			return nil, ErrTargetRefused
		}
	}
}

type agentConn struct {
	channel   *Channel
	sessionID string
	purpose   agentsession.Purpose
	close     func()
	target    string
	// datagram keeps frame boundaries: one Read/Write is one UDP datagram.
	datagram bool

	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once

	readMu  sync.Mutex
	pending []byte
	eof     bool
	writeMu sync.Mutex

	deadlineMu sync.Mutex
	deadline   time.Time
}

func (c *agentConn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	for len(c.pending) == 0 {
		if c.eof {
			return 0, io.EOF
		}
		ctx := c.ctx
		c.deadlineMu.Lock()
		deadline := c.deadline
		c.deadlineMu.Unlock()
		var cancel context.CancelFunc
		if !deadline.IsZero() {
			ctx, cancel = context.WithDeadline(ctx, deadline)
		}
		frame, err := c.channel.Receive(ctx)
		if cancel != nil {
			cancel()
		}
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return 0, timeoutError{}
			}
			if c.ctx.Err() != nil {
				return 0, net.ErrClosed
			}
			return 0, io.EOF
		}
		switch frame.Type {
		case "data":
			payload := frame.Binary
			if len(payload) == 0 {
				payload = frame.Payload
			}
			c.pending = payload
		case "closed", "error":
			c.eof = true
		}
	}
	n := copy(p, c.pending)
	c.pending = c.pending[n:]
	if c.datagram {
		// A datagram larger than the caller's buffer is truncated, as UDP does.
		c.pending = nil
	}
	return n, nil
}

func (c *agentConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.ctx.Err() != nil {
		return 0, net.ErrClosed
	}
	if c.datagram {
		if len(p) > 65507 {
			return 0, errors.New("datagram too large")
		}
		if err := c.channel.Send(protocol.TunnelFrame{Type: "data", SessionID: c.sessionID, Purpose: string(c.purpose), Binary: append([]byte(nil), p...)}); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	written := 0
	for written < len(p) {
		end := min(written+tcpChunk, len(p))
		chunk := append([]byte(nil), p[written:end]...)
		if err := c.channel.Send(protocol.TunnelFrame{Type: "data", SessionID: c.sessionID, Purpose: string(c.purpose), Binary: chunk}); err != nil {
			return written, err
		}
		written = end
	}
	return written, nil
}

func (c *agentConn) Close() error {
	c.once.Do(func() {
		_ = c.channel.Send(protocol.TunnelFrame{Type: "close", SessionID: c.sessionID, Purpose: string(c.purpose)})
		c.cancel()
		c.close()
	})
	return nil
}

func (c *agentConn) LocalAddr() net.Addr  { return tunnelAddr("agent-tunnel") }
func (c *agentConn) RemoteAddr() net.Addr { return tunnelAddr(c.target) }
func (c *agentConn) SetDeadline(t time.Time) error {
	return c.SetReadDeadline(t)
}
func (c *agentConn) SetReadDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	c.deadline = t
	c.deadlineMu.Unlock()
	return nil
}
func (c *agentConn) SetWriteDeadline(time.Time) error { return nil }

type tunnelAddr string

func (a tunnelAddr) Network() string { return "agent" }
func (a tunnelAddr) String() string  { return string(a) }

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }
