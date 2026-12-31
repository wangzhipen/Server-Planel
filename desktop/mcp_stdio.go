//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// MCP servers on this computer (DA9, docs/ai-desktop-agent-design-2026-11.md
// §十一): the person's own %USERPROFILE%\.server-panel\mcp.json and a granted
// workspace's .server-panel\mcp.json. The panel names the server and the
// fingerprint of the configuration the user approved; the client reads the
// file itself and runs the server only when the configuration is still the
// approved one, so the panel never hands the client a command line. stdio
// servers are child processes (newline-delimited JSON-RPC on stdin and
// stdout) that join the kill-on-close job; HTTP servers are called from
// here, so a server on this computer's localhost works. A server no one used
// for 10 minutes is stopped.

const (
	aiMCPIdle     = 10 * time.Minute
	aiMCPLine     = 16 << 20
	aiMCPProtocol = "2025-06-18"
)

var (
	errAIMCPChanged = errors.New("MCP 服务器的配置已经变了，请重新确认")
	errAIMCPMissing = errors.New("MCP server is not in mcp.json")
)

type aiMCPEntry struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

// transport is how the panel names it in the fingerprint.
func (e aiMCPEntry) transport() string {
	if strings.TrimSpace(e.Command) != "" && strings.TrimSpace(e.URL) == "" {
		return "stdio"
	}
	if strings.TrimSpace(e.URL) != "" && strings.TrimSpace(e.Command) == "" {
		return "http"
	}
	return "stdio"
}

// fingerprint matches ai.mcpFingerprint in the panel.
func (e aiMCPEntry) fingerprint() string {
	encoded, _ := json.Marshal(map[string]any{"transport": e.transport(), "command": strings.TrimSpace(e.Command), "args": e.Args, "env": e.Env, "url": strings.TrimSpace(e.URL), "headers": e.Headers})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:12])
}

func parseAIMCPFile(data []byte) map[string]aiMCPEntry {
	var file struct {
		MCPServers map[string]aiMCPEntry `json:"mcpServers"`
		Servers    map[string]aiMCPEntry `json:"servers"`
	}
	if json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &file) != nil {
		return nil
	}
	if len(file.MCPServers) > 0 {
		return file.MCPServers
	}
	return file.Servers
}

// aiMCPServerNames are the person's own servers, for the settings.
func aiMCPServerNames() []string {
	names := []string{}
	data, err := readHead(filepath.Join(aiPanelHome(), "mcp.json"), aiMCPFileLimit)
	if err != nil {
		return names
	}
	for name := range parseAIMCPFile(data) {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// aiSkillNames are the person's own skills, for the settings.
func aiSkillNames() []string {
	names := []string{}
	for _, skill := range readAISkills(filepath.Join(aiPanelHome(), "skills")) {
		names = append(names, skill.Name)
	}
	return names
}

type aiMCPArgs struct {
	Source      string          `json:"source"` // user or workspace
	Root        string          `json:"root"`
	Name        string          `json:"name"`
	Fingerprint string          `json:"fingerprint"`
	Tool        string          `json:"tool"`
	Arguments   json.RawMessage `json:"arguments"`
}

// resolve finds the approved server: its entry and the folder it runs in.
func (a aiMCPArgs) resolve() (aiMCPEntry, string, error) {
	var file, dir string
	switch a.Source {
	case "user":
		dir = aiPanelHome()
		file = filepath.Join(dir, "mcp.json")
	case "workspace":
		root, err := aiRootFor(a.Root)
		if err != nil {
			return aiMCPEntry{}, "", err
		}
		dir = root
		file = filepath.Join(root, ".server-panel", "mcp.json")
	default:
		return aiMCPEntry{}, "", errors.New("bad MCP request")
	}
	data, err := readHead(file, aiMCPFileLimit)
	if err != nil {
		return aiMCPEntry{}, "", errAIMCPMissing
	}
	entry, ok := parseAIMCPFile(data)[a.Name]
	if !ok {
		return aiMCPEntry{}, "", errAIMCPMissing
	}
	if a.Fingerprint == "" || entry.fingerprint() != a.Fingerprint {
		return aiMCPEntry{}, "", errAIMCPChanged
	}
	return entry, dir, nil
}

func (a aiMCPArgs) key() string {
	return a.Source + "|" + strings.ToLower(a.Root) + "|" + a.Name + "|" + a.Fingerprint
}

// aiMCP is one running server.
type aiMCP struct {
	entry   aiMCPEntry
	dir     string
	mu      sync.Mutex
	initMu  sync.Mutex
	nextID  int64
	waiting map[int64]chan aiMCPReply
	command *exec.Cmd
	stdin   io.WriteCloser
	alive   bool
	errTail []byte
	session string
	ready   bool
	name    string
	used    time.Time
}

type aiMCPReply struct {
	Result json.RawMessage
	Err    error
}

var aiMCPs = struct {
	sync.Mutex
	items    map[string]*aiMCP
	starting map[string]chan struct{}
	watched  bool
}{items: map[string]*aiMCP{}, starting: map[string]chan struct{}{}}

func init() {
	clientOps["mcp.tools"] = opMCPTools
	clientOps["mcp.call"] = opMCPCall
	clientOps["mcp.stop"] = opMCPStop
}

// aiMCPFor is the running server for args, started once per key (singleflight).
func aiMCPFor(ctx context.Context, args aiMCPArgs) (*aiMCP, error) {
	entry, dir, err := args.resolve()
	if err != nil {
		return nil, err
	}
	key := args.key()
	for {
		aiMCPs.Lock()
		if server := aiMCPs.items[key]; server != nil {
			server.mu.Lock()
			alive := server.alive || server.entry.transport() == "http"
			if alive {
				server.used = time.Now()
			}
			server.mu.Unlock()
			if alive {
				aiMCPs.Unlock()
				return server, nil
			}
		}
		if wait, busy := aiMCPs.starting[key]; busy {
			aiMCPs.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		done := make(chan struct{})
		aiMCPs.starting[key] = done
		aiMCPs.Unlock()

		server := &aiMCP{entry: entry, dir: dir, waiting: map[int64]chan aiMCPReply{}, used: time.Now()}
		var startErr error
		if entry.transport() == "stdio" {
			startErr = server.start()
		}
		aiMCPs.Lock()
		delete(aiMCPs.starting, key)
		if startErr == nil {
			if old := aiMCPs.items[key]; old != nil && old != server {
				old.end()
			}
			aiMCPs.items[key] = server
		}
		aiMCPs.Unlock()
		close(done)
		if startErr != nil {
			return nil, startErr
		}
		watchAIMCPs()
		return server, nil
	}
}

var blockedMCPEnv = map[string]bool{
	"PATH": true, "COMSPEC": true, "PATHEXT": true, "SYSTEMROOT": true, "WINDIR": true,
	"NODE_OPTIONS": true, "LD_PRELOAD": true, "PYTHONSTARTUP": true, "PERL5OPT": true, "RUBYOPT": true,
}

func (m *aiMCP) start() error {
	command := exec.Command(m.entry.Command, m.entry.Args...)
	command.Dir = m.dir
	command.Env = append(os.Environ(), "SERVER_PANEL_AI=1")
	for name, value := range m.entry.Env {
		if blockedMCPEnv[strings.ToUpper(strings.TrimSpace(name))] {
			continue
		}
		command.Env = append(command.Env, name+"="+value)
	}
	command.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	stdin, err := command.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	command.Stderr = writerFunc(m.keepError)
	if err := command.Start(); err != nil {
		return fmt.Errorf("the MCP server could not start: %w", err)
	}
	if job := lspJob(); job != 0 {
		if process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(command.Process.Pid)); err == nil {
			_ = windows.AssignProcessToJobObject(job, process)
			_ = windows.CloseHandle(process)
		}
	}
	m.command, m.stdin, m.alive = command, stdin, true
	go m.read(stdout)
	go func() {
		_ = command.Wait()
		m.mu.Lock()
		m.alive = false
		for id, waiter := range m.waiting {
			waiter <- aiMCPReply{Err: m.exitError()}
			delete(m.waiting, id)
		}
		m.mu.Unlock()
	}()
	return nil
}

// exitError says the server ended, with the end of what it printed; under m.mu.
func (m *aiMCP) exitError() error {
	tail := strings.TrimSpace(string(m.errTail))
	if len(tail) > 600 {
		tail = tail[len(tail)-600:]
	}
	if tail == "" {
		return errors.New("the MCP server exited")
	}
	return errors.New("the MCP server exited: " + tail)
}

func (m *aiMCP) keepError(p []byte) (int, error) {
	m.mu.Lock()
	m.errTail = append(m.errTail, p...)
	if extra := len(m.errTail) - aiLSPErrorTail; extra > 0 {
		m.errTail = append([]byte{}, m.errTail[extra:]...)
	}
	m.mu.Unlock()
	return len(p), nil
}

type aiMCPMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (msg aiMCPMessage) reply() aiMCPReply {
	if msg.Error != nil {
		return aiMCPReply{Err: fmt.Errorf("MCP error %d: %s", msg.Error.Code, msg.Error.Message)}
	}
	return aiMCPReply{Result: msg.Result}
}

// read hands each response to its waiter and answers the server's own
// requests: ping with an empty result, anything else as not supported.
func (m *aiMCP) read(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, 64<<10)
	for {
		line, err := readAIMCPLine(reader)
		if len(bytes.TrimSpace(line)) > 0 {
			var msg aiMCPMessage
			if json.Unmarshal(line, &msg) == nil {
				switch {
				case msg.Method != "" && len(msg.ID) > 0:
					answer := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
					if msg.Method == "ping" {
						answer["result"] = map[string]any{}
					} else {
						answer["error"] = map[string]any{"code": -32601, "message": "not supported by the server panel client"}
					}
					_ = m.write(answer)
				case msg.Method == "":
					var id int64
					if json.Unmarshal(msg.ID, &id) == nil {
						m.mu.Lock()
						waiter := m.waiting[id]
						delete(m.waiting, id)
						m.mu.Unlock()
						if waiter != nil {
							waiter <- msg.reply()
						}
					}
				}
			}
		}
		if err != nil {
			return
		}
	}
}

// readAIMCPLine reads one line of at most aiMCPLine bytes.
func readAIMCPLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, isPrefix, err := reader.ReadLine()
		line = append(line, part...)
		if len(line) > aiMCPLine {
			return nil, errors.New("MCP message too large")
		}
		if err != nil || !isPrefix {
			return line, err
		}
	}
}

func (m *aiMCP) write(message any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.alive {
		return m.exitError()
	}
	_, err = m.stdin.Write(append(data, '\n'))
	return err
}

// rpc sends one request and waits for its answer.
func (m *aiMCP) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if m.entry.transport() == "http" {
		return m.httpRPC(ctx, method, params, false)
	}
	m.mu.Lock()
	m.nextID++
	id := m.nextID
	waiter := make(chan aiMCPReply, 1)
	m.waiting[id] = waiter
	m.mu.Unlock()
	if err := m.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		m.mu.Lock()
		delete(m.waiting, id)
		m.mu.Unlock()
		return nil, err
	}
	select {
	case reply := <-waiter:
		return reply.Result, reply.Err
	case <-ctx.Done():
		m.mu.Lock()
		delete(m.waiting, id)
		m.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (m *aiMCP) notify(ctx context.Context, method string) {
	if m.entry.transport() == "http" {
		_, _ = m.httpRPC(ctx, method, nil, true)
		return
	}
	_ = m.write(map[string]any{"jsonrpc": "2.0", "method": method})
}

var aiMCPHTTP = &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// httpRPC is one Streamable HTTP request, answered as JSON or SSE.
func (m *aiMCP) httpRPC(ctx context.Context, method string, params any, notification bool) (json.RawMessage, error) {
	m.mu.Lock()
	m.nextID++
	id := m.nextID
	session := m.session
	m.mu.Unlock()
	message := map[string]any{"jsonrpc": "2.0", "method": method}
	if !notification {
		message["id"] = id
		message["params"] = params
	}
	body, _ := json.Marshal(message)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(m.entry.URL), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("MCP-Protocol-Version", aiMCPProtocol)
	for name, value := range m.entry.Headers {
		request.Header.Set(name, value)
	}
	if session != "" {
		request.Header.Set("Mcp-Session-Id", session)
	}
	response, err := aiMCPHTTP.Do(request)
	if err != nil {
		return nil, fmt.Errorf("MCP server unreachable: %w", err)
	}
	defer response.Body.Close()
	if value := response.Header.Get("Mcp-Session-Id"); value != "" {
		m.mu.Lock()
		m.session = value
		m.mu.Unlock()
	}
	if notification {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return nil, nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		if response.StatusCode == http.StatusNotFound && session != "" {
			m.mu.Lock()
			m.session, m.ready = "", false
			m.mu.Unlock()
		}
		return nil, fmt.Errorf("MCP server answered HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(detail)))
	}
	want := fmt.Sprint(id)
	if strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
		scanner := bufio.NewScanner(io.LimitReader(response.Body, aiMCPLine))
		scanner.Buffer(make([]byte, 4096), aiMCPLine)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			var msg aiMCPMessage
			if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &msg) == nil && string(msg.ID) == want {
				reply := msg.reply()
				return reply.Result, reply.Err
			}
		}
		return nil, errors.New("MCP server stream ended without a response")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, aiMCPLine))
	if err != nil {
		return nil, err
	}
	var msg aiMCPMessage
	if json.Unmarshal(data, &msg) != nil || string(msg.ID) != want {
		return nil, errors.New("MCP server returned invalid JSON")
	}
	reply := msg.reply()
	return reply.Result, reply.Err
}

// initialize runs the handshake once per server.
func (m *aiMCP) initialize(ctx context.Context) error {
	m.initMu.Lock()
	defer m.initMu.Unlock()
	m.mu.Lock()
	ready := m.ready
	m.mu.Unlock()
	if ready {
		return nil
	}
	raw, err := m.rpc(ctx, "initialize", map[string]any{"protocolVersion": aiMCPProtocol, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "server-panel-client", "version": "1"}})
	if err != nil {
		return err
	}
	var result struct {
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	_ = json.Unmarshal(raw, &result)
	m.notify(ctx, "notifications/initialized")
	m.mu.Lock()
	m.ready, m.name = true, result.ServerInfo.Name
	m.mu.Unlock()
	return nil
}

func (m *aiMCP) end() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stdin != nil {
		_ = m.stdin.Close()
		m.stdin = nil
	}
	if m.command != nil && m.alive && m.command.Process != nil {
		_ = m.command.Process.Kill()
	}
	m.alive = false
}

// watchAIMCPs stops servers no one used for a while.
func watchAIMCPs() {
	aiMCPs.Lock()
	defer aiMCPs.Unlock()
	if aiMCPs.watched {
		return
	}
	aiMCPs.watched = true
	go func() {
		for range time.Tick(time.Minute) {
			aiMCPs.Lock()
			for key, server := range aiMCPs.items {
				server.mu.Lock()
				idle := time.Since(server.used) > aiMCPIdle
				server.mu.Unlock()
				if idle {
					server.end()
					delete(aiMCPs.items, key)
				}
			}
			aiMCPs.Unlock()
		}
	}()
}

func opMCPTools(ctx context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	var args aiMCPArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	server, err := aiMCPFor(ctx, args)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := server.initialize(callCtx); err != nil {
		return nil, err
	}
	tools := []json.RawMessage{}
	cursor := ""
	cursors := map[string]bool{}
	names := map[string]bool{}
	for page := 0; page < 5; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		result, err := server.rpc(callCtx, "tools/list", params)
		if err != nil {
			return nil, err
		}
		var listing struct {
			Tools      []json.RawMessage `json:"tools"`
			NextCursor string            `json:"nextCursor"`
		}
		if err := json.Unmarshal(result, &listing); err != nil {
			return nil, errors.New("MCP server returned an invalid tool list")
		}
		for _, tool := range listing.Tools {
			var descriptor struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(tool, &descriptor) == nil && descriptor.Name != "" && !names[descriptor.Name] {
				names[descriptor.Name] = true
				tools = append(tools, tool)
			}
		}
		if listing.NextCursor == "" || cursors[listing.NextCursor] {
			break
		}
		cursor = listing.NextCursor
		cursors[cursor] = true
	}
	server.mu.Lock()
	name := server.name
	server.mu.Unlock()
	return map[string]any{"serverName": name, "tools": tools}, nil
}

func opMCPCall(ctx context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	var args aiMCPArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if args.Tool == "" {
		return nil, errors.New("bad MCP request")
	}
	server, err := aiMCPFor(ctx, args)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := server.initialize(callCtx); err != nil {
		return nil, err
	}
	arguments := args.Arguments
	if len(arguments) == 0 || string(arguments) == "null" {
		arguments = json.RawMessage("{}")
	}
	result, err := server.rpc(callCtx, "tools/call", map[string]any{"name": args.Tool, "arguments": arguments})
	if err != nil {
		return nil, err
	}
	return map[string]any{"result": result}, nil
}

func opMCPStop(_ context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	var args aiMCPArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	prefix := args.Source + "|" + strings.ToLower(args.Root) + "|" + args.Name + "|"
	aiMCPs.Lock()
	for key, server := range aiMCPs.items {
		if strings.HasPrefix(key, prefix) {
			server.end()
			delete(aiMCPs.items, key)
		}
	}
	aiMCPs.Unlock()
	return map[string]any{}, nil
}
