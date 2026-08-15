package agentclient

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

// Operations is the Agent-side implementation of fixed shell sessions. It
// never accepts executable paths or network targets from Panel frames.
type Operations struct {
	mu           sync.Mutex
	sessions     map[string]processSession
	fileSessions map[string]struct{}
	files        fileaccess.Policy
}
type processSession struct {
	cancel context.CancelFunc
	input  io.WriteCloser
}

func NewOperations(policy fileaccess.Policy) *Operations {
	return &Operations{sessions: map[string]processSession{}, fileSessions: map[string]struct{}{}, files: policy}
}

func (o *Operations) Handle(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	switch frame.Type {
	case "open":
		if frame.Purpose == "file" {
			o.mu.Lock()
			o.fileSessions[frame.SessionID] = struct{}{}
			o.mu.Unlock()
			_ = send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID})
			return
		}
		o.open(parent, frame, send)
	case "input":
		o.input(frame, send)
	case "data":
		o.file(frame, send)
	case "close":
		o.close(frame.SessionID)
	default:
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "unsupported agent operation frame"})
	}
}

func (o *Operations) file(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var request protocol.FileRequest
	if json.Unmarshal(frame.Payload, &request) != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file request is invalid"})
		return
	}
	o.mu.Lock()
	_, active := o.fileSessions[frame.SessionID]
	o.mu.Unlock()
	if !active {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file session is unavailable"})
		return
	}
	path, err := o.files.Resolve(request.Path)
	if err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file path is denied"})
		return
	}
	var result any
	switch request.Action {
	case "stat":
		info, readErr := os.Stat(path)
		if readErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file stat failed"})
			return
		}
		result = protocol.FileEntry{Name: info.Name(), Path: path, Directory: info.IsDir(), Size: info.Size()}
	case "list":
		entries, readErr := os.ReadDir(path)
		if readErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file list failed"})
			return
		}
		values := make([]protocol.FileEntry, 0, len(entries))
		for _, entry := range entries {
			info, _ := entry.Info()
			size := int64(0)
			if info != nil {
				size = info.Size()
			}
			values = append(values, protocol.FileEntry{Name: entry.Name(), Path: entry.Name(), Directory: entry.IsDir(), Size: size})
		}
		result = values
	case "mkdir":
		if err := os.Mkdir(path, 0700); err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "mkdir failed"})
			return
		}
		result = map[string]bool{"success": true}
	case "delete":
		if err := os.Remove(path); err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "delete failed"})
			return
		}
		result = map[string]bool{"success": true}
	default:
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file operation is unsupported"})
		return
	}
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Payload: protocolPayload(result)})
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
	delete(o.fileSessions, id)
	o.mu.Unlock()
	if session.input != nil {
		_ = session.input.Close()
	}
	if session.cancel != nil {
		session.cancel()
	}
}
func protocolPayload(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }
