package agentclient

import (
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"runtime"
	"sync"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// Operations is the Agent-side implementation of fixed shell sessions. It
// never accepts executable paths or network targets from Panel frames.
type Operations struct {
	mu       sync.Mutex
	sessions map[string]processSession
}
type processSession struct {
	cancel context.CancelFunc
	input  io.WriteCloser
}

func NewOperations() *Operations { return &Operations{sessions: map[string]processSession{}} }

func (o *Operations) Handle(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	switch frame.Type {
	case "open":
		o.open(parent, frame, send)
	case "input":
		o.input(frame, send)
	case "close":
		o.close(frame.SessionID)
	default:
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "unsupported agent operation frame"})
	}
}

func (o *Operations) open(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	if frame.SessionID == "" || (frame.Purpose != "shell" && frame.Purpose != "powershell") {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "unsupported shell purpose"})
		return
	}
	if frame.Purpose == "powershell" && runtime.GOOS != "windows" {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "PowerShell is available only on Windows Agents"})
		return
	}
	ctx, cancel := context.WithCancel(parent)
	o.mu.Lock()
	if _, exists := o.sessions[frame.SessionID]; exists {
		o.mu.Unlock()
		cancel()
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "shell session already exists"})
		return
	}
	o.sessions[frame.SessionID] = processSession{cancel: cancel}
	o.mu.Unlock()
	command, args := fixedShell(frame.Purpose)
	cmd := exec.CommandContext(ctx, command, args...)
	input, err := cmd.StdinPipe()
	if err != nil {
		o.finish(frame.SessionID, send, err)
		return
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		o.finish(frame.SessionID, send, err)
		return
	}
	errors, err := cmd.StderrPipe()
	if err != nil {
		o.finish(frame.SessionID, send, err)
		return
	}
	if err = cmd.Start(); err != nil {
		o.finish(frame.SessionID, send, err)
		return
	}
	_ = send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID})
	go o.copyOutput(frame.SessionID, output, send)
	go o.copyOutput(frame.SessionID, errors, send)
	go func() { err := cmd.Wait(); _ = input.Close(); o.finish(frame.SessionID, send, err) }()
	// The writer is retained as a session-local closure without exposing the
	// process or executable selection to callers.
	o.mu.Lock()
	o.sessions[frame.SessionID] = processSession{cancel: cancel, input: input}
	o.mu.Unlock()
}

func fixedShell(purpose string) (string, []string) {
	if purpose == "powershell" {
		return "powershell.exe", []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "-"}
	}
	if runtime.GOOS == "windows" {
		return "cmd.exe", []string{"/Q"}
	}
	return "/bin/sh", []string{"-i"}
}
func (o *Operations) input(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var text string
	if json.Unmarshal(frame.Payload, &text) != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "shell input is invalid"})
		return
	}
	o.mu.Lock()
	session, ok := o.sessions[frame.SessionID]
	o.mu.Unlock()
	if !ok || session.input == nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "shell session is unavailable"})
		return
	}
	if _, err := io.WriteString(session.input, text); err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "shell input failed"})
	}
}
func (o *Operations) copyOutput(id string, reader io.Reader, send func(protocol.TunnelFrame) error) {
	buffer := make([]byte, 16*1024)
	for {
		n, err := reader.Read(buffer)
		if n > 0 {
			_ = send(protocol.TunnelFrame{Type: "data", SessionID: id, Payload: protocolPayload(string(buffer[:n]))})
		}
		if err != nil {
			return
		}
	}
}
func (o *Operations) finish(id string, send func(protocol.TunnelFrame) error, _ error) {
	o.close(id)
	_ = send(protocol.TunnelFrame{Type: "closed", SessionID: id})
}
func (o *Operations) close(id string) {
	o.mu.Lock()
	session := o.sessions[id]
	delete(o.sessions, id)
	o.mu.Unlock()
	if session.input != nil {
		_ = session.input.Close()
	}
	if session.cancel != nil {
		session.cancel()
	}
}
func protocolPayload(value string) json.RawMessage { raw, _ := json.Marshal(value); return raw }
