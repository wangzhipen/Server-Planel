//go:build windows

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// The assistant's terminals on this computer (DA3): a shell in a pseudo
// console, opened in a folder the person granted to the assistant, that
// stays open between the assistant's steps. The panel types into it and
// reads what it printed (term.* below); the person sees it in the AI page's
// work panel and can type into it too. A terminal no one touched for 30
// minutes closes by itself unless it was opened with keep.

const (
	aiTermKeep     = 2 << 20 // output kept per terminal
	aiTermMax      = 12
	aiTermIdle     = 30 * time.Minute
	aiTermReadSize = 64 << 10
)

var (
	aiTermIDPattern = regexp.MustCompile(`^t[0-9a-f]{10}$`)
	// terminalControl: escape sequences, left out when looking for text.
	terminalControl = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-_]`)
	// cursorMove: ConPTY often moves the cursor to the next row instead of
	// writing a line break, so a move counts as one when looking for text.
	cursorMove = regexp.MustCompile(`\x1b\[[0-9;]*[Hf]`)
)

// trailingPad: the spaces ConPTY draws to the line's end, and the carriage return.
var trailingPad = regexp.MustCompile(` *\r*\n`)

// plainTerminal is output as text for finding what a read waits for.
func plainTerminal(raw []byte) string {
	text := cursorMove.ReplaceAllString(string(raw), "\n")
	text = terminalControl.ReplaceAllString(text, "")
	return strings.ReplaceAll(trailingPad.ReplaceAllString(text, "\n"), "\r", "")
}

type aiTerm struct {
	id, root, dir, name, shell, runID string
	keep                              bool
	created                           int64
	pty                               *conPTY
	pid                               uint32

	mu       sync.Mutex
	out      []byte
	base     int64 // bytes dropped from the front of out
	user     []byte
	userRead int
	aiRead   int64
	alive    bool
	exit     *int
	closed   string
	touched  time.Time
	changed  chan struct{}
}

var aiTerms = struct {
	sync.Mutex
	byID    map[string]*aiTerm
	watched bool
}{byID: map[string]*aiTerm{}}

func init() {
	clientOps["term.open"] = opTermOpen
	clientOps["term.write"] = opTermWrite
	clientOps["term.read"] = opTermRead
	clientOps["term.close"] = opTermClose
	clientOps["term.list"] = opTermList
}

func (t *aiTerm) size() int64 { return t.base + int64(len(t.out)) }

// signal wakes everyone waiting for output; under t.mu.
func (t *aiTerm) signal() {
	close(t.changed)
	t.changed = make(chan struct{})
}

func (t *aiTerm) pump() {
	buffer := make([]byte, 32<<10)
	for {
		n, err := t.pty.output.Read(buffer)
		if n > 0 {
			t.mu.Lock()
			t.out = append(t.out, buffer[:n]...)
			if extra := len(t.out) - aiTermKeep; extra > 0 {
				t.out = append([]byte{}, t.out[extra:]...)
				t.base += int64(extra)
			}
			t.signal()
			t.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (t *aiTerm) wait() {
	code := t.pty.Wait()
	t.mu.Lock()
	t.alive = false
	t.exit = &code
	t.signal()
	t.mu.Unlock()
	// The output has been read by now or soon will be; then the console goes.
	time.Sleep(500 * time.Millisecond)
	t.pty.Close()
}

// end stops the shell and everything it started.
func (t *aiTerm) end(reason string) {
	t.mu.Lock()
	alive := t.alive
	if t.closed == "" {
		t.closed = reason
	}
	t.mu.Unlock()
	if alive && t.pid != 0 {
		command := exec.Command("taskkill", "/T", "/F", "/PID", strconv.FormatUint(uint64(t.pid), 10))
		command.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		_ = command.Run()
	}
	t.pty.Close()
}

func watchAITerms() {
	aiTerms.Lock()
	if aiTerms.watched {
		aiTerms.Unlock()
		return
	}
	aiTerms.watched = true
	aiTerms.Unlock()
	go func() {
		for range time.Tick(time.Minute) {
			aiTerms.Lock()
			var idle []*aiTerm
			for id, t := range aiTerms.byID {
				t.mu.Lock()
				if t.alive && !t.keep && time.Since(t.touched) > aiTermIdle {
					idle = append(idle, t)
				}
				gone := !t.alive && time.Since(t.touched) > 24*time.Hour
				t.mu.Unlock()
				if gone {
					delete(aiTerms.byID, id)
				}
			}
			aiTerms.Unlock()
			for _, t := range idle {
				t.end("idle")
			}
		}
	}()
}

// aiTermShell is the command line for a shell kind and the environment it needs.
func aiTermShell(kind string) (string, []string, error) {
	switch kind {
	case "", "bash":
		bash := gitBash()
		if bash == "" {
			return "", nil, errors.New("Git for Windows (Git Bash) is not installed on this computer; open the terminal with shell=powershell or install Git")
		}
		return `"` + bash + `" --login -i`, []string{"CHERE_INVOKING=1", "MSYSTEM=MINGW64", "TERM=xterm-256color", "LANG=C.UTF-8"}, nil
	case "powershell", "cmd":
		line, err := localShellCommand(kind)
		return line, nil, err
	}
	return "", nil, errors.New("shell is bash, powershell or cmd")
}

type termArgs struct {
	Root    string `json:"root"`
	Dir     string `json:"dir"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Shell   string `json:"shell"`
	Keep    bool   `json:"keep"`
	RunID   string `json:"runId"`
	Cols    int    `json:"cols"`
	Rows    int    `json:"rows"`
	Data    string `json:"data"`
	User    bool   `json:"user"`
	Typed   string `json:"typed"`
	Offset  int64  `json:"offset"`
	Max     int    `json:"max"`
	Wait    string `json:"wait"`
	Quiet   int    `json:"quiet"`
	Timeout int    `json:"timeout"`
	Peek    bool   `json:"peek"`
}

func parseTermArgs(raw json.RawMessage) (termArgs, string, error) {
	var args termArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, "", err
	}
	root, err := aiRootFor(args.Root)
	if err != nil {
		return args, "", err
	}
	return args, root, nil
}

// termFor finds a terminal of this folder.
func termFor(args termArgs, root string) (*aiTerm, error) {
	if !aiTermIDPattern.MatchString(args.ID) {
		return nil, errors.New("bad terminal id")
	}
	aiTerms.Lock()
	t := aiTerms.byID[args.ID]
	aiTerms.Unlock()
	if t == nil || !strings.EqualFold(t.root, root) {
		return nil, nil
	}
	return t, nil
}

func opTermOpen(_ context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	args, root, err := parseTermArgs(raw)
	if err != nil {
		return nil, err
	}
	if !aiTermIDPattern.MatchString(args.ID) {
		return nil, errors.New("bad terminal id")
	}
	dir := root
	if args.Dir != "" {
		real, err := filepath.EvalSymlinks(filepath.Clean(args.Dir))
		if err != nil || !(strings.EqualFold(real, root) || withinFold(root, real)) {
			return nil, errors.New("the folder is outside the workspace")
		}
		dir = real
	}
	if args.Shell == "" {
		args.Shell = defaultAIShell()
	}
	line, env, err := aiTermShell(args.Shell)
	if err != nil {
		return nil, err
	}
	aiTerms.Lock()
	alive := 0
	for _, t := range aiTerms.byID {
		t.mu.Lock()
		if t.alive {
			alive++
		}
		t.mu.Unlock()
	}
	_, taken := aiTerms.byID[args.ID]
	aiTerms.Unlock()
	if taken {
		return nil, errors.New("that terminal id is in use")
	}
	if alive >= aiTermMax {
		return nil, errors.New("this computer already has 12 assistant terminals open; close some first")
	}
	env = append(env, "SERVER_PANEL_AI=1", "PAGER=cat", "GIT_PAGER=cat")
	cols, rows := args.Cols, args.Rows
	if cols <= 0 {
		cols = 160
	}
	if rows <= 0 {
		rows = 40
	}
	pty, err := startConPTYIn(line, dir, env, cols, rows)
	if err != nil {
		return nil, err
	}
	shell := args.Shell
	t := &aiTerm{id: args.ID, root: root, dir: dir, name: clipHead(args.Name, 40), shell: shell, runID: clipHead(args.RunID, 80), keep: args.Keep,
		created: time.Now().Unix(), pty: pty, alive: true, touched: time.Now(), changed: make(chan struct{})}
	t.pid, _ = windows.GetProcessId(pty.process)
	aiTerms.Lock()
	if _, exists := aiTerms.byID[t.id]; exists {
		aiTerms.Unlock()
		pty.Close()
		return nil, errors.New("that terminal id is in use")
	}
	aiTerms.byID[t.id] = t
	aiTerms.Unlock()
	go t.pump()
	go t.wait()
	watchAITerms()
	return t.info(), nil
}

type aiTermInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Dir     string `json:"dir,omitempty"`
	Shell   string `json:"shell,omitempty"`
	RunID   string `json:"runId,omitempty"`
	Keep    bool   `json:"keep,omitempty"`
	Alive   bool   `json:"alive"`
	Exit    *int   `json:"exit,omitempty"`
	Closed  string `json:"closed,omitempty"`
	Size    int64  `json:"size"`
	Created int64  `json:"created,omitempty"`
	Idle    int64  `json:"idle,omitempty"`
}

func (t *aiTerm) info() aiTermInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	rel, err := filepath.Rel(t.root, t.dir)
	if err != nil || rel == "." {
		rel = ""
	}
	return aiTermInfo{ID: t.id, Name: t.name, Dir: filepath.ToSlash(rel), Shell: t.shell, RunID: t.runID, Keep: t.keep, Alive: t.alive, Exit: t.exit, Closed: t.closed,
		Size: t.size(), Created: t.created, Idle: int64(time.Since(t.touched).Seconds())}
}

func opTermWrite(_ context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	args, root, err := parseTermArgs(raw)
	if err != nil {
		return nil, err
	}
	t, err := termFor(args, root)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, errors.New("this terminal does not exist (it may have closed when the client restarted)")
	}
	data, err := base64.StdEncoding.DecodeString(args.Data)
	if err != nil || len(data) > 16<<10 {
		return nil, errors.New("bad input")
	}
	t.mu.Lock()
	alive := t.alive
	t.touched = time.Now()
	if args.User {
		typed := data
		if args.Typed != "" {
			typed, _ = base64.StdEncoding.DecodeString(args.Typed)
		}
		t.user = append(t.user, typed...)
		if len(t.user) > 64<<10 {
			t.user = t.user[len(t.user)-(64<<10):]
			t.userRead = 0
		}
	}
	t.mu.Unlock()
	if !alive {
		return nil, errors.New("this terminal has ended (its shell exited)")
	}
	if _, err := t.pty.input.Write(data); err != nil {
		return nil, err
	}
	return map[string]any{"sent": len(data)}, nil
}

func opTermRead(ctx context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	args, root, err := parseTermArgs(raw)
	if err != nil {
		return nil, err
	}
	t, err := termFor(args, root)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return map[string]any{"missing": true}, nil
	}
	maxBytes := args.Max
	if maxBytes <= 0 || maxBytes > aiTermReadSize {
		maxBytes = aiTermReadSize
	}
	quiet := time.Duration(max(1, args.Quiet)) * time.Second
	limit := time.Duration(max(0, min(args.Timeout, 120))) * time.Second
	t.mu.Lock()
	start := args.Offset
	if start == -1 {
		start = t.aiRead
	}
	t.mu.Unlock()
	found, timedOut := false, false
	if limit > 0 {
		deadline := time.Now().Add(limit)
		lastChange := time.Now()
		for {
			t.mu.Lock()
			alive := t.alive
			changed := t.changed
			if args.Wait != "" && start >= 0 {
				from := max(start-t.base, 0)
				if from < int64(len(t.out)) && strings.Contains(plainTerminal(t.out[from:]), args.Wait) {
					found = true
				}
			}
			t.mu.Unlock()
			if found || !alive {
				break
			}
			now := time.Now()
			if args.Wait == "" && now.Sub(lastChange) >= quiet {
				break
			}
			if !now.Before(deadline) {
				timedOut = true
				break
			}
			step := time.Until(deadline)
			if args.Wait == "" {
				step = min(step, quiet-now.Sub(lastChange))
			}
			timer := time.NewTimer(step)
			select {
			case <-changed:
				lastChange = time.Now()
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			}
			timer.Stop()
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	size := t.size()
	if start < 0 {
		start = size - int64(maxBytes)
	}
	start = max(start, t.base)
	start = min(start, size)
	skipped := int64(0)
	if size-start > int64(maxBytes) {
		skipped = size - int64(maxBytes) - start
		start = size - int64(maxBytes)
	}
	out := map[string]any{"from": start, "size": size, "alive": t.alive, "data": base64.StdEncoding.EncodeToString(t.out[start-t.base:]),
		"idle": int64(time.Since(t.touched).Seconds())}
	if skipped > 0 {
		out["skipped"] = skipped
	}
	if t.exit != nil {
		out["exit"] = *t.exit
	}
	if t.closed != "" {
		out["closed"] = t.closed
	}
	if found {
		out["found"] = true
	}
	if timedOut {
		out["timedOut"] = true
	}
	if !args.Peek {
		t.touched = time.Now()
	}
	if args.Offset == -1 {
		t.aiRead = size
		if t.userRead < len(t.user) {
			typed := t.user[t.userRead:]
			if len(typed) > 4096 {
				typed = typed[len(typed)-4096:]
			}
			out["user"] = base64.StdEncoding.EncodeToString(typed)
			t.userRead = len(t.user)
		}
	}
	return out, nil
}

func opTermClose(_ context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	args, root, err := parseTermArgs(raw)
	if err != nil {
		return nil, err
	}
	t, err := termFor(args, root)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, errors.New("this terminal does not exist")
	}
	t.end("closed")
	return map[string]any{"closed": true}, nil
}

func opTermList(_ context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	_, root, err := parseTermArgs(raw)
	if err != nil {
		return nil, err
	}
	aiTerms.Lock()
	var mine []*aiTerm
	for _, t := range aiTerms.byID {
		if strings.EqualFold(t.root, root) {
			mine = append(mine, t)
		}
	}
	aiTerms.Unlock()
	list := make([]aiTermInfo, 0, len(mine))
	for _, t := range mine {
		list = append(list, t.info())
	}
	return map[string]any{"terminals": list}, nil
}
