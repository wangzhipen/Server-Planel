package aitools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// The lsp_* tools (DA8): exact definitions, references, types and
// problems from the language's own server, and a rename that changes every
// use. They take a place in the code as a file, a line and the name on that
// line.

func (d *Deps) lspTools() []ai.LocalTool {
	where := func(extra map[string]any, required ...string) map[string]any {
		properties := map[string]any{"path": str("相对工作区根的文件"), "line": integer("行号，从 1 开始"), "symbol": str("这一行里要查的名字（推荐：比 column 可靠）"), "column": integer("列号，从 1 开始（不给 symbol 时用）")}
		for key, value := range extra {
			properties[key] = value
		}
		return wsParams(properties, append([]string{"path", "line"}, required...)...)
	}
	return []ai.LocalTool{
		{Name: "lsp_definition", ReadOnly: true, Description: "用语言服务器（gopls、typescript-language-server、pyright、rust-analyzer、clangd、jdtls）精确找到某处名字的定义：给文件、行号和这一行里的名字。比 code_find_def 准（区分同名的不同东西、跟到别的包）。没装语言服务器时自动改用 grep。", Parameters: where(nil), Run: d.lspDefinition},
		{Name: "lsp_references", ReadOnly: true, Description: "用语言服务器列出某个名字被用到的所有位置（最多 100 处，带那一行的代码）。改函数签名、删字段前先查。", Parameters: where(map[string]any{"includeDeclaration": map[string]any{"type": "boolean", "description": "把定义本身也算上，默认 true"}}), Run: d.lspReferences},
		{Name: "lsp_hover", ReadOnly: true, Description: "用语言服务器看某个名字的类型、签名和文档注释。", Parameters: where(nil), Run: d.lspHover},
		{Name: "lsp_symbols", ReadOnly: true, Description: "用语言服务器列出符号：给 path 列出这个文件里的函数、类型、字段（带层级和行号）；给 query（和 path 指明语言的任一文件）在整个工作区里按名字找符号。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的文件；查整个工作区时给同一语言的任一文件"), "query": str("在整个工作区里按名字找（不给时列 path 这个文件的符号）")}, "path"), Run: d.lspSymbolsTool},
		{Name: "lsp_diagnostics", ReadOnly: true, Description: "用语言服务器检查文件里的错误和警告（编译错误、类型错误、未定义的名字）。给 path 查这个文件；all=true 列出这个语言服务器已经报过的全部文件的问题。改完代码后用它确认没有引入错误。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的文件"), "all": map[string]any{"type": "boolean", "description": "列出已知的全部问题，不只这个文件"}}, "path"), Run: d.lspDiagnosticsTool},
		{Name: "lsp_rename", Risk: "L2", ConfirmWhen: d.askForCodeChange, Description: "用语言服务器把某个名字（变量、函数、类型、字段）改成新名字，所有用到它的文件一起改。每个文件改前存快照，可用 ws_revert 撤销；审阅模式下放进待审区。", Parameters: where(map[string]any{"newName": str("新名字")}, "newName"), Summary: func(arguments map[string]any) string {
			return "重命名：" + arg(arguments, "symbol") + " → " + arg(arguments, "newName") + "（" + arg(arguments, "path") + "）"
		}, Prepare: d.prepareLSPRename, Run: d.lspRename},
	}
}

// lspTarget is a tool's file with the workspace's server for it, locked.
type lspTarget struct {
	w          workspaceCall
	s          *lspSession
	abs, rel   string
	uri        string
	languageID string
	content    string
}

func (t lspTarget) release() {
	if t.s != nil {
		t.s.mu.Unlock()
	}
}

// lspOpen resolves the call's file and its server, the file synced.
func (d *Deps) lspOpen(ctx context.Context, call ai.LocalCall, change bool) (lspTarget, error) {
	var w workspaceCall
	var err error
	if change {
		w, err = d.changeWorkspace(ctx, call)
	} else {
		w, err = d.workspace(ctx, call)
	}
	if err != nil {
		return lspTarget{}, err
	}
	abs, err := w.target("path")
	if err != nil {
		return lspTarget{}, err
	}
	if abs == w.ws.Root {
		return lspTarget{}, errors.New("需要文件路径")
	}
	if err := d.checkReadable(call, w.ws.HostID, abs); err != nil {
		return lspTarget{}, err
	}
	spec, languageID, ok := lspSpecFor(abs)
	if !ok {
		return lspTarget{w: w}, errLSPNoLang
	}
	// Starting a server runs the project's toolchain there (build scripts,
	// plugins): it needs what running a command needs. A running one only
	// needs reading.
	if !change && runningLSP(w, spec.Lang) == nil {
		if _, err := d.changeWorkspace(ctx, call); err != nil {
			return lspTarget{w: w}, fmt.Errorf("启动语言服务器会在工作区里运行项目的工具链，需要这台主机的管理权限：%w", err)
		}
	}
	s, err := d.lspSession(ctx, w, spec)
	if err != nil {
		return lspTarget{w: w}, err
	}
	t := lspTarget{w: w, s: s, abs: abs, rel: relPath(w.ws.Root, abs), uri: lspURI(abs, w.onClient()), languageID: languageID}
	t.content, _, err = s.sync(ctx, d, w, abs, languageID)
	if err != nil {
		t.release()
		return lspTarget{}, err
	}
	return t, nil
}

func (t lspTarget) position(call ai.LocalCall) (map[string]any, error) {
	position, err := lspPositionIn(t.content, intArg(call.Arguments, "line", 0, 0, 1<<30), arg(call.Arguments, "symbol"), intArg(call.Arguments, "column", 0, 0, 1<<20))
	if err != nil {
		return nil, err
	}
	return map[string]any{"textDocument": map[string]any{"uri": t.uri}, "position": position}, nil
}

// lspFallback answers with grep when the language has no server.
func (d *Deps) lspFallback(ctx context.Context, call ai.LocalCall, err error) (any, error) {
	missing, ok := lspAvailability(err)
	if !ok && !errors.Is(err, errLSPNoLang) {
		return nil, err
	}
	if !ok {
		missing = map[string]any{"available": false, "reason": err.Error()}
	}
	symbol := arg(call.Arguments, "symbol")
	if codeSymbol.MatchString(symbol) {
		found, grepErr := d.codeFindDef(ctx, ai.LocalCall{UserID: call.UserID, Role: call.Role, HostID: call.HostID, Arguments: map[string]any{"symbol": symbol, "workspaceId": arg(call.Arguments, "workspaceId")}})
		if grepErr == nil {
			missing["fallback"] = "grep（按文本找，可能混进同名的别的东西）"
			missing["grep"] = found
		}
	}
	return missing, nil
}

// lspSnippets adds each place's line of code (one script for all).
func (d *Deps) lspSnippets(ctx context.Context, w workspaceCall, places []lspPlace) {
	count := min(len(places), lspSnippetPlaces)
	if count == 0 {
		return
	}
	lines := []string{}
	for index := 0; index < count; index++ {
		lines = append(lines, "echo '== "+strconv.Itoa(index)+"'", "sed -n '"+strconv.Itoa(places[index].Line)+"p' -- "+shQuote(places[index].abs)+" 2>/dev/null | cut -c1-240")
	}
	output, _, err := d.runInWorkspace(ctx, w, strings.Join(lines, "\n"), 30*time.Second)
	if err != nil {
		return
	}
	sections := splitSections(output)
	for index := 0; index < count; index++ {
		places[index].Text = strings.TrimSpace(maskSecrets(sections[strconv.Itoa(index)]))
	}
}

func (d *Deps) lspPlacesAnswer(ctx context.Context, t lspTarget, raw json.RawMessage, what string) map[string]any {
	inside, outside := lspPlaces(lspLocations(raw), t.w.ws.Root, t.w.onClient())
	more := len(inside) > lspMaxPlaces
	if more {
		inside = inside[:lspMaxPlaces]
	}
	d.lspSnippets(ctx, t.w, inside)
	answer := map[string]any{"server": t.s.server, what: inside, "count": len(inside)}
	if more {
		answer["truncated"] = true
	}
	if len(outside) > 0 {
		if len(outside) > 10 {
			outside = outside[:10]
		}
		answer["outsideWorkspace"] = outside
	}
	if len(inside) == 0 && len(outside) == 0 && t.s.young() {
		answer["note"] = "语言服务器刚启动，可能还在建立索引；过半分钟再试一次，或先用 code_find_def"
	}
	return answer
}

func (d *Deps) lspPositionCall(ctx context.Context, call ai.LocalCall, method string, extra map[string]any) (lspTarget, json.RawMessage, error) {
	t, err := d.lspOpen(ctx, call, false)
	if err != nil {
		return t, nil, err
	}
	params, err := t.position(call)
	if err != nil {
		t.release()
		return lspTarget{}, nil, err
	}
	for key, value := range extra {
		params[key] = value
	}
	raw, err := t.s.call(ctx, d, t.w, method, params, lspCallTimeout)
	if err != nil {
		t.release()
		return lspTarget{}, nil, err
	}
	return t, raw, nil
}

func (d *Deps) lspDefinition(ctx context.Context, call ai.LocalCall) (any, error) {
	t, raw, err := d.lspPositionCall(ctx, call, "textDocument/definition", nil)
	if err != nil {
		return d.lspFallback(ctx, call, err)
	}
	defer t.release()
	return d.lspPlacesAnswer(ctx, t, raw, "definitions"), nil
}

func (d *Deps) lspReferences(ctx context.Context, call ai.LocalCall) (any, error) {
	include := true
	if value, ok := call.Arguments["includeDeclaration"].(bool); ok {
		include = value
	}
	t, raw, err := d.lspPositionCall(ctx, call, "textDocument/references", map[string]any{"context": map[string]any{"includeDeclaration": include}})
	if err != nil {
		return d.lspFallback(ctx, call, err)
	}
	defer t.release()
	return d.lspPlacesAnswer(ctx, t, raw, "references"), nil
}

func (d *Deps) lspHover(ctx context.Context, call ai.LocalCall) (any, error) {
	t, raw, err := d.lspPositionCall(ctx, call, "textDocument/hover", nil)
	if err != nil {
		if answer, ok := lspAvailability(err); ok {
			return answer, nil
		}
		return nil, err
	}
	defer t.release()
	text := lspHoverText(raw)
	if text == "" {
		text = "（这里没有类型或文档信息）"
	}
	return map[string]any{"server": t.s.server, "hover": truncate(text, 6000)}, nil
}

func (d *Deps) lspSymbolsTool(ctx context.Context, call ai.LocalCall) (any, error) {
	t, err := d.lspOpen(ctx, call, false)
	if err != nil {
		if answer, ok := lspAvailability(err); ok {
			if outline, outlineErr := d.codeOutline(ctx, call); outlineErr == nil {
				answer["fallback"] = "outline（按文本找的定义）"
				answer["outline"] = outline
			}
			return answer, nil
		}
		return nil, err
	}
	defer t.release()
	query := strings.TrimSpace(arg(call.Arguments, "query"))
	if query != "" {
		raw, err := t.s.call(ctx, d, t.w, "workspace/symbol", map[string]any{"query": query}, lspCallTimeout)
		if err != nil {
			return nil, err
		}
		rows, more := lspSymbols(raw, t.w.ws.Root, t.w.onClient(), lspMaxPlaces)
		answer := map[string]any{"server": t.s.server, "query": query, "symbols": rows, "count": len(rows)}
		if more {
			answer["truncated"] = true
		}
		if len(rows) == 0 && t.s.young() {
			answer["note"] = "语言服务器刚启动，可能还在建立索引；过半分钟再试一次"
		}
		return answer, nil
	}
	raw, err := t.s.call(ctx, d, t.w, "textDocument/documentSymbol", map[string]any{"textDocument": map[string]any{"uri": t.uri}}, lspCallTimeout)
	if err != nil {
		return nil, err
	}
	rows, more := lspSymbols(raw, t.w.ws.Root, t.w.onClient(), 400)
	answer := map[string]any{"server": t.s.server, "path": t.rel, "symbols": rows, "count": len(rows)}
	if more {
		answer["truncated"] = true
	}
	return answer, nil
}

func (d *Deps) lspDiagnosticsTool(ctx context.Context, call ai.LocalCall) (any, error) {
	t, err := d.lspOpen(ctx, call, false)
	if err != nil {
		if answer, ok := lspAvailability(err); ok {
			return answer, nil
		}
		return nil, err
	}
	defer t.release()
	seen := t.s.published[t.abs]
	_, known := t.s.diags[t.abs]
	// A file just opened or changed gets its problems after a moment.
	if !known || len(t.s.outbox) > 0 {
		t.s.waitDiagnostics(ctx, d, t.w, t.abs, seen, 8*time.Second)
	}
	answer := map[string]any{"server": t.s.server, "path": t.rel}
	problems := lspProblems(t.rel, t.s.diags[t.abs], true)
	if all, _ := call.Arguments["all"].(bool); all {
		problems = []lspProblem{}
		files := make([]string, 0, len(t.s.diags))
		for abs := range t.s.diags {
			files = append(files, abs)
		}
		sort.Strings(files)
		for _, abs := range files {
			problems = append(problems, lspProblems(relPath(t.w.ws.Root, abs), t.s.diags[abs], false)...)
		}
		rank := map[string]int{"error": 0, "warning": 1, "info": 2, "hint": 3}
		sort.SliceStable(problems, func(i, j int) bool { return rank[problems[i].Severity] < rank[problems[j].Severity] })
		answer["path"] = "（全部已知）"
	}
	counts := map[string]int{}
	for _, problem := range problems {
		counts[problem.Severity]++
	}
	if len(problems) > 200 {
		problems = problems[:200]
		answer["truncated"] = true
	}
	answer["problems"], answer["errors"], answer["warnings"] = problems, counts["error"], counts["warning"]
	if _, ok := t.s.diags[t.abs]; !ok {
		answer["note"] = "语言服务器还没有报告这个文件（可能还在建立索引）；过一会儿再查"
	}
	return answer, nil
}

// ---- rename ----

type lspRenamePlan struct {
	files []codeEditPlan
	edits int
}

func (d *Deps) planLSPRename(ctx context.Context, call ai.LocalCall) (lspRenamePlan, error) {
	newName := strings.TrimSpace(arg(call.Arguments, "newName"))
	if newName == "" || len(newName) > 200 || strings.ContainsAny(newName, "\r\n") {
		return lspRenamePlan{}, errors.New("newName 要是一个名字")
	}
	t, err := d.lspOpen(ctx, call, true)
	if err != nil {
		if missing, ok := lspAvailability(err); ok {
			return lspRenamePlan{}, fmt.Errorf("%s；重命名需要语言服务器。安装：%s", missing["reason"], missing["install"])
		}
		return lspRenamePlan{}, err
	}
	defer t.release()
	params, err := t.position(call)
	if err != nil {
		return lspRenamePlan{}, err
	}
	params["newName"] = newName
	raw, err := t.s.call(ctx, d, t.w, "textDocument/rename", params, lspCallTimeout)
	if err != nil {
		return lspRenamePlan{}, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return lspRenamePlan{}, errors.New("语言服务器说这里不能重命名（不是一个名字，或是库里的东西）")
	}
	changes, err := lspWorkspaceEdit(raw, t.w.onClient())
	if err != nil {
		return lspRenamePlan{}, err
	}
	if len(changes) > 200 {
		return lspRenamePlan{}, fmt.Errorf("这次重命名要改 %d 个文件，太多了；请分步改", len(changes))
	}
	files := make([]string, 0, len(changes))
	for abs := range changes {
		files = append(files, abs)
	}
	sort.Strings(files)
	plan := lspRenamePlan{}
	for _, abs := range files {
		if abs != t.w.ws.Root && !strings.HasPrefix(abs, strings.TrimRight(t.w.ws.Root, "/")+"/") {
			return lspRenamePlan{}, fmt.Errorf("重命名会改到工作区外的文件 %s，没有做", abs)
		}
		if err := d.checkReadable(call, t.w.ws.HostID, abs); err != nil {
			return lspRenamePlan{}, err
		}
		before, err := d.readWorkspaceFile(ctx, t.w, abs)
		if err != nil {
			return lspRenamePlan{}, err
		}
		if !before.exists || before.isDir || isBinary(before.data) {
			return lspRenamePlan{}, fmt.Errorf("%s 不能改", relPath(t.w.ws.Root, abs))
		}
		file := codeEditPlan{w: t.w, abs: abs, before: before, kind: "edit"}
		content := string(before.data)
		if staged, ok := d.stagedFor(ctx, t.w, before.rel); ok {
			file.staged = &staged
			content = staged.NewContent
		}
		edited, err := lspApplyEdits(content, changes[abs])
		if err != nil {
			return lspRenamePlan{}, err
		}
		if edited == content {
			continue
		}
		file.after = []byte(edited)
		file.diff, file.added, file.removed = unifiedDiff(content, edited)
		plan.files = append(plan.files, file)
		plan.edits += len(changes[abs])
	}
	if len(plan.files) == 0 {
		return lspRenamePlan{}, errors.New("没有需要改的地方")
	}
	return plan, nil
}

func (d *Deps) prepareLSPRename(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	plan, err := d.planLSPRename(ctx, call)
	if err != nil {
		return "", nil, err
	}
	lines := []string{fmt.Sprintf("重命名：%s → %s，%d 个文件，%d 处", arg(call.Arguments, "symbol"), arg(call.Arguments, "newName"), len(plan.files), plan.edits), "工作区：" + plan.files[0].w.ws.Root, ""}
	hashes := map[string]any{}
	budget := 3000
	for _, file := range plan.files {
		hashes[file.before.rel] = file.before.digest
		if budget > 0 {
			piece := truncate(file.diff, budget)
			budget -= len(piece)
			lines = append(lines, piece)
		}
	}
	if !plan.files[0].w.ws.Writable {
		lines = append(lines, strings.TrimPrefix(writableNote, "\n\n"))
	}
	arguments := map[string]any{}
	for key, value := range call.Arguments {
		arguments[key] = value
	}
	arguments["expectedHashes"] = hashes
	return strings.Join(lines, "\n"), arguments, nil
}

func (d *Deps) lspRename(ctx context.Context, call ai.LocalCall) (any, error) {
	plan, err := d.planLSPRename(ctx, call)
	if err != nil {
		return nil, err
	}
	expected, _ := call.Arguments["expectedHashes"].(map[string]any)
	for _, file := range plan.files {
		if want, ok := expected[file.before.rel].(string); ok && want != file.before.digest {
			return nil, fmt.Errorf("%s 在确认之后被改过了：%w", file.before.rel, errFileChanged)
		}
	}
	changed := []map[string]any{}
	_, reviewing := ai.ReviewEdits(ctx)
	for _, file := range plan.files {
		var result any
		if reviewing {
			result, err = d.stageCodeEdit(ctx, file, file.staged)
		} else {
			result, err = d.writePlannedEdit(ctx, file)
		}
		if err != nil {
			return map[string]any{"changed": changed, "failedAt": file.before.rel, "error": err.Error(), "note": "前面的文件已经改了；可用 ws_revert 撤销"}, nil
		}
		entry := map[string]any{"path": file.before.rel, "added": file.added, "removed": file.removed}
		if row, ok := result.(map[string]any); ok && row["changeId"] != nil {
			entry["changeId"] = row["changeId"]
		}
		changed = append(changed, entry)
	}
	answer := map[string]any{"renamed": arg(call.Arguments, "symbol") + " → " + arg(call.Arguments, "newName"), "files": changed}
	if reviewing {
		answer["staged"] = true
	} else if problems := d.lspAfterEdit(ctx, plan.files[0].w, plan.files[0].abs); problems != nil {
		answer["diagnostics"] = problems
	}
	return answer, nil
}

// writePlannedEdit writes one planned file the way code_edit does:
// snapshot, write, record.
func (d *Deps) writePlannedEdit(ctx context.Context, plan codeEditPlan) (any, error) {
	run := workspaceRunID(ctx)
	snap, err := d.snapshot(ctx, plan.w, run, plan.abs, false)
	if err != nil {
		return nil, err
	}
	if err := d.writeWorkspaceFile(ctx, plan.w, plan.abs, plan.after, plan.before.digest); err != nil {
		return nil, err
	}
	markRead(ctx, plan.w, plan.abs)
	return d.recordChange(ctx, plan.w, ai.WorkspaceChange{Path: plan.before.rel, Kind: plan.kind, BeforeHash: plan.before.digest, AfterHash: hostexec.Digest(plan.after), Added: plan.added, Removed: plan.removed, Snapshot: snap}, plan.diff)
}

// ---- problems after an edit ----

// lspAfterEdit tells the running server about the edited file and returns
// the errors the edit brought in (nil when no server runs for it).
func (d *Deps) lspAfterEdit(ctx context.Context, w workspaceCall, abs string) map[string]any {
	spec, languageID, ok := lspSpecFor(abs)
	if !ok {
		return nil
	}
	s := runningLSP(w, spec.Lang)
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dead {
		return nil
	}
	wasOpen := s.docs[abs] != nil
	before := append([]lspDiagnostic(nil), s.diags[abs]...)
	seen := s.published[abs]
	if _, changed, err := s.sync(ctx, d, w, abs, languageID); err != nil || !changed {
		return nil
	}
	if !s.waitDiagnostics(ctx, d, w, abs, seen, 6*time.Second) {
		return nil
	}
	rel := relPath(w.ws.Root, abs)
	if wasOpen {
		fresh := lspNewErrors(before, s.diags[abs])
		if len(fresh) == 0 {
			return map[string]any{"server": s.server, "newErrors": 0}
		}
		problems := lspProblems(rel, fresh, false)
		if len(problems) > lspMaxNewErrors {
			problems = problems[:lspMaxNewErrors]
		}
		return map[string]any{"server": s.server, "newErrors": len(fresh), "errors": problems, "note": "这次修改后出现的新错误；修好再继续"}
	}
	errorsNow := []lspDiagnostic{}
	for _, item := range s.diags[abs] {
		if item.Severity == 1 || item.Severity == 0 {
			errorsNow = append(errorsNow, item)
		}
	}
	if len(errorsNow) == 0 {
		return map[string]any{"server": s.server, "errorsInFile": 0}
	}
	problems := lspProblems(rel, errorsNow, false)
	if len(problems) > lspMaxNewErrors {
		problems = problems[:lspMaxNewErrors]
	}
	return map[string]any{"server": s.server, "errorsInFile": len(errorsNow), "errors": problems, "note": "文件里现在的错误（之前没有对比，可能有原来就有的）"}
}

// ---- the workspace window's editor ----

// WorkspaceLSP serves the editor (DA8): "status" says whether the file's
// language has a server and whether it runs; "start" starts it (the person
// asked); "diagnostics", "hover" and "definition" use a running server and
// never start one. Line and column are 1-based (column in characters).
func (d *Deps) WorkspaceLSP(ctx context.Context, userID, role, workspaceID string, in EditorLSPInput) (any, error) {
	op, file, line, column := in.Op, in.Path, in.Line, in.Column
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, op == "rename")
	if err != nil {
		return nil, err
	}
	abs, err := workspacePath(w.ws.Root, file)
	if err != nil || abs == w.ws.Root {
		return nil, UserFacingError{errors.New("需要文件路径")}
	}
	call := ai.LocalCall{UserID: userID, Role: role, HostID: w.ws.HostID, Arguments: map[string]any{"workspaceId": w.ws.ID, "path": relPath(w.ws.Root, abs), "line": float64(line), "column": float64(column)}}
	if err := d.checkReadable(call, w.ws.HostID, abs); err != nil {
		return nil, UserFacingError{err}
	}
	spec, languageID, ok := lspSpecFor(abs)
	status := map[string]any{"supported": ok}
	if !ok {
		return status, nil
	}
	status["language"] = spec.Lang
	s := runningLSP(w, spec.Lang)
	switch op {
	case "status":
		if s != nil {
			status["running"], status["server"] = true, s.server
		}
		return status, nil
	case "start":
		if s == nil {
			if _, err := d.personWorkspace(ctx, userID, role, workspaceID, true); err != nil {
				return nil, err
			}
			// A folder on the person's computer was granted in the client.
			if !w.onClient() && d.hostAccess(ctx, w.ws.HostID) == ai.HostAIReadOnly {
				return nil, ai.ErrHostAIReadOnly
			}
			started, err := d.lspSession(ctx, w, spec)
			if err != nil {
				if missing, ok := lspAvailability(err); ok {
					missing["supported"], missing["language"] = true, spec.Lang
					return missing, nil
				}
				return forPerson(nil, err)
			}
			s = started
			s.mu.Unlock()
		}
		status["running"], status["server"] = true, s.server
		return status, nil
	case "diagnostics", "hover", "definition", "completion", "format", "references", "symbols", "problems", "rename":
	default:
		return nil, UserFacingError{errors.New("不支持的操作")}
	}
	if s == nil {
		status["running"] = false
		return status, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dead {
		status["running"] = false
		return status, nil
	}
	status["running"], status["server"] = true, s.server
	seen := s.published[abs]
	_, known := s.diags[abs]
	var content string
	var changed bool
	if in.Text != nil && (op == "completion" || op == "format") {
		// The editor's document as it is now, saved or not.
		if len(*in.Text) > maxWorkspaceEdit {
			return nil, UserFacingError{errFileTooLarge}
		}
		content, changed = s.syncText(abs, languageID, *in.Text)
	} else {
		content, changed, err = s.sync(ctx, d, w, abs, languageID)
		if err != nil {
			return forPerson(nil, err)
		}
	}
	t := lspTarget{w: w, s: s, abs: abs, rel: relPath(w.ws.Root, abs), uri: lspURI(abs, w.onClient()), languageID: languageID, content: content}
	switch op {
	case "completion", "format", "references", "symbols", "problems", "rename":
		return d.editorLSP(ctx, userID, role, workspaceID, in, t, call, changed, seen, status)
	case "diagnostics":
		if changed || !known {
			s.waitDiagnostics(ctx, d, w, abs, seen, 5*time.Second)
		}
		status["problems"] = lspProblems(t.rel, s.diags[abs], false)
		return status, nil
	case "hover":
		params, err := t.position(call)
		if err != nil {
			return status, nil
		}
		raw, err := s.call(ctx, d, w, "textDocument/hover", params, 15*time.Second)
		if err != nil {
			return forPerson(nil, err)
		}
		status["hover"] = truncate(lspHoverText(raw), 6000)
		return status, nil
	default:
		params, err := t.position(call)
		if err != nil {
			return status, nil
		}
		raw, err := s.call(ctx, d, w, "textDocument/definition", params, 20*time.Second)
		if err != nil {
			return forPerson(nil, err)
		}
		inside, _ := lspPlaces(lspLocations(raw), w.ws.Root, w.onClient())
		status["definitions"] = inside
		return status, nil
	}
}
