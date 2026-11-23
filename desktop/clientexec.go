package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

// The assistant's channel to this computer (DA0,
// docs/ai-desktop-agent-design-2026-11.md §2). While the person is signed in
// to a panel, the client keeps one WebSocket open to it; the panel's agent
// runs operations here through it (a folder the person granted, commands in
// it) without a card per call. Every operation checks its own limits here:
// granted folders only, nothing elevated. The panel only routes.

const (
	clientExecPath = "/api/v8/ai/client-exec"
	// clientExecFrame is the most one frame carries; bigger results go in
	// chunks.
	clientExecFrame = 512 << 10
)

var deviceIDPattern = regexp.MustCompile(`^[a-z0-9]{16,32}$`)

// clientOp runs one operation. args is the operation's JSON; the result is
// encoded as the reply's data.
type clientOp func(ctx context.Context, g *Gateway, args json.RawMessage) (any, error)

// clientOps are the operations this client offers; later batches (DA1–DA3)
// add the workspace, browser and terminal ones.
var clientOps = map[string]clientOp{
	"client.echo": func(_ context.Context, _ *Gateway, args json.RawMessage) (any, error) {
		return json.RawMessage(args), nil
	},
}

type execFrame struct {
	Type   string          `json:"type"`
	ID     string          `json:"id,omitempty"`
	Op     string          `json:"op,omitempty"`
	Args   json.RawMessage `json:"args,omitempty"`
	OK     bool            `json:"ok,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
	Chunk  string          `json:"chunk,omitempty"`
	Error  string          `json:"error,omitempty"`
	Device *execDevice     `json:"device,omitempty"`
}

type execDevice struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Version string   `json:"version"`
	OS      string   `json:"os"`
	Ops     []string `json:"ops"`
	Shells  []string `json:"shells,omitempty"`
}

func init() {
	clientOps["client.info"] = func(context.Context, *Gateway, json.RawMessage) (any, error) { return clientInfo(), nil }
}

var deviceIDOnce struct {
	sync.Once
	id string
}

// deviceID names this computer to the panel; it stays the same across runs.
func deviceID() string {
	deviceIDOnce.Do(func() {
		file := filepath.Join(dataDir(), "device-id")
		if raw, err := os.ReadFile(file); err == nil {
			if value := strings.TrimSpace(string(raw)); deviceIDPattern.MatchString(value) {
				deviceIDOnce.id = value
				return
			}
		}
		buffer := make([]byte, 12)
		_, _ = rand.Read(buffer)
		deviceIDOnce.id = hex.EncodeToString(buffer)
		_ = os.MkdirAll(filepath.Dir(file), 0o700)
		_ = os.WriteFile(file, []byte(deviceIDOnce.id), 0o600)
	})
	return deviceIDOnce.id
}

// clientShells are the shells found on this computer, preferred first.
func clientShells() []string {
	found := []string{}
	for _, name := range []string{"pwsh", "powershell", "bash", "cmd"} {
		if name == "bash" {
			if gitBash() != "" {
				found = append(found, name)
			}
			continue
		}
		if _, err := exec.LookPath(name); err == nil {
			found = append(found, name)
		}
	}
	return found
}

// gitBash is Git for Windows' bash, never WSL's bash.exe in System32.
func gitBash() string {
	candidates := []string{}
	if git, err := exec.LookPath("git"); err == nil {
		// …\Git\cmd\git.exe → …\Git\bin\bash.exe
		candidates = append(candidates, filepath.Join(filepath.Dir(filepath.Dir(git)), "bin", "bash.exe"))
	}
	for _, root := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramW6432"), os.Getenv("LocalAppData") + `\Programs`} {
		if root != "" {
			candidates = append(candidates, filepath.Join(root, "Git", "bin", "bash.exe"))
		}
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func clientInfo() execDevice {
	name, _ := os.Hostname()
	ops := make([]string, 0, len(clientOps))
	for op := range clientOps {
		ops = append(ops, op)
	}
	return execDevice{ID: deviceID(), Name: name, Version: displayVersion(), OS: runtime.GOOS + "/" + runtime.GOARCH, Ops: ops, Shells: clientShells()}
}

// clientExecRunning keeps one channel per panel in this process.
var clientExecRunning sync.Map

// startClientExec keeps the channel open while the gateway lives: it waits
// for a sign-in, connects, and reconnects after a drop (2 s, doubling to a
// minute). stop ends it.
func (g *Gateway) startClientExec(stop <-chan struct{}) {
	if !g.hasPanel {
		return
	}
	if _, running := clientExecRunning.LoadOrStore(g.panel.ID, true); running {
		return
	}
	go func() {
		defer clientExecRunning.Delete(g.panel.ID)
		backoff := 2 * time.Second
		for {
			if g.hasSession() {
				began := time.Now()
				err := g.serveClientExec(stop)
				if time.Since(began) > time.Minute {
					backoff = 2 * time.Second
				}
				if err != nil && !errors.Is(err, errExecStopped) {
					logf("assistant channel: %v", err)
				}
			}
			select {
			case <-stop:
				return
			case <-time.After(backoff):
			}
			if g.hasSession() {
				backoff = min(backoff*2, time.Minute)
			} else {
				backoff = 15 * time.Second
			}
		}
	}()
}

var errExecStopped = errors.New("stopped")

// serveClientExec runs one connection until it drops or stop closes.
func (g *Gateway) serveClientExec(stop <-chan struct{}) error {
	conn, err := g.dialPanel(clientExecPath)
	if err != nil {
		return err
	}
	return g.runClientExec(conn, stop)
}

// runClientExec serves one open connection.
func (g *Gateway) runClientExec(conn *websocket.Conn, stop <-chan struct{}) error {
	session := &execSession{conn: conn, gateway: g, running: map[string]context.CancelFunc{}}
	defer session.close()
	device := clientInfo()
	if err := session.write(execFrame{Type: "hello", Device: &device}); err != nil {
		return err
	}
	execOnline.Store(g.panel.ID, time.Now().Unix())
	defer execOnline.Delete(g.panel.ID)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-stop:
			session.close()
		case <-done:
		}
	}()
	for {
		// The panel pings every 25 s.
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		var frame execFrame
		if err := conn.ReadJSON(&frame); err != nil {
			select {
			case <-stop:
				return errExecStopped
			default:
			}
			return err
		}
		switch frame.Type {
		case "ping":
			_ = session.write(execFrame{Type: "pong"})
		case "exec":
			session.start(frame)
		case "cancel":
			session.cancel(frame.ID)
		case "error":
			return errors.New(frame.Error)
		}
	}
}

type execSession struct {
	conn    *websocket.Conn
	gateway *Gateway
	writeMu sync.Mutex
	mu      sync.Mutex
	running map[string]context.CancelFunc
	once    sync.Once
}

func (s *execSession) write(frame execFrame) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return s.conn.WriteJSON(frame)
}

func (s *execSession) close() {
	s.once.Do(func() {
		s.mu.Lock()
		for _, cancel := range s.running {
			cancel()
		}
		s.mu.Unlock()
		_ = s.conn.Close()
	})
}

func (s *execSession) cancel(id string) {
	s.mu.Lock()
	cancel := s.running[id]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// start runs an operation in its own goroutine and answers when it ends.
func (s *execSession) start(frame execFrame) {
	if appLocked.Load() {
		_ = s.write(execFrame{Type: "result", ID: frame.ID, Error: "client is locked"})
		return
	}
	op, ok := clientOps[frame.Op]
	if !ok || frame.ID == "" || len(frame.ID) > 64 {
		_ = s.write(execFrame{Type: "result", ID: frame.ID, Error: "this client cannot run " + clipHead(frame.Op, 60) + "; update the Server Panel client"})
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	if _, exists := s.running[frame.ID]; exists {
		s.mu.Unlock()
		cancel()
		_ = s.write(execFrame{Type: "result", ID: frame.ID, Error: "duplicate operation id"})
		return
	}
	if len(s.running) >= 32 {
		s.mu.Unlock()
		cancel()
		_ = s.write(execFrame{Type: "result", ID: frame.ID, Error: "too many concurrent client operations"})
		return
	}
	s.running[frame.ID] = cancel
	s.mu.Unlock()
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				logf("assistant operation %s panicked: %v", frame.Op, recovered)
				_ = s.write(execFrame{Type: "result", ID: frame.ID, Error: "the client failed while running this operation"})
			}
			s.mu.Lock()
			delete(s.running, frame.ID)
			s.mu.Unlock()
			cancel()
		}()
		value, err := op(ctx, s.gateway, frame.Args)
		if err != nil {
			_ = s.write(execFrame{Type: "result", ID: frame.ID, Error: clipHead(err.Error(), 2000)})
			return
		}
		data, err := json.Marshal(value)
		if err != nil {
			_ = s.write(execFrame{Type: "result", ID: frame.ID, Error: "the result could not be encoded"})
			return
		}
		s.reply(frame.ID, data)
	}()
}

// reply sends a result, in chunks when it is bigger than one frame.
func (s *execSession) reply(id string, data []byte) {
	if len(data) <= clientExecFrame {
		_ = s.write(execFrame{Type: "result", ID: id, OK: true, Data: data})
		return
	}
	for start, end := 0, 0; start < len(data); start = end {
		end = min(start+clientExecFrame, len(data))
		// Never split a character: the chunk travels as a JSON string.
		for end < len(data) && end > start+1 && !utf8.RuneStart(data[end]) {
			end--
		}
		if s.write(execFrame{Type: "chunk", ID: id, Chunk: string(data[start:end])}) != nil {
			return
		}
	}
	_ = s.write(execFrame{Type: "result", ID: id, OK: true})
}

// clipHead keeps the start of a message.
func clipHead(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "…"
}
