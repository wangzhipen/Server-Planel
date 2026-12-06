package aitools

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Debugging in the code editor: Go with Delve (dlv dap) and Python with
// debugpy, through the Debug Adapter Protocol. The adapter runs on the host
// as the folder's owner, the way the language servers run (lsp.go: fed from
// a file, answering into one, a watchdog ending it after 10 idle minutes);
// dlv listens on a socket that the run script bridges. The panel keeps one
// debug session per workspace and speaks the protocol; the editor polls it
// for what the program printed and where it stopped. Only adapters already
// installed are used; without one the person gets the install command.

// EditorDebugInput is one debugger request from the editor.
type EditorDebugInput struct {
	Op          string
	Language    string
	Program     string
	Args        []string
	Cwd         string
	Breakpoints map[string][]int
	Path        string
	Lines       []int
	ThreadID    int
	FrameID     int
	Ref         int
	Expression  string
	Wait        int
}

const (
	dapStartTimeout = 150 * time.Second
	dapCallTimeout  = 30 * time.Second
	dapPollMax      = 15
	dapOutputMax    = 256 << 10
	dapFramesMax    = 60
	dapVarsMax      = 300
	dapValueMax     = 2000
	dapBreakFiles   = 200
	dapBreakLines   = 500
)

var dapSpecs = map[string]lspSpec{
	"go":     {Lang: "debug-go", Candidates: []lspCandidate{{Name: "dlv", Args: []string{"dap", "--listen=unix:{sock}"}, Bridge: true}}, Install: "go install github.com/go-delve/delve/cmd/dlv@latest"},
	"python": {Lang: "debug-python", Candidates: []lspCandidate{{Name: "debugpy-adapter"}, {Name: "python3", Args: []string{"-m", "debugpy.adapter"}}}, Install: "pip install debugpy"},
}

var (
	errDebugOp            = errors.New("不认识的调试操作")
	errDebugLanguage      = errors.New("调试目前支持 Go 和 Python")
	errDebugClientOld     = errors.New("这台电脑上的 Server Panel 客户端版本太旧，更新客户端后就能在本机调试")
	errDebugNone          = errors.New("现在没有在调试")
	errDebugNotPaused     = errors.New("程序在运行，先暂停或等它停在断点上")
	errDebugProgram       = errors.New("要选一个要调试的文件或文件夹")
	errDebugTooMany       = errors.New("断点太多了")
	errDebugAdapterExited = errors.New("调试器还没连上就退出了")
	errDebugNoDebugpy     = errors.New("这台机器上的 Python 没有装 debugpy：运行 pip install debugpy 后再试")
)

// dapMessage is one Debug Adapter Protocol message.
type dapMessage struct {
	Seq        int             `json:"seq"`
	Type       string          `json:"type"`
	Command    string          `json:"command,omitempty"`
	RequestSeq int             `json:"request_seq,omitempty"`
	Success    bool            `json:"success,omitempty"`
	Message    string          `json:"message,omitempty"`
	Event      string          `json:"event,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
	Arguments  json.RawMessage `json:"arguments,omitempty"`
}

// dapParse takes the whole messages off the front of buffer (the framing is
// the language servers'), leaving the start of one still on its way.
func dapParse(buffer []byte) ([]dapMessage, []byte) {
	messages := []dapMessage{}
	for {
		head := bytes.Index(buffer, []byte("\r\n\r\n"))
		if head < 0 {
			return messages, buffer
		}
		length := -1
		for _, line := range strings.Split(string(buffer[:head]), "\r\n") {
			name, value, ok := strings.Cut(line, ":")
			if ok && strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
				length, _ = strconv.Atoi(strings.TrimSpace(value))
			}
		}
		if length < 0 {
			next := bytes.IndexByte(buffer, '\n')
			if next < 0 {
				return messages, buffer
			}
			buffer = buffer[next+1:]
			continue
		}
		start := head + 4
		if len(buffer) < start+length {
			return messages, buffer
		}
		var message dapMessage
		if json.Unmarshal(buffer[start:start+length], &message) == nil {
			messages = append(messages, message)
		}
		buffer = buffer[start+length:]
	}
}

// dapWaitPattern is the grep -E pattern that ends a round: the answer to
// one of seqs, or one of the events.
func dapWaitPattern(seqs []int, events []string) string {
	parts := []string{}
	if len(seqs) > 0 {
		numbers := make([]string, len(seqs))
		for index, seq := range seqs {
			numbers[index] = strconv.Itoa(seq)
		}
		parts = append(parts, `"request_seq": ?(`+strings.Join(numbers, "|")+`)[,} ]`)
	}
	if len(events) > 0 {
		parts = append(parts, `"event": ?"(`+strings.Join(events, "|")+`)"`)
	}
	// Requests the adapter waits on the panel for end a round too.
	parts = append(parts, `"type": ?"request"`)
	return strings.Join(parts, "|")
}

// DebugFrame is one frame of the stopped thread's stack.
type DebugFrame struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line"`
	Column   int    `json:"column,omitempty"`
	External bool   `json:"external,omitempty"`
}

// DebugVariable is one variable, with a ref to expand it when it has parts.
type DebugVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Type  string `json:"type,omitempty"`
	Ref   int    `json:"ref,omitempty"`
}

type dapStop struct {
	Reason      string       `json:"reason"`
	Description string       `json:"description,omitempty"`
	Text        string       `json:"text,omitempty"`
	ThreadID    int          `json:"threadId"`
	Frames      []DebugFrame `json:"frames"`
}

type dapSession struct {
	mu          sync.Mutex
	key         string
	lang        string
	adapter     string
	root        string
	transport   lspTransport
	seq         int
	pending     []byte
	outbox      []byte
	state       string // starting, running, stopped, ended
	stop        *dapStop
	output      strings.Builder
	dropped     bool
	exitCode    *int
	initialized bool
	used        time.Time
	dead        bool
	breakpoints map[string][]int
	answers     map[int]dapMessage
	// onClient: the adapter runs on the person's computer, which names
	// files the Windows way (D:\code\shop\main.go); the session keeps
	// the workspace's own (/d/code/shop/main.go).
	onClient bool
}

// adapterPath is a workspace path as the adapter names it.
func (s *dapSession) adapterPath(abs string) string {
	if s.onClient {
		return windowsFromBash(abs)
	}
	return abs
}

var dapSessions = struct {
	sync.Mutex
	items map[string]*dapSession
}{items: map[string]*dapSession{}}

func dapKey(w workspaceCall) string { return w.ws.ID + "/debug" }

// IDEDebug runs one debugger request for the person.
func (d *Deps) IDEDebug(ctx context.Context, userID, role, workspaceID string, in EditorDebugInput) (any, error) {
	ctx = ideContext(ctx)
	known := map[string]bool{"start": true, "poll": true, "continue": true, "next": true, "stepIn": true, "stepOut": true, "pause": true, "stack": true, "scopes": true, "variables": true, "evaluate": true, "breakpoints": true, "stop": true}
	if !known[in.Op] {
		return nil, UserFacingError{errDebugOp}
	}
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, in.Op == "start")
	if err != nil {
		return forPerson(nil, err)
	}
	if in.Op == "start" {
		return d.debugStart(ctx, w, in)
	}
	dapSessions.Lock()
	s := dapSessions.items[dapKey(w)]
	dapSessions.Unlock()
	if s == nil {
		if in.Op == "breakpoints" || in.Op == "stop" || in.Op == "poll" {
			return map[string]any{"state": "none"}, nil
		}
		return nil, UserFacingError{errDebugNone}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.used = time.Now()
	switch in.Op {
	case "poll":
		return d.debugPoll(ctx, w, s, in.Wait)
	case "continue", "next", "stepIn", "stepOut":
		return d.debugStep(ctx, w, s, in.Op)
	case "pause":
		if s.state != "running" {
			return s.snapshot(), nil
		}
		thread := 1
		if body, err := s.request(ctx, d, w, "threads", map[string]any{}, dapCallTimeout); err == nil {
			var list struct {
				Threads []struct {
					ID int `json:"id"`
				} `json:"threads"`
			}
			if json.Unmarshal(body, &list) == nil && len(list.Threads) > 0 {
				thread = list.Threads[0].ID
			}
		}
		if _, err := s.request(ctx, d, w, "pause", map[string]any{"threadId": thread}, dapCallTimeout); err != nil {
			return nil, UserFacingError{err}
		}
		return d.debugPoll(ctx, w, s, 3)
	case "stack":
		if s.state != "stopped" {
			return nil, UserFacingError{errDebugNotPaused}
		}
		frames, err := s.frames(ctx, d, w, in.ThreadID)
		if err != nil {
			return nil, UserFacingError{err}
		}
		return map[string]any{"frames": frames}, nil
	case "scopes":
		return d.debugScopes(ctx, w, s, in.FrameID)
	case "variables":
		if s.state != "stopped" {
			return nil, UserFacingError{errDebugNotPaused}
		}
		vars, err := s.variables(ctx, d, w, in.Ref)
		if err != nil {
			return nil, UserFacingError{err}
		}
		return map[string]any{"variables": vars}, nil
	case "evaluate":
		return d.debugEvaluate(ctx, w, s, in)
	case "breakpoints":
		abs, lines, err := debugBreakpointFile(w.ws.Root, in.Path, in.Lines)
		if err != nil {
			return nil, err
		}
		s.breakpoints[abs] = lines
		verified, err := s.setBreakpoints(ctx, d, w, abs, lines)
		if err != nil {
			return nil, UserFacingError{err}
		}
		return map[string]any{"path": relPath(w.ws.Root, abs), "lines": verified}, nil
	default: // stop
		d.stopDebug(ctx, w, s)
		return map[string]any{"state": "ended"}, nil
	}
}

// debugBreakpointFile checks a file's breakpoints: in the workspace, lines
// sorted and counted.
func debugBreakpointFile(root, file string, lines []int) (string, []int, error) {
	abs, err := workspacePath(root, file)
	if err != nil || abs == root {
		return "", nil, UserFacingError{errWorkspacePath}
	}
	if len(lines) > dapBreakLines {
		return "", nil, UserFacingError{errDebugTooMany}
	}
	seen := map[int]bool{}
	out := []int{}
	for _, line := range lines {
		if line > 0 && !seen[line] {
			seen[line] = true
			out = append(out, line)
		}
	}
	sort.Ints(out)
	return abs, out, nil
}

func (d *Deps) debugStart(ctx context.Context, w workspaceCall, in EditorDebugInput) (any, error) {
	spec, ok := dapSpecs[in.Language]
	if !ok {
		return nil, UserFacingError{errDebugLanguage}
	}
	if strings.TrimSpace(in.Program) == "" {
		return nil, UserFacingError{errDebugProgram}
	}
	program, err := workspacePath(w.ws.Root, in.Program)
	if err != nil {
		return nil, UserFacingError{errWorkspacePath}
	}
	cwd := w.ws.Root
	if in.Language == "go" {
		// Delve builds in the folder it runs in: the package's own (with
		// its go.mod above it), not the workspace's.
		cwd = program
		if strings.HasSuffix(program, ".go") {
			cwd = path.Dir(program)
		}
	}
	if strings.TrimSpace(in.Cwd) != "" {
		if cwd, err = workspacePath(w.ws.Root, in.Cwd); err != nil {
			return nil, UserFacingError{errWorkspacePath}
		}
	}
	if len(in.Breakpoints) > dapBreakFiles {
		return nil, UserFacingError{errDebugTooMany}
	}
	breakpoints := map[string][]int{}
	for file, lines := range in.Breakpoints {
		abs, clean, err := debugBreakpointFile(w.ws.Root, file, lines)
		if err != nil {
			return nil, err
		}
		if len(clean) > 0 {
			breakpoints[abs] = clean
		}
	}
	args := []string{}
	for _, arg := range in.Args {
		if len(args) < 100 && len(arg) <= 4096 {
			args = append(args, arg)
		}
	}

	key := dapKey(w)
	dapSessions.Lock()
	old := dapSessions.items[key]
	delete(dapSessions.items, key)
	dapSessions.Unlock()
	if old != nil {
		old.mu.Lock()
		d.stopDebug(ctx, w, old)
		old.mu.Unlock()
	}

	var transport lspTransport
	host := &hostLSP{lang: spec.Lang}
	client := &clientDAP{lang: spec.Lang, cwd: windowsFromBash(cwd)}
	if w.onClient() {
		transport = client
	} else {
		if in.Language == "go" {
			host.cwd = cwd
		}
		transport = host
	}
	adapter, err := transport.start(ctx, d, w, spec)
	if err != nil {
		var missing lspMissing
		if errors.As(err, &missing) {
			return map[string]any{"state": "missing", "language": in.Language, "install": spec.Install}, nil
		}
		return forPerson(nil, err)
	}
	s := &dapSession{key: key, lang: in.Language, adapter: adapter, root: w.ws.Root, transport: transport, seq: 1, state: "starting", used: time.Now(), breakpoints: breakpoints, answers: map[int]dapMessage{}, onClient: w.onClient()}
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := func(err error) (any, error) {
		if errors.Is(err, errDebugNoDebugpy) {
			d.stopDebug(context.WithoutCancel(ctx), w, s)
			return map[string]any{"state": "missing", "language": in.Language, "install": spec.Install}, nil
		}
		// A build error is in what the adapter printed.
		if printed := strings.TrimSpace(maskSecrets(s.output.String())); printed != "" {
			err = fmt.Errorf("%w\n%s", err, lastBytes(printed, 3000))
		}
		d.stopDebug(context.WithoutCancel(ctx), w, s)
		if errors.Is(err, errDebugNoDebugpy) {
			return map[string]any{"state": "missing", "language": in.Language, "install": spec.Install}, nil
		}
		return nil, UserFacingError{err}
	}
	if _, err := s.request(ctx, d, w, "initialize", map[string]any{
		"clientID": "server-panel", "clientName": "Server Panel", "adapterID": in.Language,
		"linesStartAt1": true, "columnsStartAt1": true, "pathFormat": "path",
		"supportsVariableType": true, "supportsRunInTerminalRequest": false, "locale": "zh-CN",
	}, dapCallTimeout); err != nil {
		return fail(err)
	}
	launch := map[string]any{"name": "Server Panel", "request": "launch", "program": s.adapterPath(program), "args": args, "cwd": s.adapterPath(cwd), "stopOnEntry": false}
	if in.Language == "go" {
		launch["type"] = "go"
		launch["mode"] = "debug"
		if s.onClient {
			// The client's own folder, so the build stays out of the project.
			launch["output"] = client.scratch + `\__debug_bin.exe`
		} else {
			launch["output"] = host.dir(w) + "/__debug_bin"
		}
		launch["outputMode"] = "remote"
	} else {
		launch["type"] = "python"
		launch["console"] = "internalConsole"
		launch["redirectOutput"] = true
		launch["justMyCode"] = true
	}
	launchSeq := s.send("launch", launch)
	deadline := time.Now().Add(dapStartTimeout)
	// Building the program (Go) comes before the adapter says it is ready.
	for !s.initialized {
		if answer, ok := s.answers[launchSeq]; ok && !answer.Success {
			return fail(dapFailure("launch", answer))
		}
		if time.Now().After(deadline) {
			return fail(errors.New("调试器启动超时了"))
		}
		if err := s.round(ctx, d, w, []int{launchSeq}, []string{"initialized", "terminated"}, time.Until(deadline)); err != nil {
			return fail(err)
		}
		if s.state == "ended" && !s.initialized {
			return fail(errors.New("程序还没开始就结束了"))
		}
	}
	files := make([]string, 0, len(s.breakpoints))
	for file := range s.breakpoints {
		files = append(files, file)
	}
	sort.Strings(files)
	verified := map[string][]int{}
	for _, file := range files {
		lines, err := s.setBreakpoints(ctx, d, w, file, s.breakpoints[file])
		if err != nil {
			return fail(err)
		}
		verified[relPath(w.ws.Root, file)] = lines
	}
	if _, err := s.request(ctx, d, w, "configurationDone", map[string]any{}, dapCallTimeout); err != nil {
		return fail(err)
	}
	// debugpy answers launch only after the configuration is done.
	for time.Now().Before(deadline) {
		if answer, ok := s.answers[launchSeq]; ok {
			if !answer.Success {
				return fail(dapFailure("launch", answer))
			}
			break
		}
		if err := s.round(ctx, d, w, []int{launchSeq}, nil, min(time.Until(deadline), 20*time.Second)); err != nil {
			return fail(err)
		}
	}
	if s.state == "starting" {
		s.state = "running"
	}
	dapSessions.Lock()
	dapSessions.items[key] = s
	dapSessions.Unlock()
	if _, err := d.debugPoll(ctx, w, s, 1); err != nil {
		return nil, err
	}
	out := s.snapshot()
	out["adapter"] = adapter
	out["breakpoints"] = verified
	return out, nil
}

// send queues a request; it goes out with the next round.
func (s *dapSession) send(command string, arguments any) int {
	seq := s.seq
	s.seq++
	s.outbox = append(s.outbox, lspFrame(map[string]any{"seq": seq, "type": "request", "command": command, "arguments": arguments})...)
	return seq
}

// round sends the outbox and reads what came back.
func (s *dapSession) round(ctx context.Context, d *Deps, w workspaceCall, seqs []int, events []string, timeout time.Duration) error {
	send := s.outbox
	s.outbox = nil
	data, alive, tail, err := s.transport.exchange(ctx, d, w, lspExchange{Send: send, Pattern: dapWaitPattern(seqs, events), Seqs: seqs, Events: events, Timeout: timeout})
	if err != nil {
		return err
	}
	s.take(data)
	if !alive {
		s.dead = true
		if s.state != "ended" {
			s.state = "ended"
		}
		if tail = strings.TrimSpace(maskSecrets(tail)); tail != "" && !s.initialized {
			if strings.Contains(strings.ReplaceAll(tail, "'", ""), "No module named debugpy") {
				return errDebugNoDebugpy
			}
			return fmt.Errorf("调试器 %s 退出了：%s", s.adapter, truncate(tail, 600))
		}
	}
	return nil
}

// request sends one request and waits for its answer.
func (s *dapSession) request(ctx context.Context, d *Deps, w workspaceCall, command string, arguments any, timeout time.Duration) (json.RawMessage, error) {
	seq := s.send(command, arguments)
	deadline := time.Now().Add(timeout)
	for {
		if err := s.round(ctx, d, w, []int{seq}, nil, time.Until(deadline)); err != nil {
			return nil, err
		}
		if answer, ok := s.answers[seq]; ok {
			delete(s.answers, seq)
			if !answer.Success {
				return nil, dapFailure(command, answer)
			}
			return answer.Body, nil
		}
		if s.dead {
			return nil, errors.New("调试已经结束了")
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return nil, errors.New("调试器没有回应")
		}
	}
}

// dapFailure is an adapter's refusal in its own words.
func dapFailure(command string, answer dapMessage) error {
	var body struct {
		Error struct {
			Format string `json:"format"`
		} `json:"error"`
	}
	_ = json.Unmarshal(answer.Body, &body)
	text := strings.TrimSpace(body.Error.Format)
	if text == "" {
		text = strings.TrimSpace(answer.Message)
	}
	if text == "" {
		text = command
	}
	return fmt.Errorf("调试器拒绝了：%s", truncate(maskSecrets(text), 600))
}

// take reads what the adapter sent: answers, events, and its requests.
func (s *dapSession) take(data []byte) {
	messages, rest := dapParse(append(s.pending, data...))
	s.pending = append([]byte(nil), rest...)
	for _, message := range messages {
		switch message.Type {
		case "response":
			if s.answers == nil {
				s.answers = map[int]dapMessage{}
			}
			if len(s.answers) > 200 {
				clear(s.answers)
			}
			s.answers[message.RequestSeq] = message
		case "request":
			// runInTerminal and startDebugging are not offered: say no.
			s.outbox = append(s.outbox, lspFrame(map[string]any{"seq": s.seq, "type": "response", "request_seq": message.Seq, "command": message.Command, "success": false, "message": "not supported"})...)
			s.seq++
		case "event":
			s.event(message)
		}
	}
}

func (s *dapSession) event(message dapMessage) {
	switch message.Event {
	case "initialized":
		s.initialized = true
	case "output":
		var body struct {
			Category string `json:"category"`
			Output   string `json:"output"`
		}
		_ = json.Unmarshal(message.Body, &body)
		if body.Category == "telemetry" || body.Output == "" {
			return
		}
		if s.output.Len()+len(body.Output) > dapOutputMax {
			s.dropped = true
			return
		}
		s.output.WriteString(body.Output)
	case "stopped":
		var body struct {
			Reason      string `json:"reason"`
			Description string `json:"description"`
			Text        string `json:"text"`
			ThreadID    int    `json:"threadId"`
		}
		_ = json.Unmarshal(message.Body, &body)
		s.state = "stopped"
		s.stop = &dapStop{Reason: body.Reason, Description: body.Description, Text: truncate(body.Text, dapValueMax), ThreadID: body.ThreadID}
	case "continued":
		s.state = "running"
		s.stop = nil
	case "exited":
		var body struct {
			ExitCode int `json:"exitCode"`
		}
		if json.Unmarshal(message.Body, &body) == nil {
			code := body.ExitCode
			s.exitCode = &code
		}
	case "terminated":
		s.state = "ended"
		s.stop = nil
	}
}

func (s *dapSession) threadID() int {
	if s.stop != nil && s.stop.ThreadID > 0 {
		return s.stop.ThreadID
	}
	return 1
}

// snapshot is what the editor shows; it takes the output collected since
// the last one.
func (s *dapSession) snapshot() map[string]any {
	out := map[string]any{"state": s.state, "language": s.lang}
	if s.stop != nil {
		out["stopped"] = s.stop
	}
	if s.output.Len() > 0 {
		text := s.output.String()
		if !utf8.ValidString(text) {
			text = strings.ToValidUTF8(text, "�")
		}
		out["output"] = maskSecrets(text)
		s.output.Reset()
	}
	if s.dropped {
		out["outputDropped"] = true
		s.dropped = false
	}
	if s.exitCode != nil {
		out["exitCode"] = *s.exitCode
	}
	return out
}

// debugPoll waits up to wait seconds for the program to stop, end or print,
// and fetches the stack when it has stopped.
func (d *Deps) debugPoll(ctx context.Context, w workspaceCall, s *dapSession, wait int) (any, error) {
	wait = max(0, min(wait, dapPollMax))
	if s.state == "running" && !s.dead {
		if err := s.round(ctx, d, w, nil, []string{"stopped", "terminated", "exited", "output"}, time.Duration(wait)*time.Second); err != nil {
			return nil, UserFacingError{err}
		}
	}
	if s.state == "stopped" && s.stop != nil && s.stop.Frames == nil {
		frames, err := s.frames(ctx, d, w, s.stop.ThreadID)
		if err == nil {
			s.stop.Frames = frames
		} else {
			s.stop.Frames = []DebugFrame{}
		}
	}
	if s.state == "ended" {
		d.dropDebug(ctx, w, s)
	}
	return s.snapshot(), nil
}

func (d *Deps) debugStep(ctx context.Context, w workspaceCall, s *dapSession, op string) (any, error) {
	if s.state != "stopped" {
		return nil, UserFacingError{errDebugNotPaused}
	}
	// The adapter often sends the next stopped event together with its
	// answer, so the session is marked running before the request: marking
	// it after would throw that stop away and leave the program looking
	// busy while it waits at the next line.
	thread, previous := s.threadID(), s.stop
	s.state, s.stop = "running", nil
	if _, err := s.request(ctx, d, w, op, map[string]any{"threadId": thread}, dapCallTimeout); err != nil {
		if s.state == "running" && !s.dead {
			s.state, s.stop = "stopped", previous
		}
		return nil, UserFacingError{err}
	}
	// A step usually stops again at once.
	wait := 3
	if op == "continue" {
		wait = 1
	}
	return d.debugPoll(ctx, w, s, wait)
}

// frames is a thread's stack, paths named in the workspace.
func (s *dapSession) frames(ctx context.Context, d *Deps, w workspaceCall, threadID int) ([]DebugFrame, error) {
	if threadID <= 0 {
		threadID = s.threadID()
	}
	body, err := s.request(ctx, d, w, "stackTrace", map[string]any{"threadId": threadID, "startFrame": 0, "levels": dapFramesMax}, dapCallTimeout)
	if err != nil {
		return nil, err
	}
	var trace struct {
		StackFrames []struct {
			ID     int    `json:"id"`
			Name   string `json:"name"`
			Line   int    `json:"line"`
			Column int    `json:"column"`
			Source *struct {
				Path string `json:"path"`
				Name string `json:"name"`
			} `json:"source"`
		} `json:"stackFrames"`
	}
	_ = json.Unmarshal(body, &trace)
	frames := []DebugFrame{}
	for _, frame := range trace.StackFrames {
		item := DebugFrame{ID: frame.ID, Name: truncate(frame.Name, 300), Line: frame.Line, Column: frame.Column}
		if frame.Source != nil && frame.Source.Path != "" {
			if s.onClient {
				item.Path, item.External = debugClientFramePath(s.root, frame.Source.Path)
			} else {
				item.Path, item.External = debugFramePath(s.root, frame.Source.Path)
			}
		}
		frames = append(frames, item)
	}
	return frames, nil
}

// debugClientFramePath is debugFramePath for a file the person's computer
// names (D:\code\shop\main.go or d:/code/shop/main.go); Windows paths
// are compared without case.
func debugClientFramePath(root, file string) (string, bool) {
	msys := msysPath(file)
	root = strings.TrimRight(root, "/")
	if len(msys) > len(root)+1 && strings.EqualFold(msys[:len(root)+1], root+"/") {
		return relPath(root, root+msys[len(root):]), false
	}
	return file, true
}

// debugFramePath names a frame's file in the workspace; one outside it (the
// standard library) keeps its own path and is marked.
func debugFramePath(root, file string) (string, bool) {
	clean := path.Clean(file)
	root = strings.TrimRight(root, "/")
	if strings.HasPrefix(clean, root+"/") {
		return relPath(root, clean), false
	}
	return clean, true
}

func (d *Deps) debugScopes(ctx context.Context, w workspaceCall, s *dapSession, frameID int) (any, error) {
	if s.state != "stopped" {
		return nil, UserFacingError{errDebugNotPaused}
	}
	body, err := s.request(ctx, d, w, "scopes", map[string]any{"frameId": frameID}, dapCallTimeout)
	if err != nil {
		return nil, UserFacingError{err}
	}
	var scopes struct {
		Scopes []struct {
			Name               string `json:"name"`
			VariablesReference int    `json:"variablesReference"`
			Expensive          bool   `json:"expensive"`
		} `json:"scopes"`
	}
	_ = json.Unmarshal(body, &scopes)
	out := []map[string]any{}
	for index, scope := range scopes.Scopes {
		item := map[string]any{"name": scope.Name, "ref": scope.VariablesReference, "expensive": scope.Expensive}
		// The first cheap scope (the locals) comes filled in.
		if index == 0 && !scope.Expensive && scope.VariablesReference > 0 {
			if vars, err := s.variables(ctx, d, w, scope.VariablesReference); err == nil {
				item["variables"] = vars
			}
		}
		out = append(out, item)
	}
	return map[string]any{"scopes": out}, nil
}

func (s *dapSession) variables(ctx context.Context, d *Deps, w workspaceCall, ref int) ([]DebugVariable, error) {
	if ref <= 0 {
		return []DebugVariable{}, nil
	}
	body, err := s.request(ctx, d, w, "variables", map[string]any{"variablesReference": ref, "start": 0, "count": dapVarsMax}, dapCallTimeout)
	if err != nil {
		return nil, err
	}
	var list struct {
		Variables []struct {
			Name               string `json:"name"`
			Value              string `json:"value"`
			Type               string `json:"type"`
			VariablesReference int    `json:"variablesReference"`
		} `json:"variables"`
	}
	_ = json.Unmarshal(body, &list)
	out := []DebugVariable{}
	for index, item := range list.Variables {
		if index >= dapVarsMax {
			break
		}
		out = append(out, DebugVariable{Name: truncate(item.Name, 300), Value: maskSecrets(truncate(item.Value, dapValueMax)), Type: truncate(item.Type, 200), Ref: item.VariablesReference})
	}
	return out, nil
}

func (d *Deps) debugEvaluate(ctx context.Context, w workspaceCall, s *dapSession, in EditorDebugInput) (any, error) {
	expression := strings.TrimSpace(in.Expression)
	if expression == "" || len(expression) > 4096 {
		return nil, UserFacingError{errors.New("要写一个表达式")}
	}
	if s.state != "stopped" {
		return nil, UserFacingError{errDebugNotPaused}
	}
	arguments := map[string]any{"expression": expression, "context": "repl"}
	if in.FrameID > 0 {
		arguments["frameId"] = in.FrameID
	}
	body, err := s.request(ctx, d, w, "evaluate", arguments, dapCallTimeout)
	if err != nil {
		return map[string]any{"error": strings.TrimPrefix(err.Error(), "调试器拒绝了：")}, nil
	}
	var result struct {
		Result             string `json:"result"`
		Type               string `json:"type"`
		VariablesReference int    `json:"variablesReference"`
	}
	_ = json.Unmarshal(body, &result)
	return map[string]any{"result": maskSecrets(truncate(result.Result, dapValueMax)), "type": result.Type, "ref": result.VariablesReference}, nil
}

// setBreakpoints sets a file's breakpoints and gives the lines the adapter
// took (moved to where code is, when it moves them).
func (s *dapSession) setBreakpoints(ctx context.Context, d *Deps, w workspaceCall, abs string, lines []int) ([]int, error) {
	points := make([]map[string]any, len(lines))
	for index, line := range lines {
		points[index] = map[string]any{"line": line}
	}
	body, err := s.request(ctx, d, w, "setBreakpoints", map[string]any{"source": map[string]any{"path": s.adapterPath(abs), "name": path.Base(abs)}, "breakpoints": points, "lines": lines}, dapCallTimeout)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Breakpoints []struct {
			Verified bool `json:"verified"`
			Line     int  `json:"line"`
		} `json:"breakpoints"`
	}
	_ = json.Unmarshal(body, &answer)
	out := []int{}
	for index, point := range answer.Breakpoints {
		line := point.Line
		if line == 0 && index < len(lines) {
			line = lines[index]
		}
		if line > 0 {
			out = append(out, line)
		}
	}
	return out, nil
}

// stopDebug ends the program and the adapter. The session is held.
func (d *Deps) stopDebug(ctx context.Context, w workspaceCall, s *dapSession) {
	ctx = context.WithoutCancel(ctx)
	if !s.dead {
		s.send("disconnect", map[string]any{"terminateDebuggee": true})
		_ = s.round(ctx, d, w, []int{s.seq - 1}, nil, 3*time.Second)
	}
	_ = s.transport.stop(ctx, d, w)
	s.dead = true
	s.state = "ended"
	d.dropDebug(ctx, w, s)
}

// dropDebug forgets an ended session (its adapter stopped).
func (d *Deps) dropDebug(ctx context.Context, w workspaceCall, s *dapSession) {
	if !s.dead {
		_ = s.transport.stop(context.WithoutCancel(ctx), d, w)
		s.dead = true
	}
	dapSessions.Lock()
	if dapSessions.items[s.key] == s {
		delete(dapSessions.items, s.key)
	}
	dapSessions.Unlock()
}

// lastBytes is the end of text, cut at a line.
func lastBytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	text = text[len(text)-limit:]
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		text = text[index+1:]
	}
	return strings.ToValidUTF8(text, "")
}

// clientDAP runs the debug adapter on the person's computer, in a folder
// they opened in the Windows client (desktop/ai_dap.go): the client starts
// only adapters it knows (dlv, debugpy), carries the bytes and says when
// the answer the panel waits for has come.
type clientDAP struct {
	lang string
	cwd  string
	// scratch is the client's own folder for this project's debugging
	// (where Go builds the program).
	scratch string
}

func (c *clientDAP) start(ctx context.Context, d *Deps, w workspaceCall, spec lspSpec) (string, error) {
	var out struct {
		Server  string `json:"server"`
		Missing bool   `json:"missing"`
		Scratch string `json:"scratch"`
		Exited  bool   `json:"exited"`
		ErrTail string `json:"errTail"`
	}
	names := []string{}
	for _, candidate := range spec.Candidates {
		names = append(names, candidate.Name)
	}
	if spec.Lang == "debug-python" {
		// Windows names the interpreter python or py.
		names = []string{"debugpy-adapter", "python", "py"}
	}
	err := d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "dap.start", map[string]any{"root": w.winRoot, "lang": c.lang, "cwd": c.cwd, "candidates": names}, &out)
	if err != nil {
		if strings.Contains(err.Error(), "cannot run dap.") {
			return "", UserFacingError{errDebugClientOld}
		}
		return "", err
	}
	if out.Missing {
		return "", lspMissing{spec}
	}
	if out.Exited {
		// Delve stopped before it connected: its own words say why.
		return "", UserFacingError{fmt.Errorf("%w\n%s", errDebugAdapterExited, lastBytes(maskSecrets(out.ErrTail), 2000))}
	}
	c.scratch = out.Scratch
	return out.Server, nil
}

func (c *clientDAP) exchange(ctx context.Context, d *Deps, w workspaceCall, x lspExchange) ([]byte, bool, string, error) {
	var out struct {
		Data    string `json:"data"`
		Alive   bool   `json:"alive"`
		ErrTail string `json:"errTail"`
		Missing bool   `json:"missing"`
	}
	seconds := max(0, min(int(x.Timeout/time.Second), lspRoundSeconds))
	err := d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "dap.exchange", map[string]any{"root": w.winRoot, "lang": c.lang, "data": base64.StdEncoding.EncodeToString(x.Send), "seqs": x.Seqs, "events": x.Events, "timeout": seconds}, &out)
	if err != nil {
		return nil, false, "", err
	}
	if out.Missing {
		return nil, false, "", nil
	}
	data, _ := base64.StdEncoding.DecodeString(out.Data)
	return data, out.Alive, out.ErrTail, nil
}

func (c *clientDAP) stop(ctx context.Context, d *Deps, w workspaceCall) error {
	return d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "dap.stop", map[string]any{"root": w.winRoot, "lang": c.lang}, nil)
}
