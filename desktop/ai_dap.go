package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// Debug adapters for workspaces on this computer: the code editor's
// debugger (internal/aitools/ide_debug.go) for Go (Delve) and Python
// (debugpy). As with the language servers (ai_lsp.go), the panel speaks the
// protocol; the client starts only the adapters below, in a granted folder,
// carries the bytes and says when the answer the panel waits for has come.
// Delve has no stdio mode: it is started with --client-addr and dials back
// to a port this client listens on, on 127.0.0.1 only, for that one
// connection. Adapters share the language servers' list, idle stop and job
// (they end with the client).

const aiDAPConnect = 20 * time.Second

// allowedDAPAdapters are the adapters the client starts and their own
// arguments; the panel names candidates, never arguments.
var allowedDAPAdapters = map[string][]string{
	"dlv":             {"dap", "--client-addr={addr}"},
	"debugpy-adapter": nil,
	"python":          {"-m", "debugpy.adapter"},
	"py":              {"-3", "-m", "debugpy.adapter"},
}

var dapLangs = map[string]bool{"debug-go": true, "debug-python": true}

type dapStartArgs struct {
	Root       string   `json:"root"`
	Lang       string   `json:"lang"`
	Cwd        string   `json:"cwd"`
	Candidates []string `json:"candidates"`
}

type dapExchangeArgs struct {
	Root    string   `json:"root"`
	Lang    string   `json:"lang"`
	Data    string   `json:"data"`
	Seqs    []int    `json:"seqs"`
	Events  []string `json:"events"`
	Timeout int      `json:"timeout"`
}

func init() {
	clientOps["dap.start"] = opDAPStart
	clientOps["dap.exchange"] = opDAPExchange
	clientOps["dap.stop"] = opLSPStop
}

// dapSearchDirs are the per-user folders adapters are installed in besides
// PATH: go install, pip install --user and the python.org installer.
func dapSearchDirs() []string {
	home, _ := os.UserHomeDir()
	dirs := []string{filepath.Join(home, "go", "bin"), filepath.Join(home, ".local", "bin"), filepath.Join(home, "AppData", "Roaming", "Python", "Scripts")}
	for _, base := range []string{os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA")} {
		if base == "" {
			continue
		}
		for _, pattern := range []string{filepath.Join(base, "Python", "Python3*", "Scripts"), filepath.Join(base, "Programs", "Python", "Python3*", "Scripts"), filepath.Join(base, "Programs", "Python", "Python3*")} {
			matches, _ := filepath.Glob(pattern)
			dirs = append(dirs, matches...)
		}
	}
	return dirs
}

// findDAPAdapter is the first known candidate installed. The Microsoft
// Store's python.exe stand-in (WindowsApps) only opens the Store, so it
// does not count.
func findDAPAdapter(names []string) (string, []string, bool) {
	for _, name := range names {
		canonical, allowed := allowedDAPAdapters[name]
		if !allowed {
			continue
		}
		places := []string{}
		if found, err := exec.LookPath(name); err == nil {
			places = append(places, found)
		}
		for _, dir := range dapSearchDirs() {
			for _, ext := range []string{".exe", ".cmd"} {
				places = append(places, filepath.Join(dir, name+ext))
			}
		}
		for _, place := range places {
			if strings.Contains(strings.ToLower(place), `\windowsapps\`) {
				continue
			}
			if info, err := os.Stat(place); err == nil && !info.IsDir() {
				return place, append([]string(nil), canonical...), true
			}
		}
	}
	return "", nil, false
}

func opDAPStart(ctx context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	var args dapStartArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	root, err := aiRootFor(args.Root)
	if err != nil {
		return nil, err
	}
	if !dapLangs[args.Lang] || len(args.Candidates) > 8 {
		return nil, errors.New("bad debugger request")
	}
	cwd := root
	if args.Cwd != "" {
		if cwd, err = aiRootFor(args.Cwd); err != nil {
			return nil, err
		}
		if !strings.EqualFold(cwd, root) && !within(root, cwd) {
			return nil, errAIRoot
		}
	}
	key := aiLSPKey(root, args.Lang)
	stopAILSP(key)
	adapter, adapterArgs, ok := findDAPAdapter(args.Candidates)
	if !ok {
		return map[string]any{"missing": true}, nil
	}
	sum := sha256.Sum256([]byte(strings.ToLower(root)))
	scratch := filepath.Join(dataDir(), "dap", hex.EncodeToString(sum[:8]))
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return nil, err
	}
	var listener net.Listener
	for index, value := range adapterArgs {
		if !strings.Contains(value, "{addr}") {
			continue
		}
		if listener == nil {
			if listener, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
				return nil, err
			}
		}
		adapterArgs[index] = strings.ReplaceAll(value, "{addr}", listener.Addr().String())
	}
	command := exec.Command(adapter, adapterArgs...)
	command.Dir = cwd
	command.Env = append(os.Environ(), "SERVER_PANEL_AI=1")
	command.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	name := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(adapter), ".exe"), ".cmd")
	l := &aiLSP{server: name, command: command, changed: make(chan struct{}), alive: true, used: time.Now()}
	command.Stderr = writerFunc(l.keepError)
	if listener == nil {
		stdin, err := command.StdinPipe()
		if err != nil {
			return nil, err
		}
		stdout, err := command.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := command.Start(); err != nil {
			return nil, err
		}
		l.stdin = stdin
		go l.pump(stdout)
	} else {
		defer listener.Close()
		// What Delve prints is its own news (listening, errors): kept with stderr.
		command.Stdout = writerFunc(l.keepError)
		if err := command.Start(); err != nil {
			return nil, err
		}
	}
	joinLSPJob(command)
	exited := make(chan struct{})
	go func() {
		_ = command.Wait()
		l.mu.Lock()
		l.alive = false
		l.signal()
		l.mu.Unlock()
		close(exited)
	}()
	if listener != nil {
		conn, err := acceptDAP(ctx, listener, exited)
		if err != nil {
			l.stdin = nopWriteCloser{}
			l.end()
			l.mu.Lock()
			tail := strings.TrimSpace(string(l.errTail))
			l.mu.Unlock()
			if tail != "" {
				// The adapter's own words say why (the panel shows them).
				return map[string]any{"server": name, "scratch": scratch, "exited": true, "errTail": tail}, nil
			}
			return nil, err
		}
		l.stdin = conn
		go l.pump(conn)
	}
	aiLSPs.Lock()
	aiLSPs.items[key] = l
	aiLSPs.Unlock()
	watchAILSPs()
	return map[string]any{"server": name, "scratch": scratch}, nil
}

// acceptDAP waits for the adapter to dial back, while it still runs.
func acceptDAP(ctx context.Context, listener net.Listener, exited <-chan struct{}) (net.Conn, error) {
	type accepted struct {
		conn net.Conn
		err  error
	}
	got := make(chan accepted, 1)
	go func() {
		conn, err := listener.Accept()
		got <- accepted{conn, err}
	}()
	timer := time.NewTimer(aiDAPConnect)
	defer timer.Stop()
	select {
	case result := <-got:
		if result.err == nil && !loopbackConn(result.conn) {
			_ = result.conn.Close()
			return nil, errors.New("the debugger connection did not come from this computer")
		}
		return result.conn, result.err
	case <-exited:
		_ = listener.Close()
		return nil, errors.New("the debugger exited before it connected")
	case <-timer.C:
		_ = listener.Close()
		return nil, errors.New("the debugger did not connect")
	case <-ctx.Done():
		_ = listener.Close()
		return nil, ctx.Err()
	}
}

func loopbackConn(conn net.Conn) bool {
	address, ok := conn.RemoteAddr().(*net.TCPAddr)
	return ok && address.IP.IsLoopback()
}

type nopWriteCloser struct{}

func (nopWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (nopWriteCloser) Close() error                { return nil }

// dapWanted says whether a debug adapter message is one the panel waits
// for: the answer to one of its requests, one of its events, or a request
// of the adapter's own (the panel answers those).
func dapWanted(seqs map[int]bool, events map[string]bool) func([]byte) bool {
	return func(body []byte) bool {
		var message struct {
			Type       string `json:"type"`
			RequestSeq int    `json:"request_seq"`
			Event      string `json:"event"`
		}
		if json.Unmarshal(body, &message) != nil {
			return false
		}
		switch message.Type {
		case "response":
			return seqs[message.RequestSeq]
		case "event":
			return events[message.Event]
		case "request":
			return true
		}
		return false
	}
}

func opDAPExchange(ctx context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	var args dapExchangeArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	root, err := aiRootFor(args.Root)
	if err != nil {
		return nil, err
	}
	if !dapLangs[args.Lang] {
		return nil, errors.New("bad debugger request")
	}
	aiLSPs.Lock()
	l := aiLSPs.items[aiLSPKey(root, args.Lang)]
	aiLSPs.Unlock()
	if l == nil {
		return map[string]any{"missing": true}, nil
	}
	send, err := base64.StdEncoding.DecodeString(args.Data)
	if err != nil {
		return nil, err
	}
	if len(send) > 0 {
		if _, err := l.stdin.Write(send); err != nil {
			l.mu.Lock()
			l.alive = false
			l.mu.Unlock()
		}
	}
	seqs, events := map[int]bool{}, map[string]bool{}
	for _, seq := range args.Seqs {
		seqs[seq] = true
	}
	for _, event := range args.Events {
		events[event] = true
	}
	wanted := dapWanted(seqs, events)
	waiting := len(seqs) > 0 || len(events) > 0
	deadline := time.NewTimer(time.Duration(max(0, min(args.Timeout, aiLSPMaxRound))) * time.Second)
	defer deadline.Stop()
	for {
		l.mu.Lock()
		l.used = time.Now()
		end, found := walkFrames(l.out, l.scanned, wanted)
		l.scanned = end
		if found || !waiting || !l.alive {
			return l.take(), nil
		}
		changed := l.changed
		l.mu.Unlock()
		select {
		case <-changed:
		case <-deadline.C:
			l.mu.Lock()
			return l.take(), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
