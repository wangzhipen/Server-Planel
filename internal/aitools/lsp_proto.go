package aitools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// The language-server protocol (DA8) as the panel speaks it: framed
// JSON-RPC messages, file URIs, UTF-16 positions, and the answers turned
// into what a tool returns. The transports (a host, the user's computer)
// only carry bytes; everything here is the same for both.

type lspMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *lspError       `json:"error,omitempty"`
}

type lspError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// isResponse: an answer to one of the panel's requests.
func (m lspMessage) isResponse() bool { return len(m.ID) > 0 && m.Method == "" }

// isRequest: the server asks the panel something and waits for an answer.
func (m lspMessage) isRequest() bool { return len(m.ID) > 0 && m.Method != "" }

func (m lspMessage) intID() int {
	id, err := strconv.Atoi(strings.Trim(string(m.ID), `"`))
	if err != nil {
		return -1
	}
	return id
}

// lspFrame is one message with its Content-Length header.
func lspFrame(message any) []byte {
	body, _ := json.Marshal(message)
	return append([]byte("Content-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"), body...)
}

func lspRequest(id int, method string, params any) []byte {
	return lspFrame(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

func lspNotify(method string, params any) []byte {
	return lspFrame(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// lspReply answers a request the server sent.
func lspReply(id json.RawMessage, result any) []byte {
	return lspFrame(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// lspParse takes the whole messages off the front of buffer; what is left
// is the start of a message still on its way.
func lspParse(buffer []byte) ([]lspMessage, []byte) {
	messages := []lspMessage{}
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
			// Not a header (a server printing to its output): skip the line.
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
		var message lspMessage
		if json.Unmarshal(buffer[start:start+length], &message) == nil {
			messages = append(messages, message)
		}
		buffer = buffer[start+length:]
	}
}

// ---- files and URIs ----

var (
	msysDrive    = regexp.MustCompile(`^/([a-zA-Z])(/|$)`)
	uriDrive     = regexp.MustCompile(`^/([a-zA-Z]):(/|$)`)
	lspWordChars = regexp.MustCompile(`[\p{L}\p{N}_$]`)
)

// lspURI names a workspace file (as the tools name it: /srv/app/x.go, or
// /d/code/shop/x.go for a folder on the user's computer) the way the
// language server knows it.
func lspURI(abs string, onClient bool) string {
	p := abs
	if onClient {
		if match := msysDrive.FindStringSubmatch(p); match != nil {
			p = "/" + strings.ToUpper(match[1]) + ":" + p[2:]
			if !strings.Contains(p[3:], "/") && len(p) == 3 {
				p += "/"
			}
		}
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// lspPath is the workspace path for a URI the server sent.
func lspPath(uri string, onClient bool) string {
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Scheme != "file" {
		return ""
	}
	p := parsed.Path
	if onClient {
		p = strings.ReplaceAll(p, `\`, "/")
		if match := uriDrive.FindStringSubmatch(p); match != nil {
			p = "/" + strings.ToLower(match[1]) + p[3:]
		}
	}
	return path.Clean(p)
}

// ---- positions ----

type lspPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type lspRange struct {
	Start lspPosition `json:"start"`
	End   lspPosition `json:"end"`
}

type lspLocation struct {
	URI   string   `json:"uri"`
	Range lspRange `json:"range"`
	// LocationLink
	TargetURI            string   `json:"targetUri"`
	TargetSelectionRange lspRange `json:"targetSelectionRange"`
}

func (l lspLocation) target() (string, lspRange) {
	if l.TargetURI != "" {
		return l.TargetURI, l.TargetSelectionRange
	}
	return l.URI, l.Range
}

// utf16Column is the UTF-16 offset of the rune column (0-based) in line.
func utf16Column(line string, runes int) int {
	count := 0
	for index, r := range []rune(line) {
		if index >= runes {
			break
		}
		count += len(utf16.Encode([]rune{r}))
	}
	return count
}

// runeColumn turns a UTF-16 offset back into a rune column (0-based).
func runeColumn(line string, units int) int {
	count, column := 0, 0
	for _, r := range line {
		if count >= units {
			break
		}
		count += len(utf16.Encode([]rune{r}))
		column++
	}
	return column
}

// symbolColumn finds where symbol starts on line, as a whole word when it
// can; -1 when it is not there.
func symbolColumn(line, symbol string) int {
	if symbol == "" {
		return -1
	}
	from := 0
	first := -1
	for {
		index := strings.Index(line[from:], symbol)
		if index < 0 {
			break
		}
		at := from + index
		if first < 0 {
			first = at
		}
		before, _ := utf8.DecodeLastRuneInString(line[:at])
		after, _ := utf8.DecodeRuneInString(line[at+len(symbol):])
		if (at == 0 || !lspWordChars.MatchString(string(before))) && (at+len(symbol) == len(line) || !lspWordChars.MatchString(string(after))) {
			return utf8.RuneCountInString(line[:at])
		}
		from = at + len(symbol)
	}
	if first < 0 {
		return -1
	}
	return utf8.RuneCountInString(line[:first])
}

// lspPositionIn resolves the tool's line (1-based) and symbol or column
// (1-based, in characters) in content.
func lspPositionIn(content string, line int, symbol string, column int) (lspPosition, error) {
	lines := strings.Split(content, "\n")
	if line < 1 || line > len(lines) {
		return lspPosition{}, fmt.Errorf("第 %d 行不存在（文件共 %d 行）", line, len(lines))
	}
	text := strings.TrimRight(lines[line-1], "\r")
	runes := -1
	switch {
	case symbol != "":
		runes = symbolColumn(text, symbol)
		if runes < 0 {
			return lspPosition{}, fmt.Errorf("第 %d 行里没有 %q；这一行是：%s", line, symbol, truncate(strings.TrimSpace(text), 200))
		}
	case column > 0:
		runes = min(column-1, utf8.RuneCountInString(text))
	default:
		return lspPosition{}, errLSPWhere
	}
	return lspPosition{Line: line - 1, Character: utf16Column(text, runes)}, nil
}

// ---- answers ----

// lspPlace is one place in the code as a tool returns it.
type lspPlace struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Text   string `json:"text,omitempty"`
	abs    string
}

func lspLocations(raw json.RawMessage) []lspLocation {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var many []lspLocation
	if json.Unmarshal(raw, &many) == nil {
		return many
	}
	var one lspLocation
	if json.Unmarshal(raw, &one) == nil && (one.URI != "" || one.TargetURI != "") {
		return []lspLocation{one}
	}
	return nil
}

// lspPlaces turns locations into places inside root (others are named but
// not followed: a library's source).
func lspPlaces(locations []lspLocation, root string, onClient bool) (inside []lspPlace, outside []string) {
	seen := map[string]bool{}
	for _, location := range locations {
		uri, where := location.target()
		abs := lspPath(uri, onClient)
		if abs == "" {
			continue
		}
		key := abs + ":" + strconv.Itoa(where.Start.Line) + ":" + strconv.Itoa(where.Start.Character)
		if seen[key] {
			continue
		}
		seen[key] = true
		if abs != root && !strings.HasPrefix(abs, strings.TrimRight(root, "/")+"/") {
			outside = append(outside, fmt.Sprintf("%s:%d", abs, where.Start.Line+1))
			continue
		}
		inside = append(inside, lspPlace{Path: relPath(root, abs), Line: where.Start.Line + 1, Column: where.Start.Character + 1, abs: abs})
	}
	sort.SliceStable(inside, func(i, j int) bool {
		if inside[i].Path != inside[j].Path {
			return inside[i].Path < inside[j].Path
		}
		return inside[i].Line < inside[j].Line
	})
	return inside, outside
}

// lspHoverText is the hover's contents as plain text.
func lspHoverText(raw json.RawMessage) string {
	var hover struct {
		Contents json.RawMessage `json:"contents"`
	}
	if json.Unmarshal(raw, &hover) != nil || len(hover.Contents) == 0 {
		return ""
	}
	var markup struct {
		Kind     string `json:"kind"`
		Value    string `json:"value"`
		Language string `json:"language"`
	}
	var text string
	if json.Unmarshal(hover.Contents, &text) == nil {
		return strings.TrimSpace(text)
	}
	if json.Unmarshal(hover.Contents, &markup) == nil && markup.Value != "" {
		if markup.Language != "" {
			return "```" + markup.Language + "\n" + markup.Value + "\n```"
		}
		return strings.TrimSpace(markup.Value)
	}
	var parts []json.RawMessage
	if json.Unmarshal(hover.Contents, &parts) == nil {
		out := []string{}
		for _, part := range parts {
			if one := lspHoverText(json.RawMessage(`{"contents":` + string(part) + `}`)); one != "" {
				out = append(out, one)
			}
		}
		return strings.Join(out, "\n\n")
	}
	return ""
}

var lspSymbolKinds = []string{"", "file", "module", "namespace", "package", "class", "method", "property", "field", "constructor", "enum", "interface", "function", "variable", "constant", "string", "number", "boolean", "array", "object", "key", "null", "enumMember", "struct", "event", "operator", "typeParameter"}

func lspKindName(kind int) string {
	if kind > 0 && kind < len(lspSymbolKinds) {
		return lspSymbolKinds[kind]
	}
	return "symbol"
}

type lspSymbolRow struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Path      string `json:"path,omitempty"`
	Line      int    `json:"line"`
	Container string `json:"container,omitempty"`
	Detail    string `json:"detail,omitempty"`
	Depth     int    `json:"depth,omitempty"`
}

type lspDocumentSymbol struct {
	Name           string              `json:"name"`
	Detail         string              `json:"detail"`
	Kind           int                 `json:"kind"`
	Range          lspRange            `json:"range"`
	SelectionRange lspRange            `json:"selectionRange"`
	Children       []lspDocumentSymbol `json:"children"`
	// SymbolInformation
	Location      *lspLocation `json:"location"`
	ContainerName string       `json:"containerName"`
}

// lspSymbols flattens a document's or the workspace's symbols.
func lspSymbols(raw json.RawMessage, root string, onClient bool, limit int) ([]lspSymbolRow, bool) {
	var symbols []lspDocumentSymbol
	if json.Unmarshal(raw, &symbols) != nil {
		return nil, false
	}
	rows := []lspSymbolRow{}
	more := false
	var walk func(items []lspDocumentSymbol, depth int, container string)
	walk = func(items []lspDocumentSymbol, depth int, container string) {
		for _, item := range items {
			if len(rows) >= limit {
				more = true
				return
			}
			row := lspSymbolRow{Name: item.Name, Kind: lspKindName(item.Kind), Detail: truncate(item.Detail, 120), Depth: depth, Container: container}
			if item.Location != nil {
				uri, where := item.Location.target()
				abs := lspPath(uri, onClient)
				if abs != "" && abs != root && !strings.HasPrefix(abs, strings.TrimRight(root, "/")+"/") {
					continue // a library's symbol
				}
				row.Path, row.Line, row.Container = relPath(root, abs), where.Start.Line+1, item.ContainerName
			} else {
				row.Line = item.SelectionRange.Start.Line + 1
			}
			rows = append(rows, row)
			walk(item.Children, depth+1, item.Name)
		}
	}
	walk(symbols, 0, "")
	return rows, more
}

type lspDiagnostic struct {
	Range    lspRange        `json:"range"`
	Severity int             `json:"severity"`
	Code     json.RawMessage `json:"code"`
	Source   string          `json:"source"`
	Message  string          `json:"message"`
}

type lspProblem struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Source   string `json:"source,omitempty"`
	Code     string `json:"code,omitempty"`
}

func lspSeverity(value int) string {
	switch value {
	case 1:
		return "error"
	case 2:
		return "warning"
	case 3:
		return "info"
	default:
		return "hint"
	}
}

func lspProblems(rel string, diagnostics []lspDiagnostic, worstFirst bool) []lspProblem {
	out := make([]lspProblem, 0, len(diagnostics))
	for _, item := range diagnostics {
		code := strings.Trim(string(item.Code), `"`)
		if code == "null" {
			code = ""
		}
		out = append(out, lspProblem{Path: rel, Line: item.Range.Start.Line + 1, Column: item.Range.Start.Character + 1, Severity: lspSeverity(item.Severity), Message: truncate(item.Message, 500), Source: item.Source, Code: code})
	}
	if worstFirst {
		rank := map[string]int{"error": 0, "warning": 1, "info": 2, "hint": 3}
		sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Severity] < rank[out[j].Severity] })
	}
	return out
}

// lspNewErrors: the errors in after that were not in before (by message and
// code: a line moving does not make an error new).
func lspNewErrors(before, after []lspDiagnostic) []lspDiagnostic {
	known := map[string]int{}
	key := func(item lspDiagnostic) string { return item.Message + "\x00" + string(item.Code) }
	for _, item := range before {
		if item.Severity == 1 || item.Severity == 0 {
			known[key(item)]++
		}
	}
	out := []lspDiagnostic{}
	for _, item := range after {
		if item.Severity != 1 && item.Severity != 0 {
			continue
		}
		if known[key(item)] > 0 {
			known[key(item)]--
			continue
		}
		out = append(out, item)
	}
	return out
}

// ---- edits (rename) ----

type lspTextEdit struct {
	Range   lspRange `json:"range"`
	NewText string   `json:"newText"`
}

// lspWorkspaceEdit is a rename's answer: the edits per file.
func lspWorkspaceEdit(raw json.RawMessage, onClient bool) (map[string][]lspTextEdit, error) {
	var edit struct {
		Changes         map[string][]lspTextEdit `json:"changes"`
		DocumentChanges []json.RawMessage        `json:"documentChanges"`
	}
	if err := json.Unmarshal(raw, &edit); err != nil {
		return nil, err
	}
	out := map[string][]lspTextEdit{}
	for uri, edits := range edit.Changes {
		if abs := lspPath(uri, onClient); abs != "" {
			out[abs] = append(out[abs], edits...)
		}
	}
	for _, change := range edit.DocumentChanges {
		var document struct {
			Kind         string `json:"kind"`
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Edits []lspTextEdit `json:"edits"`
		}
		if json.Unmarshal(change, &document) != nil {
			continue
		}
		if document.Kind != "" {
			return nil, errLSPFileOps
		}
		if abs := lspPath(document.TextDocument.URI, onClient); abs != "" {
			out[abs] = append(out[abs], document.Edits...)
		}
	}
	return out, nil
}

// lspOffset is the byte offset of a position in content.
func lspOffset(content string, position lspPosition) int {
	offset := 0
	for line := 0; line < position.Line; line++ {
		next := strings.IndexByte(content[offset:], '\n')
		if next < 0 {
			return len(content)
		}
		offset += next + 1
	}
	end := strings.IndexByte(content[offset:], '\n')
	text := content[offset:]
	if end >= 0 {
		text = content[offset : offset+end]
	}
	return offset + len(string([]rune(text)[:min(runeColumn(text, position.Character), utf8.RuneCountInString(text))]))
}

// lspApplyEdits applies a file's edits (from the end, so offsets hold).
func lspApplyEdits(content string, edits []lspTextEdit) (string, error) {
	type span struct {
		start, end int
		text       string
	}
	spans := make([]span, 0, len(edits))
	for _, edit := range edits {
		start, end := lspOffset(content, edit.Range.Start), lspOffset(content, edit.Range.End)
		if end < start {
			return "", errLSPBadEdit
		}
		spans = append(spans, span{start, end, edit.NewText})
	}
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].start > spans[j].start })
	for index := 1; index < len(spans); index++ {
		if spans[index].end > spans[index-1].start {
			return "", errLSPBadEdit
		}
	}
	for _, s := range spans {
		content = content[:s.start] + s.text + content[s.end:]
	}
	return content, nil
}
