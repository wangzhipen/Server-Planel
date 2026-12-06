package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Language servers for workspaces on this computer (DA8,
// docs/ai-desktop-agent-design-2026-11.md §十). The panel speaks the
// protocol; the client only runs the server in the granted folder, with
// pipes, carries the bytes, and says when the answer the panel waits for
// has come. Only servers already installed are used: the project's
// node_modules\.bin, PATH and the usual per-user folders. A server no one
// used for 10 minutes is stopped; all of them end with the client (a job
// object that kills on close).

const (
	aiLSPIdle      = 10 * time.Minute
	aiLSPKeep      = 32 << 20
	aiLSPMaxRound  = 25
	aiLSPErrorTail = 4 << 10
)

var errAILSPOutput = errors.New("the language server sent more than the panel read; it was stopped")

type aiLSP struct {
	mu      sync.Mutex
	server  string
	command *exec.Cmd
	stdin   io.WriteCloser
	out     []byte
	scanned int
	changed chan struct{}
	alive   bool
	errTail []byte
	used    time.Time
}

var aiLSPs = struct {
	sync.Mutex
	items   map[string]*aiLSP
	watched bool
	job     windows.Handle
}{items: map[string]*aiLSP{}}

type lspCandidateArg struct {
	Name string   `json:"name"`
	Args []string `json:"args"`
}

type lspStartArgs struct {
	Root       string            `json:"root"`
	Lang       string            `json:"lang"`
	Candidates []lspCandidateArg `json:"candidates"`
}

type lspExchangeArgs struct {
	Root    string   `json:"root"`
	Lang    string   `json:"lang"`
	Data    string   `json:"data"`
	IDs     []int    `json:"ids"`
	Methods []string `json:"methods"`
	Timeout int      `json:"timeout"`
}

func init() {
	clientOps["lsp.start"] = opLSPStart
	clientOps["lsp.exchange"] = opLSPExchange
	clientOps["lsp.stop"] = opLSPStop
}

func aiLSPKey(root, lang string) string { return strings.ToLower(root) + "|" + lang }

// allowedLSPServers is the strict allowlist of language server binaries and
// canonical arguments that the desktop client may launch on behalf of a panel.
var allowedLSPServers = map[string][]string{
	"gopls":                      nil,
	"typescript-language-server": {"--stdio"},
	"basedpyright-langserver":    {"--stdio"},
	"pyright-langserver":         {"--stdio"},
	"pylsp":                      nil,
	"rust-analyzer":              nil,
	"clangd":                     nil,
	"jdtls":                      {"-data", "{data}"},
}

func validLSPLang(lang string) bool {
	if len(lang) == 0 || len(lang) > 20 {
		return false
	}
	for _, r := range lang {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// findLSPServer is the first allowlisted candidate installed for root.
func findLSPServer(root string, candidates []lspCandidateArg) (string, []string, bool) {
	home, _ := os.UserHomeDir()
	for _, candidate := range candidates {
		name := strings.TrimSpace(candidate.Name)
		canonicalArgs, allowed := allowedLSPServers[name]
		if !allowed {
			continue
		}
		argsCopy := append([]string(nil), canonicalArgs...)
		places := []string{}
		for _, ext := range []string{".cmd", ".exe", ""} {
			places = append(places, filepath.Join(root, "node_modules", ".bin", name+ext))
		}
		if found, err := exec.LookPath(name); err == nil {
			places = append(places, found)
		}
		for _, dir := range []string{filepath.Join(home, "go", "bin"), filepath.Join(home, ".cargo", "bin"), filepath.Join(os.Getenv("APPDATA"), "npm"), filepath.Join(home, "AppData", "Roaming", "Python", "Scripts"), filepath.Join(home, ".local", "bin")} {
			for _, ext := range []string{".exe", ".cmd"} {
				places = append(places, filepath.Join(dir, name+ext))
			}
		}
		for _, place := range places {
			if info, err := os.Stat(place); err == nil && !info.IsDir() {
				return place, argsCopy, true
			}
		}
	}
	return "", nil, false
}

// lspJob is the job every server joins: the client closing ends them.
func lspJob() windows.Handle {
	aiLSPs.Lock()
	defer aiLSPs.Unlock()
	if aiLSPs.job != 0 {
		return aiLSPs.job
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, _ = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	aiLSPs.job = job
	return job
}

// joinLSPJob puts a started server in the job, so the client closing ends it.
func joinLSPJob(command *exec.Cmd) {
	if job := lspJob(); job != 0 {
		if process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(command.Process.Pid)); err == nil {
			_ = windows.AssignProcessToJobObject(job, process)
			_ = windows.CloseHandle(process)
		}
	}
}

func opLSPStart(_ context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	var args lspStartArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	root, err := aiRootFor(args.Root)
	if err != nil {
		return nil, err
	}
	if !validLSPLang(args.Lang) || len(args.Candidates) > 8 {
		return nil, errors.New("bad language server request")
	}
	key := aiLSPKey(root, args.Lang)
	stopAILSP(key)
	server, serverArgs, ok := findLSPServer(root, args.Candidates)
	if !ok {
		return map[string]any{"missing": true}, nil
	}
	sum := sha256.Sum256([]byte(strings.ToLower(root)))
	for index, value := range serverArgs {
		if value == "{data}" {
			serverArgs[index] = filepath.Join(dataDir(), "lsp", hex.EncodeToString(sum[:8]), args.Lang)
			_ = os.MkdirAll(serverArgs[index], 0o700)
		}
	}
	command := exec.Command(server, serverArgs...)
	command.Dir = root
	command.Env = append(os.Environ(), "SERVER_PANEL_AI=1")
	command.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	l := &aiLSP{server: filepath.Base(server), command: command, stdin: stdin, changed: make(chan struct{}), alive: true, used: time.Now()}
	command.Stderr = writerFunc(l.keepError)
	if err := command.Start(); err != nil {
		return nil, err
	}
	joinLSPJob(command)
	aiLSPs.Lock()
	aiLSPs.items[key] = l
	aiLSPs.Unlock()
	go l.pump(stdout)
	go func() {
		_ = command.Wait()
		l.mu.Lock()
		l.alive = false
		l.signal()
		l.mu.Unlock()
	}()
	watchAILSPs()
	return map[string]any{"server": strings.TrimSuffix(strings.TrimSuffix(l.server, ".exe"), ".cmd")}, nil
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func (l *aiLSP) keepError(p []byte) (int, error) {
	l.mu.Lock()
	l.errTail = append(l.errTail, p...)
	if extra := len(l.errTail) - aiLSPErrorTail; extra > 0 {
		l.errTail = append([]byte{}, l.errTail[extra:]...)
	}
	l.mu.Unlock()
	return len(p), nil
}

// signal wakes the exchange waiting for output; under l.mu.
func (l *aiLSP) signal() {
	close(l.changed)
	l.changed = make(chan struct{})
}

func (l *aiLSP) pump(stdout io.Reader) {
	buffer := make([]byte, 64<<10)
	for {
		n, err := stdout.Read(buffer)
		if n > 0 {
			l.mu.Lock()
			l.out = append(l.out, buffer[:n]...)
			overflow := len(l.out) > aiLSPKeep
			l.signal()
			l.mu.Unlock()
			if overflow {
				l.keepError([]byte(errAILSPOutput.Error()))
				l.end()
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// lspFrames walks the whole messages in data from offset: where they end,
// and whether one is what the panel waits for.
func lspFrames(data []byte, from int, ids map[string]bool, methods map[string]bool) (int, bool) {
	return walkFrames(data, from, func(body []byte) bool {
		var message struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(body, &message) != nil {
			return false
		}
		if message.Method == "" && len(message.ID) > 0 && ids[strings.Trim(string(message.ID), `"`)] {
			return true
		}
		return message.Method != "" && methods[message.Method]
	})
}

// walkFrames walks the Content-Length framed messages in data from offset
// (the language server and the debug adapter protocols frame alike): where
// the whole ones end, and whether wanted said yes to one.
func walkFrames(data []byte, from int, wanted func(body []byte) bool) (int, bool) {
	at, found := from, false
	for {
		rest := data[at:]
		head := bytes.Index(rest, []byte("\r\n\r\n"))
		if head < 0 {
			return at, found
		}
		length := -1
		for _, line := range strings.Split(string(rest[:head]), "\r\n") {
			name, value, ok := strings.Cut(line, ":")
			if ok && strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
				length, _ = strconv.Atoi(strings.TrimSpace(value))
			}
		}
		if length < 0 {
			next := bytes.IndexByte(rest, '\n')
			if next < 0 {
				return at, found
			}
			at += next + 1
			continue
		}
		if len(rest) < head+4+length {
			return at, found
		}
		if wanted != nil && wanted(rest[head+4:head+4+length]) {
			found = true
		}
		at += head + 4 + length
	}
}

func opLSPExchange(ctx context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	var args lspExchangeArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	root, err := aiRootFor(args.Root)
	if err != nil {
		return nil, err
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
	ids, methods := map[string]bool{}, map[string]bool{}
	for _, id := range args.IDs {
		ids[strconv.Itoa(id)] = true
	}
	for _, method := range args.Methods {
		methods[method] = true
	}
	waiting := len(ids) > 0 || len(methods) > 0
	deadline := time.NewTimer(time.Duration(max(0, min(args.Timeout, aiLSPMaxRound))) * time.Second)
	defer deadline.Stop()
	for {
		l.mu.Lock()
		l.used = time.Now()
		end, found := lspFrames(l.out, l.scanned, ids, methods)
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

// take hands the panel the whole messages read so far; under l.mu, which
// it releases.
func (l *aiLSP) take() map[string]any {
	end, _ := lspFrames(l.out, l.scanned, nil, nil)
	data := l.out[:end]
	l.out = append([]byte{}, l.out[end:]...)
	l.scanned = 0
	answer := map[string]any{"data": base64.StdEncoding.EncodeToString(data), "alive": l.alive}
	if !l.alive {
		answer["errTail"] = string(l.errTail)
	}
	l.mu.Unlock()
	return answer
}

func opLSPStop(_ context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	var args lspStartArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	root, err := aiRootFor(args.Root)
	if err != nil {
		return nil, err
	}
	stopAILSP(aiLSPKey(root, args.Lang))
	return map[string]any{"stopped": true}, nil
}

func stopAILSP(key string) {
	aiLSPs.Lock()
	l := aiLSPs.items[key]
	delete(aiLSPs.items, key)
	aiLSPs.Unlock()
	if l != nil {
		l.end()
	}
}

// end stops the server and everything it started.
func (l *aiLSP) end() {
	l.mu.Lock()
	alive := l.alive
	l.mu.Unlock()
	_ = l.stdin.Close()
	if alive && l.command.Process != nil {
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(l.command.Process.Pid))
		kill.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		_ = kill.Run()
		_ = l.command.Process.Kill()
	}
}

func watchAILSPs() {
	aiLSPs.Lock()
	if aiLSPs.watched {
		aiLSPs.Unlock()
		return
	}
	aiLSPs.watched = true
	aiLSPs.Unlock()
	go func() {
		for range time.Tick(time.Minute) {
			idle := []string{}
			aiLSPs.Lock()
			for key, l := range aiLSPs.items {
				l.mu.Lock()
				if !l.alive || time.Since(l.used) > aiLSPIdle {
					idle = append(idle, key)
				}
				l.mu.Unlock()
			}
			aiLSPs.Unlock()
			for _, key := range idle {
				stopAILSP(key)
			}
		}
	}()
}
