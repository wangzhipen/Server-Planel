package aitools

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestLSPFraming(t *testing.T) {
	stream := append(lspRequest(1, "initialize", map[string]any{}), lspNotify("initialized", map[string]any{})...)
	stream = append([]byte("gopls: starting\n"), stream...)
	whole := len(stream)
	stream = append(stream, []byte("Content-Length: 40\r\n\r\n{\"jsonrpc\"")...)
	messages, rest := lspParse(stream)
	if len(messages) != 2 || messages[0].Method != "initialize" || messages[0].intID() != 1 || !messages[0].isRequest() || messages[1].isRequest() {
		t.Fatalf("messages: %+v", messages)
	}
	if len(rest) != len(stream)-whole {
		t.Fatalf("partial message kept: %q", rest)
	}
}

func TestLSPURIs(t *testing.T) {
	if got := lspURI("/srv/app/main.go", false); got != "file:///srv/app/main.go" {
		t.Fatal(got)
	}
	if got := lspURI("/d/code/shop/src/a b.ts", true); got != "file:///D:/code/shop/src/a%20b.ts" {
		t.Fatal(got)
	}
	for _, uri := range []string{"file:///d%3A/code/shop/src/x.ts", "file:///D:/code/shop/src/x.ts"} {
		if got := lspPath(uri, true); got != "/d/code/shop/src/x.ts" {
			t.Fatalf("%s → %s", uri, got)
		}
	}
	if got := lspPath("file:///srv/app/x.go", false); got != "/srv/app/x.go" {
		t.Fatal(got)
	}
}

func TestLSPPositions(t *testing.T) {
	content := "package main\n\tvar 名字 = handle(x) // handle\n"
	position, err := lspPositionIn(content, 2, "handle", 0)
	if err != nil || position.Line != 1 || position.Character != 10 {
		t.Fatalf("%+v %v", position, err)
	}
	// A name that is part of a longer one is skipped for the whole word.
	if column := symbolColumn("xhandle(handle)", "handle"); column != 8 {
		t.Fatal(column)
	}
	if _, err := lspPositionIn(content, 9, "x", 0); err == nil {
		t.Fatal("line past the end")
	}
	if _, err := lspPositionIn(content, 2, "", 0); err != errLSPWhere {
		t.Fatal("no symbol, no column")
	}
	// An emoji is two UTF-16 units.
	if got := utf16Column("😀ab", 2); got != 3 {
		t.Fatal(got)
	}
}

func TestLSPApplyEdits(t *testing.T) {
	content := "func old() {}\nx := old()\n"
	edits := []lspTextEdit{
		{Range: lspRange{Start: lspPosition{0, 5}, End: lspPosition{0, 8}}, NewText: "fresh"},
		{Range: lspRange{Start: lspPosition{1, 5}, End: lspPosition{1, 8}}, NewText: "fresh"},
	}
	got, err := lspApplyEdits(content, edits)
	if err != nil || got != "func fresh() {}\nx := fresh()\n" {
		t.Fatalf("%q %v", got, err)
	}
	overlap := append(edits, lspTextEdit{Range: lspRange{Start: lspPosition{0, 6}, End: lspPosition{0, 7}}, NewText: "z"})
	if _, err := lspApplyEdits(content, overlap); err != errLSPBadEdit {
		t.Fatal("overlapping edits applied")
	}
	changes, err := lspWorkspaceEdit(json.RawMessage(`{"documentChanges":[{"textDocument":{"uri":"file:///srv/a.go","version":2},"edits":[]},{"kind":"rename","oldUri":"file:///srv/a.go","newUri":"file:///srv/b.go"}]}`), false)
	if err != errLSPFileOps || changes != nil {
		t.Fatal("file operations accepted")
	}
}

func TestLSPNewErrors(t *testing.T) {
	before := []lspDiagnostic{{Severity: 1, Message: "x declared and not used"}}
	after := []lspDiagnostic{{Severity: 1, Message: "x declared and not used", Range: lspRange{Start: lspPosition{Line: 9}}}, {Severity: 1, Message: "undefined: y"}, {Severity: 2, Message: "a warning"}}
	fresh := lspNewErrors(before, after)
	if len(fresh) != 1 || fresh[0].Message != "undefined: y" {
		t.Fatalf("%+v", fresh)
	}
}

func TestLSPSymbolsAndHover(t *testing.T) {
	rows, _ := lspSymbols(json.RawMessage(`[{"name":"Server","kind":23,"selectionRange":{"start":{"line":4,"character":5}},"children":[{"name":"Run","kind":6,"selectionRange":{"start":{"line":9,"character":1}}}]}]`), "/srv/app", false, 10)
	if len(rows) != 2 || rows[0].Kind != "struct" || rows[1].Container != "Server" || rows[1].Line != 10 || rows[1].Depth != 1 {
		t.Fatalf("%+v", rows)
	}
	flat, _ := lspSymbols(json.RawMessage(`[{"name":"Handle","kind":12,"location":{"uri":"file:///srv/app/h.go","range":{"start":{"line":2}}}},{"name":"Println","kind":12,"location":{"uri":"file:///usr/lib/go/fmt.go","range":{"start":{"line":2}}}}]`), "/srv/app", false, 10)
	if len(flat) != 1 || flat[0].Path != "h.go" || flat[0].Line != 3 {
		t.Fatalf("%+v", flat)
	}
	if text := lspHoverText(json.RawMessage(`{"contents":{"kind":"markdown","value":"func Run() error"}}`)); text != "func Run() error" {
		t.Fatal(text)
	}
	if text := lspHoverText(json.RawMessage(`{"contents":[{"language":"go","value":"var x int"},"doc"]}`)); !strings.Contains(text, "var x int") || !strings.Contains(text, "doc") {
		t.Fatal(text)
	}
}

func TestLSPWaitPattern(t *testing.T) {
	pattern := lspWaitPattern([]int{5}, []string{"workspace/configuration"})
	if pattern != `"id": ?"?(5)"?[,} ]|"method": ?"(workspace/configuration)"` {
		t.Fatal(pattern)
	}
}

// fakeLSP is a language server in memory: it answers what the panel sends
// the way a server would, one round at a time.
type fakeLSP struct {
	sent     []lspMessage
	pending  []byte
	initID   json.RawMessage
	asked    bool
	answered bool
}

func (f *fakeLSP) start(context.Context, *Deps, workspaceCall, lspSpec) (string, error) {
	return "fakels", nil
}

func (f *fakeLSP) stop(context.Context, *Deps, workspaceCall) error { return nil }

func (f *fakeLSP) exchange(_ context.Context, _ *Deps, _ workspaceCall, x lspExchange) ([]byte, bool, string, error) {
	messages, rest := lspParse(append(f.pending, x.Send...))
	f.pending = rest
	out := []byte{}
	for _, message := range messages {
		f.sent = append(f.sent, message)
		switch {
		case message.Method == "initialize":
			// The server asks for its settings before it answers.
			out = append(out, lspRequest(900, "workspace/configuration", map[string]any{"items": []any{map[string]any{}, map[string]any{}}})...)
			f.asked, f.initID = true, message.ID
		case message.isResponse() && message.intID() == 900:
			f.answered = true
			out = append(out, lspFrame(map[string]any{"jsonrpc": "2.0", "id": f.initID, "result": map[string]any{"capabilities": map[string]any{"renameProvider": true}}})...)
		case message.Method == "textDocument/didOpen" || message.Method == "textDocument/didChange":
			var params struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			_ = json.Unmarshal(message.Params, &params)
			diagnostics := []any{}
			if message.Method == "textDocument/didChange" {
				diagnostics = append(diagnostics, map[string]any{"range": map[string]any{"start": map[string]any{"line": 2, "character": 1}, "end": map[string]any{"line": 2, "character": 2}}, "severity": 1, "message": "undefined: y"})
			}
			out = append(out, lspNotify("textDocument/publishDiagnostics", map[string]any{"uri": params.TextDocument.URI, "diagnostics": diagnostics})...)
		case message.Method == "textDocument/definition":
			out = append(out, lspFrame(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": []any{map[string]any{"uri": "file:///srv/app/lib.go", "range": map[string]any{"start": map[string]any{"line": 6, "character": 5}}}}})...)
		}
	}
	return out, true, "", nil
}

func TestLSPSessionFlow(t *testing.T) {
	fake := &fakeLSP{}
	w := workspaceCall{ws: ai.Workspace{ID: "ws-lsp", Root: "/srv/app"}}
	s := &lspSession{key: "ws-lsp/go", transport: fake, server: "fakels", root: "/srv/app", started: time.Now(), used: time.Now(), nextID: 1, docs: map[string]*lspDoc{}, diags: map[string][]lspDiagnostic{}, published: map[string]int{}}
	result, err := s.call(context.Background(), nil, w, "initialize", map[string]any{}, 5*time.Second)
	if err != nil || !strings.Contains(string(result), "renameProvider") {
		t.Fatalf("initialize: %s %v", result, err)
	}
	if !fake.asked || !fake.answered {
		t.Fatal("the server's question was not answered")
	}
	var reply []any
	for _, message := range fake.sent {
		if message.isResponse() && message.intID() == 900 {
			_ = json.Unmarshal(message.Result, &reply)
		}
	}
	if len(reply) != 2 {
		t.Fatalf("configuration answer: %v", reply)
	}
	// A document opened with a request goes out before it.
	s.outbox = append(s.outbox, lspNotify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": "file:///srv/app/main.go", "languageId": "go", "version": 1, "text": "package main"}})...)
	s.docs["/srv/app/main.go"] = &lspDoc{version: 1, digest: "a"}
	raw, err := s.call(context.Background(), nil, w, "textDocument/definition", map[string]any{}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	places, _ := lspPlaces(lspLocations(raw), "/srv/app", false)
	if len(places) != 1 || places[0].Path != "lib.go" || places[0].Line != 7 {
		t.Fatalf("%+v", places)
	}
	if s.published["/srv/app/main.go"] != 1 {
		t.Fatal("diagnostics from the open were not kept")
	}
	// A change brings a new error, which the wait sees.
	s.outbox = append(s.outbox, lspNotify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": "file:///srv/app/main.go", "version": 2}, "contentChanges": []any{}})...)
	if !s.waitDiagnostics(context.Background(), nil, w, "/srv/app/main.go", 1, 3*time.Second) {
		t.Fatal("no diagnostics after the change")
	}
	fresh := lspNewErrors(nil, s.diags["/srv/app/main.go"])
	if len(fresh) != 1 || fresh[0].Message != "undefined: y" {
		t.Fatalf("%+v", fresh)
	}
}

func TestLSPScripts(t *testing.T) {
	spec, id, ok := lspSpecFor("src/App.TSX")
	if !ok || spec.Lang != "typescript" || id != "typescriptreact" {
		t.Fatal(spec.Lang, id)
	}
	java, _, _ := lspSpecFor("A.java")
	run := lspRunScript(java)
	if !strings.Contains(run, `0) set -- '-data' "$L/data" ;;`) {
		t.Fatal(run)
	}
	if strings.Contains(run, "\t") || strings.Contains(lspFindScript(java), "\t") {
		t.Fatal("tab in a host script")
	}
	servers := lspForStack(map[string]any{"languages": []string{"javascript", "typescript", "go", "php"}}, []string{"gopls"})
	if len(servers) != 2 || servers[0]["language"] != "typescript" || servers[0]["install"] == nil || servers[1]["server"] != "gopls" {
		t.Fatalf("%+v", servers)
	}
}

// TestMain: with SP_FAKE_LSP=1 the test binary is a language server for the
// host test (it stands in for gopls in the workspace's node_modules/.bin).
func TestMain(m *testing.M) {
	if os.Getenv("SP_FAKE_LSP") == "1" {
		fakeLSPServer()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeLSPServer() {
	reader := bufio.NewReader(os.Stdin)
	write := func(message any) {
		body, _ := json.Marshal(message)
		fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	for {
		length := -1
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if value, ok := strings.CutPrefix(line, "Content-Length: "); ok {
				length, _ = strconv.Atoi(value)
			}
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(reader, body); err != nil {
			return
		}
		var message struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
				Position lspPosition `json:"position"`
				NewName  string      `json:"newName"`
			} `json:"params"`
		}
		_ = json.Unmarshal(body, &message)
		uri := message.Params.TextDocument.URI
		reply := func(result any) { write(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": result}) }
		switch message.Method {
		case "exit":
			return
		case "initialize":
			reply(map[string]any{"capabilities": map[string]any{"renameProvider": true}})
		case "textDocument/didOpen", "textDocument/didChange":
			diagnostics := []any{}
			if message.Method == "textDocument/didChange" {
				diagnostics = append(diagnostics, map[string]any{"range": map[string]any{"start": map[string]any{"line": 2, "character": 0}, "end": map[string]any{"line": 2, "character": 1}}, "severity": 1, "message": "undefined: check"})
			}
			write(map[string]any{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": map[string]any{"uri": uri, "diagnostics": diagnostics}})
		case "textDocument/definition":
			reply([]any{map[string]any{"uri": uri, "range": map[string]any{"start": map[string]any{"line": 4, "character": 5}, "end": map[string]any{"line": 4, "character": 11}}}})
		case "textDocument/hover":
			reply(map[string]any{"contents": map[string]any{"kind": "markdown", "value": "func handleLogin()"}})
		case "textDocument/rename":
			start := message.Params.Position
			end := lspPosition{Line: start.Line, Character: start.Character + len("handleLogin")}
			reply(map[string]any{"changes": map[string]any{uri: []any{map[string]any{"range": map[string]any{"start": start, "end": end}, "newText": message.Params.NewName}}}})
		default:
			if len(message.ID) > 0 {
				reply(nil)
			}
		}
	}
}

// TestLSPOnHost runs the host transport's scripts with a local sh and the
// fake server. It needs setsid (Linux); elsewhere it only checks the scripts
// parse.
func TestLSPOnHost(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh in PATH: skipping POSIX script syntax check")
	}
	spec, _, _ := lspSpecFor("main.go")
	h := &hostLSP{lang: "go"}
	w := workspaceCall{ws: ai.Workspace{Root: "/srv/app", Owner: "deploy"}}
	for _, script := range []string{lspFindScript(spec), lspRunScript(spec), "L=/x\n" + lspStopLines} {
		if err := exec.Command("sh", "-n", "-c", script).Run(); err != nil {
			t.Fatalf("script does not parse: %v\n%s", err, script)
		}
		if strings.Contains(script, "\t") {
			t.Fatal("tab in a host script")
		}
	}
	_ = h.dir(w)
	if _, err := exec.LookPath("setsid"); err != nil && os.Getenv("SP_LSP_HOST_TEST") == "" {
		t.Skip("no setsid: the host scripts run only on Linux")
	}
	deps, ws, dir := editDeps(t)
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	data, _ := os.ReadFile(self)
	_ = os.MkdirAll(filepath.Join(dir, "node_modules", ".bin"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, "node_modules", ".bin", "gopls"), data, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SP_FAKE_LSP", "1")
	ctx := ai.WithRequestID(context.Background(), "run-lsp")
	call := func(arguments map[string]any) ai.LocalCall { return wsCall(ws, arguments) }
	definition, err := deps.lspDefinition(ctx, call(map[string]any{"path": "src/main.go", "line": 3, "symbol": "handleLogin"}))
	if err != nil {
		t.Fatal(err)
	}
	places := definition.(map[string]any)["definitions"].([]lspPlace)
	if len(places) != 1 || places[0].Path != "src/main.go" || places[0].Line != 5 || !strings.Contains(places[0].Text, "type Server") {
		t.Fatalf("definition: %+v", definition)
	}
	hover, err := deps.lspHover(ctx, call(map[string]any{"path": "src/main.go", "line": 3, "symbol": "handleLogin"}))
	if err != nil || hover.(map[string]any)["hover"] != "func handleLogin()" {
		t.Fatalf("hover: %v %v", hover, err)
	}
	// An edit while the server runs comes back with the error it brought in.
	edit, err := deps.codeEdit(ctx, call(map[string]any{"path": "src/main.go", "old": "func handleLogin() {}", "new": "func handleLogin() { check() }"}))
	if err != nil {
		t.Fatal(err)
	}
	problems, _ := edit.(map[string]any)["diagnostics"].(map[string]any)
	if problems == nil || problems["newErrors"] != 1 {
		t.Fatalf("diagnostics after the edit: %+v", edit)
	}
	renamed, err := deps.lspRename(ctx, call(map[string]any{"path": "src/main.go", "line": 3, "symbol": "handleLogin", "newName": "signIn"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := readLocal(t, dir, "src/main.go"); !strings.Contains(got, "func signIn() { check() }") {
		t.Fatalf("rename: %v\n%s", renamed, got)
	}
	deps.stopLSP(ctx, newWorkspaceCall(ws, call(nil)))
}
