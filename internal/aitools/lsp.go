package aitools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Language servers (DA8, docs/ai-desktop-agent-design-2026-11.md §十). A
// workspace's language server starts the first time a tool needs it and
// stops after 10 idle minutes. On a host it runs as the folder's owner, fed
// from a file and writing to one under .server-panel/lsp/<language>/ (the
// way the terminals run); on the user's computer the client runs it with
// pipes. The panel speaks the protocol for both (lsp_proto.go); a transport
// only carries the bytes. Only servers already installed are used (D11);
// without one the tools fall back to grep and the outline.

const (
	lspIdle          = 10 * time.Minute
	lspInitTimeout   = 90 * time.Second
	lspCallTimeout   = 45 * time.Second
	lspRoundSeconds  = 20
	lspReadLimit     = 8 << 20
	lspMaxPlaces     = 100
	lspSnippetPlaces = 30
	lspMaxNewErrors  = 20
)

var (
	errLSPWhere   = errors.New("要指出代码里的位置：给 line 和 symbol（这一行里的名字），或 line 和 column")
	errLSPFileOps = errors.New("这次重命名还要新建、移动或删除文件，语言服务器的这种改法不支持；请用 code_move 和 code_edit 分步做")
	errLSPBadEdit = errors.New("语言服务器给出的改动互相重叠或位置不对，没有写入")
	errLSPNoLang  = errors.New("这种文件没有对应的语言服务器（支持 Go、TypeScript/JavaScript、Python、Rust、C/C++、Java、PHP）；改用 code_find_def、code_grep 或 code_outline")
)

// lspCandidate is one server that can serve a language. Args may hold
// {data}: a folder the server keeps its index in, and {sock}: the socket a
// Bridge server listens on (one that does not speak on stdin and stdout,
// like dlv dap); the run script then carries the bytes to the socket.
type lspCandidate struct {
	Name   string   `json:"name"`
	Args   []string `json:"args,omitempty"`
	Bridge bool     `json:"-"`
}

type lspSpec struct {
	Lang       string
	Exts       map[string]string // extension → languageId
	Candidates []lspCandidate
	Install    string
}

var lspSpecs = []lspSpec{
	{Lang: "go", Exts: map[string]string{".go": "go"}, Candidates: []lspCandidate{{Name: "gopls"}}, Install: "go install golang.org/x/tools/gopls@latest"},
	{Lang: "typescript", Exts: map[string]string{".ts": "typescript", ".mts": "typescript", ".cts": "typescript", ".tsx": "typescriptreact", ".js": "javascript", ".mjs": "javascript", ".cjs": "javascript", ".jsx": "javascriptreact"}, Candidates: []lspCandidate{{Name: "typescript-language-server", Args: []string{"--stdio"}}}, Install: "npm install -g typescript-language-server typescript"},
	{Lang: "python", Exts: map[string]string{".py": "python", ".pyi": "python"}, Candidates: []lspCandidate{{Name: "basedpyright-langserver", Args: []string{"--stdio"}}, {Name: "pyright-langserver", Args: []string{"--stdio"}}, {Name: "pylsp"}}, Install: "pip install basedpyright（或 npm install -g pyright）"},
	{Lang: "rust", Exts: map[string]string{".rs": "rust"}, Candidates: []lspCandidate{{Name: "rust-analyzer"}}, Install: "rustup component add rust-analyzer"},
	{Lang: "c", Exts: map[string]string{".c": "c", ".h": "c", ".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".hpp": "cpp", ".hh": "cpp", ".hxx": "cpp"}, Candidates: []lspCandidate{{Name: "clangd"}}, Install: "安装 clangd（apt install clangd / dnf install clang-tools-extra）"},
	{Lang: "java", Exts: map[string]string{".java": "java"}, Candidates: []lspCandidate{{Name: "jdtls", Args: []string{"-data", "{data}"}}}, Install: "安装 JDK 17+ 和 Eclipse jdtls，并把 jdtls 放进 PATH"},
	{Lang: "php", Exts: map[string]string{".php": "php", ".phtml": "php"}, Candidates: []lspCandidate{{Name: "intelephense", Args: []string{"--stdio"}}, {Name: "phpactor", Args: []string{"language-server"}}}, Install: "npm install -g intelephense（或安装 phpactor）"},
}

// lspSpecFor is the spec for a file, by its extension.
func lspSpecFor(file string) (lspSpec, string, bool) {
	ext := strings.ToLower(path.Ext(file))
	for _, spec := range lspSpecs {
		if id, ok := spec.Exts[ext]; ok {
			return spec, id, true
		}
	}
	return lspSpec{}, "", false
}

// lspServerNames are every server's command, for the workspace probe.
func lspServerNames() []string {
	names := []string{}
	for _, spec := range lspSpecs {
		for _, candidate := range spec.Candidates {
			names = append(names, candidate.Name)
		}
	}
	return names
}

// lspForStack says, for each language the project uses, which server the
// probe found on PATH or how to install one (ws_open, ws_summary).
func lspForStack(stack any, commands []string) []map[string]any {
	detected, _ := stack.(map[string]any)
	languages, _ := detected["languages"].([]string)
	have := map[string]bool{}
	for _, name := range commands {
		have[name] = true
	}
	wanted := map[string]string{"javascript": "typescript", "typescript": "typescript", "go": "go", "python": "python", "rust": "rust", "java": "java"}
	out := []map[string]any{}
	seen := map[string]bool{}
	for _, language := range languages {
		lang, ok := wanted[language]
		if !ok || seen[lang] {
			continue
		}
		seen[lang] = true
		for _, spec := range lspSpecs {
			if spec.Lang != lang {
				continue
			}
			row := map[string]any{"language": lang}
			for _, candidate := range spec.Candidates {
				if have[candidate.Name] {
					row["server"] = candidate.Name
					break
				}
			}
			if row["server"] == nil {
				row["install"] = spec.Install
				row["note"] = "PATH 里没有找到（项目 node_modules 或个人目录里装的也会被用上）；lsp_* 工具会先找一遍，找不到就改用 grep"
			}
			out = append(out, row)
		}
	}
	return out
}

// lspMissing: no server for the language is installed where the workspace
// is.
type lspMissing struct{ spec lspSpec }

func (e lspMissing) Error() string {
	names := []string{}
	for _, candidate := range e.spec.Candidates {
		names = append(names, candidate.Name)
	}
	return "没有找到 " + strings.Join(names, " / ") + "（" + e.spec.Lang + " 的语言服务器）"
}

// ---- transports ----

type lspExchange struct {
	Send    []byte
	IDs     []int
	Methods []string
	// Pattern, when set, is the grep -E pattern that ends the round in
	// place of the one IDs and Methods make (the debugger's protocol).
	Pattern string
	// Seqs and Events are the same wait for the client (desktop/ai_dap.go).
	Seqs    []int
	Events  []string
	Timeout time.Duration
}

type lspTransport interface {
	start(ctx context.Context, d *Deps, w workspaceCall, spec lspSpec) (string, error)
	exchange(ctx context.Context, d *Deps, w workspaceCall, x lspExchange) (data []byte, alive bool, errTail string, err error)
	stop(ctx context.Context, d *Deps, w workspaceCall) error
}

// serverAsks are the requests a server may wait on the panel for: a round
// ends when one comes, so it is answered.
var serverAsks = []string{"workspace/configuration", "client/registerCapability", "client/unregisterCapability", "window/workDoneProgress/create", "workspace/workspaceFolders", "window/showMessageRequest", "workspace/applyEdit", "window/showDocument"}

// hostLSP runs the server on a Linux host.
type hostLSP struct {
	lang   string
	offset int64
	// cwd is where the server runs when not the workspace's folder (Delve
	// builds the program in the folder it runs in).
	cwd string
}

func (h *hostLSP) dir(w workspaceCall) string {
	return strings.TrimRight(w.ws.Root, "/") + "/.server-panel/lsp/" + h.lang
}

// lspFindScript runs as the owner: the first candidate installed, looked
// for in the project's node_modules, PATH and the usual per-user folders.
func lspFindScript(spec lspSpec) string {
	lines := []string{
		`R=$1; L=$2`,
		`try() { i=$1; n=$2; for p in "$R/node_modules/.bin/$n" "$(command -v "$n" 2>/dev/null)" "$HOME/go/bin/$n" "$HOME/.local/bin/$n" "$HOME/.cargo/bin/$n" "/usr/local/go/bin/$n" "$HOME/.npm-global/bin/$n"; do if [ -n "$p" ] && [ -x "$p" ] && [ ! -d "$p" ]; then printf %s "$p" > "$L/cmd"; echo "$i" > "$L/which"; echo "FOUND $p"; exit 0; fi; done; }`,
	}
	for index, candidate := range spec.Candidates {
		lines = append(lines, "try "+strconv.Itoa(index)+" "+shQuote(candidate.Name))
	}
	return strings.Join(append(lines, "echo NONE"), "\n") + "\n"
}

// lspRunScript runs as the owner: the server fed from the input file, and
// a watchdog that ends it after 10 idle minutes.
func lspRunScript(spec lspSpec) string {
	cases := []string{}
	for index, candidate := range spec.Candidates {
		args := []string{}
		for _, value := range candidate.Args {
			if strings.Contains(value, "{data}") || strings.Contains(value, "{sock}") {
				args = append(args, `"`+strings.NewReplacer("{data}", "$L/data", "{sock}", "$L/dap.sock").Replace(value)+`"`)
			} else {
				args = append(args, shQuote(value))
			}
		}
		bridge := ""
		if candidate.Bridge {
			bridge = "B=1; "
		}
		cases = append(cases, "  "+strconv.Itoa(index)+") "+bridge+"set -- "+strings.Join(args, " ")+" ;;")
	}
	return strings.Join([]string{
		`L=$1; D=$2`,
		`cd "$D" || exit 1`,
		`echo $$ > "$L/pid"`,
		`C=$(cat "$L/cmd")`,
		`case "$(cat "$L/which")" in`,
		strings.Join(cases, "\n"),
		`  *) set -- ;;`,
		`esac`,
		`( while sleep 60; do if [ -n "$(find "$L/touch" -mmin +10 2>/dev/null)" ]; then echo idle > "$L/closed"; kill -TERM 0; fi; done ) > /dev/null 2>&1 &`,
		`if [ "$B" = 1 ]; then`,
		`  rm -f "$L/dap.sock"`,
		`  "$C" "$@" > "$L/err" 2>&1 &`,
		`  A=$!; i=0`,
		`  while [ $i -lt 150 ] && [ ! -S "$L/dap.sock" ] && kill -0 $A 2>/dev/null; do sleep 0.1 2>/dev/null || sleep 1; i=$((i+1)); done`,
		`  if [ ! -S "$L/dap.sock" ]; then echo 1 > "$L/exit"; kill -TERM 0; exit 1; fi`,
		`  if command -v python3 > /dev/null 2>&1; then`,
		`    tail -c +1 -f "$L/in" 2>/dev/null | python3 -u -c ` + shQuote(lspSocketBridge) + ` "$L/dap.sock" > "$L/out" 2>> "$L/err"`,
		`  else`,
		`    tail -c +1 -f "$L/in" 2>/dev/null | nc -U "$L/dap.sock" > "$L/out" 2>> "$L/err"`,
		`  fi`,
		`else`,
		`  tail -c +1 -f "$L/in" 2>/dev/null | "$C" "$@" > "$L/out" 2> "$L/err"`,
		`fi`,
		`echo $? > "$L/exit"`,
		`kill -TERM 0 2>/dev/null`,
	}, "\n") + "\n"
}

// lspSocketBridge carries stdin to a unix socket and the socket's answers to
// stdout (python3, which the hosts have; nc -U where it is missing).
const lspSocketBridge = `import os, socket, sys, threading
s = socket.socket(socket.AF_UNIX)
s.connect(sys.argv[1])
def up():
    while True:
        b = os.read(0, 65536)
        if not b:
            break
        s.sendall(b)
    try:
        s.shutdown(socket.SHUT_WR)
    except OSError:
        pass
threading.Thread(target=up, daemon=True).start()
while True:
    b = s.recv(65536)
    if not b:
        break
    os.write(1, b)
`

// lspStopLines end a server the folder still has running.
const lspStopLines = `if [ -s "$L/pid" ]; then P=$(cat "$L/pid"); if kill -0 "$P" 2>/dev/null; then G=$(ps -o pgid= -p "$P" 2>/dev/null | tr -d ' '); [ -n "$G" ] && kill -TERM -- "-$G" 2>/dev/null; kill -TERM "$P" 2>/dev/null; fi; fi
rm -f "$L/pid" "$L/in" "$L/out" "$L/err" "$L/exit" "$L/closed" "$L/cmd" "$L/which" "$L/dap.sock"`

func (h *hostLSP) start(ctx context.Context, d *Deps, w workspaceCall, spec lspSpec) (string, error) {
	l := h.dir(w)
	cwd := w.ws.Root
	if h.cwd != "" {
		cwd = h.cwd
	}
	chown := ""
	if owner := w.ws.Owner; owner != "" && owner != "root" && ownerName.MatchString(owner) {
		chown = "chown -R " + shQuote(owner) + " " + shQuote(strings.TrimRight(w.ws.Root, "/")+"/.server-panel/lsp") + " 2>/dev/null"
	}
	script := strings.Join([]string{
		"L=" + shQuote(l),
		lspStopLines,
		"mkdir -p \"$L\" && : > \"$L/in\" && : > \"$L/out\" && : > \"$L/err\" && touch \"$L/touch\" || { echo 'ERR 不能在工作区里建语言服务器目录'; exit 6; }",
		"printf %s " + shQuote(base64.StdEncoding.EncodeToString([]byte(lspFindScript(spec)))) + " | base64 -d > \"$L/find.sh\"",
		"printf %s " + shQuote(base64.StdEncoding.EncodeToString([]byte(lspRunScript(spec)))) + " | base64 -d > \"$L/run.sh\"",
		chown,
		"F=$(" + asOwner(w.ws.Owner, "sh "+shQuote(l+"/find.sh")+" "+shQuote(w.ws.Root)+" "+shQuote(l)) + " 2>/dev/null | sed -n 's/^FOUND //p' | head -n 1)",
		"[ -n \"$F\" ] || { echo MISSING; exit 0; }",
		"DET=; command -v setsid >/dev/null 2>&1 && DET=setsid",
		"$DET nohup " + asOwner(w.ws.Owner, "sh "+shQuote(l+"/run.sh")+" "+shQuote(l)+" "+shQuote(cwd)) + " > /dev/null 2>&1 < /dev/null &",
		"i=0; while [ $i -lt 20 ] && [ ! -s \"$L/pid\" ]; do sleep 0.3 2>/dev/null || sleep 1; i=$((i+1)); done",
		"if [ -s \"$L/pid\" ]; then echo \"STARTED $F\"; else echo 'ERR 语言服务器没有启动'; fi",
	}, "\n")
	output, _, err := d.runInWorkspace(ctx, w, script, 60*time.Second)
	if err != nil {
		return "", err
	}
	h.offset = 0
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "MISSING" {
			return "", lspMissing{spec}
		}
		if rest, ok := strings.CutPrefix(line, "STARTED "); ok {
			return path.Base(rest), nil
		}
	}
	return "", fmt.Errorf("语言服务器没有启动：%s", truncate(strings.TrimSpace(output), 300))
}

// lspWaitPattern is the grep -E pattern that ends a round on the host.
func lspWaitPattern(ids []int, methods []string) string {
	parts := []string{}
	if len(ids) > 0 {
		numbers := make([]string, len(ids))
		for index, id := range ids {
			numbers[index] = strconv.Itoa(id)
		}
		parts = append(parts, `"id": ?"?(`+strings.Join(numbers, "|")+`)"?[,} ]`)
	}
	if len(methods) > 0 {
		parts = append(parts, `"method": ?"(`+strings.Join(methods, "|")+`)"`)
	}
	return strings.Join(parts, "|")
}

func (h *hostLSP) exchange(ctx context.Context, d *Deps, w workspaceCall, x lspExchange) ([]byte, bool, string, error) {
	seconds := max(0, min(int(x.Timeout/time.Second), lspRoundSeconds))
	pattern := x.Pattern
	if pattern == "" {
		pattern = lspWaitPattern(x.IDs, x.Methods)
	}
	send := ":"
	if len(x.Send) > 0 {
		send = "printf %s " + shQuote(base64.StdEncoding.EncodeToString(x.Send)) + " | base64 -d >> \"$L/in\""
	}
	script := fmt.Sprintf(`L=%s
[ -s "$L/pid" ] || { echo MISSING; exit 0; }
P=$(cat "$L/pid"); OFF=%d; LIMIT=%d; MAX=%d
PAT=$(printf %%s %s | base64 -d)
%s
touch "$L/touch"
end=$(( $(date +%%s) + LIMIT )); alive=1
while :; do
  kill -0 "$P" 2>/dev/null || { alive=0; break; }
  [ -z "$PAT" ] && break
  tail -c +$((OFF+1)) "$L/out" 2>/dev/null | grep -qE -- "$PAT" && break
  [ "$(date +%%s)" -ge "$end" ] && break
  sleep 0.1 2>/dev/null || sleep 1
done
size=$(wc -c < "$L/out" | tr -d ' ')
echo "ALIVE $alive"
[ "$alive" = 0 ] && echo "ERRTAIL $(tail -c 600 "$L/err" 2>/dev/null | base64 | tr -d '\n')"
echo "DATA $(tail -c +$((OFF+1)) "$L/out" | head -c $MAX | base64 | tr -d '\n')"
`, shQuote(h.dir(w)), h.offset, seconds, lspReadLimit, shQuote(base64.StdEncoding.EncodeToString([]byte(pattern))), send)
	output, _, err := d.runInWorkspace(ctx, w, script, time.Duration(seconds+40)*time.Second)
	if err != nil {
		return nil, false, "", err
	}
	alive, tail := true, ""
	var data []byte
	for _, line := range strings.Split(output, "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "MISSING":
			return nil, false, "", nil
		case "ALIVE":
			alive = value == "1"
		case "ERRTAIL":
			raw, _ := base64.StdEncoding.DecodeString(value)
			tail = string(raw)
		case "DATA":
			data, _ = base64.StdEncoding.DecodeString(value)
		}
	}
	h.offset += int64(len(data))
	return data, alive, tail, nil
}

func (h *hostLSP) stop(ctx context.Context, d *Deps, w workspaceCall) error {
	_, _, err := d.runInWorkspace(ctx, w, "L="+shQuote(h.dir(w))+"\n"+lspStopLines+"\necho STOPPED", 20*time.Second)
	return err
}

// clientLSP runs the server on the user's computer (desktop/lsp.go).
type clientLSP struct{ lang string }

func (c *clientLSP) start(ctx context.Context, d *Deps, w workspaceCall, spec lspSpec) (string, error) {
	var out struct {
		Server  string `json:"server"`
		Missing bool   `json:"missing"`
	}
	if err := d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "lsp.start", map[string]any{"root": w.winRoot, "lang": c.lang, "candidates": spec.Candidates}, &out); err != nil {
		return "", err
	}
	if out.Missing {
		return "", lspMissing{spec}
	}
	return out.Server, nil
}

func (c *clientLSP) exchange(ctx context.Context, d *Deps, w workspaceCall, x lspExchange) ([]byte, bool, string, error) {
	var out struct {
		Data    string `json:"data"`
		Alive   bool   `json:"alive"`
		ErrTail string `json:"errTail"`
		Missing bool   `json:"missing"`
	}
	seconds := max(0, min(int(x.Timeout/time.Second), lspRoundSeconds))
	err := d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "lsp.exchange", map[string]any{"root": w.winRoot, "lang": c.lang, "data": base64.StdEncoding.EncodeToString(x.Send), "ids": x.IDs, "methods": x.Methods, "timeout": seconds}, &out)
	if err != nil || out.Missing {
		return nil, false, "", err
	}
	data, _ := base64.StdEncoding.DecodeString(out.Data)
	return data, out.Alive, out.ErrTail, nil
}

func (c *clientLSP) stop(ctx context.Context, d *Deps, w workspaceCall) error {
	return d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "lsp.stop", map[string]any{"root": w.winRoot, "lang": c.lang}, nil)
}

// ---- sessions ----

type lspDoc struct {
	version int
	digest  string
	content string
}

type lspSession struct {
	mu        sync.Mutex
	key       string
	spec      lspSpec
	transport lspTransport
	server    string
	onClient  bool
	root      string
	started   time.Time
	used      time.Time
	nextID    int
	pending   []byte
	outbox    []byte
	docs      map[string]*lspDoc
	diags     map[string][]lspDiagnostic
	published map[string]int
	caps      json.RawMessage
	dead      bool
}

var lspSessions = struct {
	sync.Mutex
	items map[string]*lspSession
}{items: map[string]*lspSession{}}

func lspKey(w workspaceCall, lang string) string { return w.ws.ID + "/" + lang }

// runningLSP is the workspace's server for lang when one is running.
func runningLSP(w workspaceCall, lang string) *lspSession {
	lspSessions.Lock()
	defer lspSessions.Unlock()
	s := lspSessions.items[lspKey(w, lang)]
	if s == nil || s.dead || time.Since(s.used) > lspIdle-time.Minute {
		return nil
	}
	return s
}

// lspSession is the workspace's server for spec, started when needed. The
// session comes back locked.
func (d *Deps) lspSession(ctx context.Context, w workspaceCall, spec lspSpec) (*lspSession, error) {
	key := lspKey(w, spec.Lang)
	lspSessions.Lock()
	s := lspSessions.items[key]
	lspSessions.Unlock()
	if s != nil {
		s.mu.Lock()
		if !s.dead && time.Since(s.used) < lspIdle-time.Minute {
			s.used = time.Now()
			return s, nil
		}
		s.mu.Unlock()
	}
	var transport lspTransport = &hostLSP{lang: spec.Lang}
	if w.onClient() {
		transport = &clientLSP{lang: spec.Lang}
	}
	server, err := transport.start(ctx, d, w, spec)
	if err != nil {
		return nil, err
	}
	s = &lspSession{key: key, spec: spec, transport: transport, server: server, onClient: w.onClient(), root: w.ws.Root, started: time.Now(), used: time.Now(), nextID: 1, docs: map[string]*lspDoc{}, diags: map[string][]lspDiagnostic{}, published: map[string]int{}}
	s.mu.Lock()
	rootPath := w.ws.Root
	if w.onClient() {
		rootPath = w.winRoot
	}
	params := map[string]any{
		"processId":        nil,
		"clientInfo":       map[string]any{"name": "server-panel"},
		"rootUri":          lspURI(w.ws.Root, w.onClient()),
		"rootPath":         rootPath,
		"workspaceFolders": []map[string]any{{"uri": lspURI(w.ws.Root, w.onClient()), "name": path.Base(w.ws.Root)}},
		"capabilities": map[string]any{
			"general":   map[string]any{"positionEncodings": []string{"utf-16"}},
			"workspace": map[string]any{"workspaceFolders": true, "configuration": false, "applyEdit": false, "symbol": map[string]any{}, "workspaceEdit": map[string]any{"documentChanges": true}},
			"textDocument": map[string]any{
				"synchronization":    map[string]any{"didSave": false},
				"hover":              map[string]any{"contentFormat": []string{"markdown", "plaintext"}},
				"definition":         map[string]any{"linkSupport": true},
				"references":         map[string]any{},
				"completion":         map[string]any{"completionItem": map[string]any{"snippetSupport": false, "documentationFormat": []string{"plaintext"}}, "contextSupport": true},
				"formatting":         map[string]any{},
				"documentSymbol":     map[string]any{"hierarchicalDocumentSymbolSupport": true},
				"rename":             map[string]any{"prepareSupport": false},
				"publishDiagnostics": map[string]any{"relatedInformation": false},
			},
			"window": map[string]any{"workDoneProgress": false},
		},
	}
	result, err := s.call(ctx, d, w, "initialize", params, lspInitTimeout)
	if err != nil {
		_ = transport.stop(context.WithoutCancel(ctx), d, w)
		s.mu.Unlock()
		return nil, fmt.Errorf("%s 启动后没有完成初始化：%w", server, err)
	}
	var init struct {
		Capabilities json.RawMessage `json:"capabilities"`
	}
	_ = json.Unmarshal(result, &init)
	s.caps = init.Capabilities
	s.outbox = append(s.outbox, lspNotify("initialized", map[string]any{})...)
	lspSessions.Lock()
	lspSessions.items[key] = s
	lspSessions.Unlock()
	return s, nil
}

// take reads what the server sent: answers, diagnostics, and requests to
// answer at the next round.
func (s *lspSession) take(data []byte, results map[int]lspMessage) {
	messages, rest := lspParse(append(s.pending, data...))
	s.pending = append([]byte(nil), rest...)
	for _, message := range messages {
		switch {
		case message.isResponse():
			if results != nil {
				results[message.intID()] = message
			}
		case message.isRequest():
			s.outbox = append(s.outbox, lspReply(message.ID, s.answer(message))...)
		case message.Method == "textDocument/publishDiagnostics":
			var params struct {
				URI         string          `json:"uri"`
				Diagnostics []lspDiagnostic `json:"diagnostics"`
			}
			if json.Unmarshal(message.Params, &params) == nil {
				if abs := lspPath(params.URI, s.onClient); abs != "" {
					s.diags[abs] = params.Diagnostics
					s.published[abs]++
				}
			}
		}
	}
}

// answer is the panel's answer to a server's request.
func (s *lspSession) answer(message lspMessage) any {
	switch message.Method {
	case "workspace/configuration":
		var params struct {
			Items []json.RawMessage `json:"items"`
		}
		_ = json.Unmarshal(message.Params, &params)
		return make([]any, len(params.Items))
	case "workspace/workspaceFolders":
		return []map[string]any{{"uri": lspURI(s.root, s.onClient), "name": path.Base(s.root)}}
	case "workspace/applyEdit":
		return map[string]any{"applied": false}
	case "window/showDocument":
		return map[string]any{"success": false}
	}
	return nil
}

// round sends the outbox (and extra) and reads what came back.
func (s *lspSession) round(ctx context.Context, d *Deps, w workspaceCall, extra []byte, ids []int, methods []string, timeout time.Duration, results map[int]lspMessage) error {
	send := append(s.outbox, extra...)
	s.outbox = nil
	data, alive, tail, err := s.transport.exchange(ctx, d, w, lspExchange{Send: send, IDs: ids, Methods: methods, Timeout: timeout})
	if err != nil {
		return err
	}
	s.take(data, results)
	s.used = time.Now()
	if !alive {
		s.dead = true
		if tail = strings.TrimSpace(maskSecrets(tail)); tail != "" {
			return fmt.Errorf("语言服务器 %s 退出了：%s", s.server, truncate(tail, 400))
		}
		return fmt.Errorf("语言服务器 %s 退出了", s.server)
	}
	return nil
}

// call sends a request and waits for its answer.
func (s *lspSession) call(ctx context.Context, d *Deps, w workspaceCall, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	id := s.nextID
	s.nextID++
	results := map[int]lspMessage{}
	deadline := time.Now().Add(timeout)
	extra := lspRequest(id, method, params)
	for {
		left := time.Until(deadline)
		if err := s.round(ctx, d, w, extra, []int{id}, serverAsks, left, results); err != nil {
			return nil, err
		}
		extra = nil
		if answer, ok := results[id]; ok {
			if answer.Error != nil {
				return nil, fmt.Errorf("%s：%s", s.server, truncate(answer.Error.Message, 400))
			}
			return answer.Result, nil
		}
		if time.Now().After(deadline) {
			s.outbox = append(s.outbox, lspNotify("$/cancelRequest", map[string]any{"id": id})...)
			return nil, fmt.Errorf("语言服务器 %s 在 %d 秒内没有回答（可能还在建立索引）；稍后再试，或改用 code_grep", s.server, int(timeout/time.Second))
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
}

// sync makes the server see the file as it is now; it returns the content.
func (s *lspSession) sync(ctx context.Context, d *Deps, w workspaceCall, abs, languageID string) (string, bool, error) {
	state, err := d.readWorkspaceFile(ctx, w, abs)
	if err != nil {
		return "", false, err
	}
	if state.isDir {
		return "", false, errors.New("这是目录，不是文件")
	}
	if !state.exists {
		return "", false, errNoSuchFile
	}
	if isBinary(state.data) {
		return "", false, errBinaryFile
	}
	content := string(state.data)
	uri := lspURI(abs, s.onClient)
	doc := s.docs[abs]
	switch {
	case doc == nil:
		s.docs[abs] = &lspDoc{version: 1, digest: state.digest, content: content}
		s.outbox = append(s.outbox, lspNotify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": languageID, "version": 1, "text": content}})...)
		return content, true, nil
	case doc.digest != state.digest:
		doc.version++
		doc.digest, doc.content = state.digest, content
		s.outbox = append(s.outbox, lspNotify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uri, "version": doc.version}, "contentChanges": []map[string]any{{"text": content}}})...)
		return content, true, nil
	}
	return content, false, nil
}

// waitDiagnostics waits until the server published the file's problems
// after the count seen.
func (s *lspSession) waitDiagnostics(ctx context.Context, d *Deps, w workspaceCall, abs string, seen int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if s.published[abs] > seen {
			// Servers often publish twice (syntax, then types): take a
			// short second look.
			_ = s.round(ctx, d, w, nil, nil, []string{"textDocument/publishDiagnostics"}, time.Second, nil)
			return true
		}
		left := time.Until(deadline)
		if left <= 0 || ctx.Err() != nil {
			return false
		}
		if err := s.round(ctx, d, w, nil, nil, []string{"textDocument/publishDiagnostics"}, left, nil); err != nil {
			return false
		}
	}
}

// stopLSP ends the workspace's servers (the workspace was removed).
func (d *Deps) stopLSP(ctx context.Context, w workspaceCall) {
	lspSessions.Lock()
	sessions := []*lspSession{}
	for key, s := range lspSessions.items {
		if strings.HasPrefix(key, w.ws.ID+"/") {
			sessions = append(sessions, s)
			delete(lspSessions.items, key)
		}
	}
	lspSessions.Unlock()
	for _, s := range sessions {
		s.mu.Lock()
		s.dead = true
		_ = s.transport.stop(ctx, d, w)
		s.mu.Unlock()
	}
}

// lspStatus lists the workspace's running servers.
func lspStatus(w workspaceCall) []map[string]any {
	lspSessions.Lock()
	defer lspSessions.Unlock()
	out := []map[string]any{}
	for key, s := range lspSessions.items {
		if !strings.HasPrefix(key, w.ws.ID+"/") || s.dead || time.Since(s.used) > lspIdle {
			continue
		}
		out = append(out, map[string]any{"language": s.spec.Lang, "server": s.server, "since": s.started.Unix(), "idleSeconds": int(time.Since(s.used).Seconds())})
	}
	return out
}

// lspYoung: a server this new may still be indexing.
func (s *lspSession) young() bool { return time.Since(s.started) < 90*time.Second }

// lspAvailability is a tool's answer when the language has no server
// installed: what to install, and what to use meanwhile.
func lspAvailability(err error) (map[string]any, bool) {
	var missing lspMissing
	if errors.As(err, &missing) {
		return map[string]any{"available": false, "reason": missing.Error(), "install": missing.spec.Install, "hint": "只用已经装好的语言服务器。要安装时先问用户，用 run_command 运行上面的安装命令（需要用户确认）；现在先用 code_find_def / code_grep / code_outline"}, true
	}
	return nil, false
}
