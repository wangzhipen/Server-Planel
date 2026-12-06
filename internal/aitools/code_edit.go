package aitools

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// The editing tools (AG4 §3.3). In a workspace the user already let the
// assistant change, they run without a card (decision D1); the first change
// in a workspace asks once. Every change keeps a snapshot first and is
// recorded, and ws_revert puts files back.

const writableNote = "\n\n第一次在这个工作区改文件：确认后，AI 在这个工作区内的后续修改不再逐个确认（每次修改前都会存快照，可在改动列表里撤销）。"

func (d *Deps) editTools() []ai.LocalTool {
	confirm := d.askForCodeChange
	return []ai.LocalTool{
		{Name: "code_edit", Risk: "L2", ConfirmWhen: confirm, Pinned: steeringFile, Description: "精确替换工作区文件里的一段文本：old 必须与文件内容完全一致（含缩进）且只出现一次，否则返回所有出现位置的行号；replaceAll 替换全部。改前会存快照，可用 ws_revert 撤销。先用 code_read 读文件再改。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的文件"), "old": str("要被替换的原文"), "new": str("替换成的新内容"), "replaceAll": map[string]any{"type": "boolean", "description": "替换所有出现的地方"}}, "path", "old", "new"), Summary: editSummary, Prepare: d.prepareCodeEdit, Run: d.codeEdit},
		{Name: "code_multi_edit", Risk: "L2", ConfirmWhen: confirm, Pinned: steeringFile, Description: "对同一个文件按顺序做多处精确替换，全部成功才写入（任一处找不到或不唯一则都不生效）。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的文件"), "edits": map[string]any{"type": "array", "description": "按顺序执行的替换", "items": map[string]any{"type": "object", "properties": map[string]any{"old": str("原文"), "new": str("新内容"), "replaceAll": map[string]any{"type": "boolean"}}, "required": []string{"old", "new"}}}}, "path", "edits"), Summary: editSummary, Prepare: d.prepareCodeEdit, Run: d.codeEdit},
		{Name: "code_write", Risk: "L2", ConfirmWhen: confirm, Pinned: steeringFile, Description: "写入整个文件：新建文件（自动建上级目录），或覆盖已有文件（必须在本次任务里先用 code_read 读过）；append=true 追加到末尾。单文件最大 4 MiB。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的文件"), "content": str("完整内容"), "append": map[string]any{"type": "boolean", "description": "追加到文件末尾"}}, "path", "content"), Summary: editSummary, Prepare: d.prepareCodeEdit, Run: d.codeWrite},
		{Name: "code_move", Risk: "L2", ConfirmWhen: confirm, Pinned: steeringFile, Description: "在工作区内移动或重命名文件 / 目录（目标已存在时不覆盖）。", Parameters: wsParams(map[string]any{"from": str("原路径"), "to": str("新路径")}, "from", "to"), Summary: func(arguments map[string]any) string {
			return "移动：" + arg(arguments, "from") + " → " + arg(arguments, "to")
		}, Run: d.codeMove},
		{Name: "code_delete", Risk: "L2", ConfirmWhen: d.askForDelete, RiskFor: func(arguments map[string]any) string {
			if recursive, _ := arguments["recursive"].(bool); recursive {
				return "L3"
			}
			return "L2"
		}, Description: "删除工作区里的文件（移到快照里，可用 ws_revert 恢复）；删除目录要 recursive=true，每次都要用户确认。", Parameters: wsParams(map[string]any{"path": str("相对工作区根的路径"), "recursive": map[string]any{"type": "boolean", "description": "删除目录"}}, "path"), Summary: func(arguments map[string]any) string {
			return "删除：" + arg(arguments, "path") + "（移到快照，可撤销）"
		}, Run: d.codeDelete},
		{Name: "ws_revert", Risk: "L2", Description: "撤销 AI 在工作区里的改动，把文件恢复到改动前：给 changeIds 撤销指定改动，给 paths 撤销这些文件，给 runId 撤销那次任务的全部改动（默认本次任务）。改动后又被别人改过的文件默认跳过，force=true 才覆盖。", Parameters: wsParams(map[string]any{"changeIds": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "要撤销的改动 ID"}, "paths": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "要恢复的文件"}, "runId": str("撤销这次任务的全部改动"), "force": map[string]any{"type": "boolean", "description": "文件又被改过也覆盖"}}), Summary: func(arguments map[string]any) string {
			return "撤销工作区改动（当前内容会移到回收目录）"
		}, Prepare: d.prepareRevert, Run: d.wsRevert},
		{Name: "ws_changes", ReadOnly: true, Description: "列出 AI 在工作区里做过的改动（文件、类型、增删行数、是否已撤销），默认本次任务。", Parameters: wsParams(map[string]any{"runId": str("某次任务；all 表示全部")}), Run: d.wsChanges},
	}
}

// askForDelete: a folder always asks; a file asks until the workspace is
// writable.
func (d *Deps) askForDelete(ctx context.Context, call ai.LocalCall) bool {
	if recursive, _ := call.Arguments["recursive"].(bool); recursive {
		return true
	}
	return d.askUnlessWritable(ctx, call)
}

func editSummary(arguments map[string]any) string {
	return "修改文件：" + arg(arguments, "path")
}

// planCodeEdit computes the new content of an edit or write.
type codeEditPlan struct {
	w       workspaceCall
	abs     string
	before  fileState
	after   []byte
	kind    string
	added   int
	removed int
	diff    string
	// staged is the file's pending edit in review mode (DA7): the plan
	// builds on its content.
	staged *ai.StagedChange
}

func (d *Deps) planCodeEdit(ctx context.Context, call ai.LocalCall, tool string) (codeEditPlan, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return codeEditPlan{}, err
	}
	abs, err := w.target("path")
	if err != nil {
		return codeEditPlan{}, err
	}
	if abs == w.ws.Root {
		return codeEditPlan{}, errors.New("需要文件路径")
	}
	if err := d.checkReadable(call, w.ws.HostID, abs); err != nil {
		return codeEditPlan{}, err
	}
	before, err := d.readWorkspaceFile(ctx, w, abs)
	if err != nil {
		return codeEditPlan{}, err
	}
	if before.isDir {
		return codeEditPlan{}, errors.New("这是目录，不是文件")
	}
	if before.exists && isBinary(before.data) {
		return codeEditPlan{}, errBinaryFile
	}
	plan := codeEditPlan{w: w, abs: abs, before: before, kind: "edit"}
	content, exists := string(before.data), before.exists
	if staged, ok := d.stagedFor(ctx, w, before.rel); ok {
		plan.staged = &staged
		content, exists = staged.NewContent, true
	}
	switch tool {
	case "code_write":
		text, _ := call.Arguments["content"].(string)
		appendMode, _ := call.Arguments["append"].(bool)
		switch {
		case !exists:
			plan.kind = "create"
		case appendMode:
			text = content + text
		case plan.staged == nil && !wasRead(ctx, w, abs):
			return codeEditPlan{}, errors.New("覆盖已有文件前先用 code_read 读一遍（避免盲写）；只改一部分时用 code_edit")
		}
		plan.after = []byte(text)
	default:
		if !exists {
			return codeEditPlan{}, errNoSuchFile
		}
		edits, err := editList(call.Arguments, tool)
		if err != nil {
			return codeEditPlan{}, err
		}
		edited := content
		for index, edit := range edits {
			edited, err = applyEdit(edited, edit)
			if err != nil {
				if len(edits) > 1 {
					return codeEditPlan{}, fmt.Errorf("第 %d 处替换：%w", index+1, err)
				}
				return codeEditPlan{}, err
			}
		}
		plan.after = []byte(edited)
	}
	if len(plan.after) > maxWorkspaceEdit {
		return codeEditPlan{}, errFileTooLarge
	}
	if exists && string(plan.after) == content {
		return codeEditPlan{}, errors.New("修改后内容没有变化")
	}
	plan.diff, plan.added, plan.removed = unifiedDiff(content, string(plan.after))
	return plan, nil
}

type textEdit struct {
	old, new   string
	replaceAll bool
}

func editList(arguments map[string]any, tool string) ([]textEdit, error) {
	if tool == "code_edit" {
		old, _ := arguments["old"].(string)
		replacement, _ := arguments["new"].(string)
		all, _ := arguments["replaceAll"].(bool)
		return []textEdit{{old, replacement, all}}, nil
	}
	raw, _ := arguments["edits"].([]any)
	if len(raw) == 0 || len(raw) > 50 {
		return nil, errors.New("edits 需要 1–50 处替换")
	}
	out := make([]textEdit, 0, len(raw))
	for _, item := range raw {
		entry, _ := item.(map[string]any)
		old, _ := entry["old"].(string)
		replacement, _ := entry["new"].(string)
		all, _ := entry["replaceAll"].(bool)
		out = append(out, textEdit{old, replacement, all})
	}
	return out, nil
}

// applyEdit replaces old with new in content, exactly once unless all. A
// file with CRLF line ends matches an old text written with LF.
func applyEdit(content string, edit textEdit) (string, error) {
	if edit.old == "" {
		return "", errors.New("old 不能为空；新建或整体重写用 code_write")
	}
	if edit.old == edit.new {
		return "", errors.New("old 与 new 相同")
	}
	old, replacement := edit.old, edit.new
	count := strings.Count(content, old)
	if count == 0 && strings.Contains(content, "\r\n") && !strings.Contains(old, "\r\n") {
		old, replacement = strings.ReplaceAll(old, "\n", "\r\n"), strings.ReplaceAll(replacement, "\n", "\r\n")
		count = strings.Count(content, old)
	}
	switch {
	case count == 0:
		return "", fmt.Errorf("文件里找不到 old 的内容%s；先用 code_read 看准确的文本（含缩进和空格）", nearHint(content, edit.old))
	case count > 1 && !edit.replaceAll:
		return "", fmt.Errorf("old 在文件里出现了 %d 次（第 %s 行）；多带几行上下文让它唯一，或用 replaceAll", count, strings.Join(occurrenceLines(content, old), "、"))
	}
	if edit.replaceAll {
		return strings.ReplaceAll(content, old, replacement), nil
	}
	return strings.Replace(content, old, replacement, 1), nil
}

func occurrenceLines(content, old string) []string {
	out := []string{}
	for offset := 0; len(out) < 20; {
		index := strings.Index(content[offset:], old)
		if index < 0 {
			break
		}
		out = append(out, fmt.Sprint(strings.Count(content[:offset+index], "\n")+1))
		offset += index + len(old)
	}
	return out
}

// nearHint points at lines holding old's first line, ignoring indentation.
func nearHint(content, old string) string {
	first := strings.TrimSpace(strings.SplitN(strings.TrimLeft(old, "\r\n"), "\n", 2)[0])
	if len(first) < 4 {
		return ""
	}
	lines := []string{}
	for index, line := range strings.Split(content, "\n") {
		if strings.Contains(strings.TrimSpace(line), first) {
			lines = append(lines, fmt.Sprint(index+1))
			if len(lines) == 5 {
				break
			}
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "（第一行相近的内容在第 " + strings.Join(lines, "、") + " 行，可能是缩进或空白不同）"
}

// prepareCodeEdit renders the card: the diff, and pins the file's content.
func (d *Deps) prepareCodeEdit(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	tool := "code_edit"
	if _, ok := call.Arguments["edits"]; ok {
		tool = "code_multi_edit"
	} else if _, ok := call.Arguments["content"]; ok {
		tool = "code_write"
	}
	plan, err := d.planCodeEdit(ctx, call, tool)
	if err != nil {
		return "", nil, err
	}
	arguments := map[string]any{}
	for key, value := range call.Arguments {
		arguments[key] = value
	}
	arguments["expectedHash"] = plan.before.digest
	summary := fmt.Sprintf("修改文件：%s（%s，+%d −%d）\n工作区：%s\n\n%s", plan.before.rel, map[string]string{"edit": "修改", "create": "新建"}[plan.kind], plan.added, plan.removed, plan.w.ws.Root, truncate(plan.diff, 3000))
	if !plan.w.ws.Writable {
		summary += writableNote
	}
	return summary, arguments, nil
}

func (d *Deps) applyCodeEdit(ctx context.Context, call ai.LocalCall, plan codeEditPlan) (any, error) {
	if _, reviewing := ai.ReviewEdits(ctx); reviewing {
		return d.stageCodeEdit(ctx, plan, plan.staged)
	}
	if expected := arg(call.Arguments, "expectedHash"); expected != "" && expected != plan.before.digest {
		return nil, errFileChanged
	}
	run := workspaceRunID(ctx)
	snap, err := d.snapshot(ctx, plan.w, run, plan.abs, false)
	if err != nil {
		return nil, err
	}
	if err := d.writeWorkspaceFile(ctx, plan.w, plan.abs, plan.after, plan.before.digest); err != nil {
		return nil, err
	}
	markRead(ctx, plan.w, plan.abs)
	out, err := d.recordChange(ctx, plan.w, ai.WorkspaceChange{Path: plan.before.rel, Kind: plan.kind, BeforeHash: plan.before.digest, AfterHash: hostexec.Digest(plan.after), Added: plan.added, Removed: plan.removed, Snapshot: snap}, plan.diff)
	// DA8: the file's language server, when one runs, checks the edit.
	if err == nil && out != nil {
		if problems := d.lspAfterEdit(ctx, plan.w, plan.abs); problems != nil {
			out["diagnostics"] = problems
		}
	}
	return out, err
}

func (d *Deps) codeEdit(ctx context.Context, call ai.LocalCall) (any, error) {
	tool := "code_edit"
	if _, ok := call.Arguments["edits"]; ok {
		tool = "code_multi_edit"
	}
	plan, err := d.planCodeEdit(ctx, call, tool)
	if err != nil {
		return nil, err
	}
	return d.applyCodeEdit(ctx, call, plan)
}

func (d *Deps) codeWrite(ctx context.Context, call ai.LocalCall) (any, error) {
	plan, err := d.planCodeEdit(ctx, call, "code_write")
	if err != nil {
		return nil, err
	}
	return d.applyCodeEdit(ctx, call, plan)
}

func (d *Deps) codeMove(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	from, err := w.target("from")
	if err != nil {
		return nil, err
	}
	to, err := w.target("to")
	if err != nil {
		return nil, err
	}
	if from == w.ws.Root || to == w.ws.Root || from == to || strings.HasPrefix(to, from+"/") {
		return nil, errors.New("移动的源和目标不合法")
	}
	for _, abs := range []string{from, to} {
		if strings.HasPrefix(abs, w.ws.Root+"/"+wsPanelDir) {
			return nil, errPanelArea
		}
	}
	native := d.nativeFS(w)
	if native {
		source, err := d.nativeStat(ctx, w, from, false, 0)
		if err != nil {
			return nil, err
		}
		target, err := d.nativeStat(ctx, w, to, false, 0)
		if err != nil {
			return nil, err
		}
		// Changing only the letters' case is a rename of the same file on Windows.
		switch {
		case source.Kind == "missing":
			return nil, errors.New("源路径不存在")
		case target.Kind != "missing" && !strings.EqualFold(from, to):
			return nil, errors.New("目标已存在，不覆盖")
		}
	} else {
		check := fmt.Sprintf("inside %s\nF=\"$P\"\ninside %s\n[ -e \"$F\" ] || { echo 'ERR 源路径不存在'; exit 3; }\n[ -e \"$P\" ] && { echo 'ERR 目标已存在，不覆盖'; exit 3; }\n[ -d \"$F\" ] && echo DIR || echo \"LINES $(wc -l < \"$F\")\"", shQuote(from), shQuote(to))
		if _, _, err := d.runInWorkspace(ctx, w, check, 30*time.Second); err != nil {
			return nil, err
		}
	}
	run := workspaceRunID(ctx)
	snap, err := d.snapshot(ctx, w, run, from, false)
	if err != nil {
		return nil, err
	}
	if _, err := d.snapshot(ctx, w, run, to, false); err != nil {
		return nil, err
	}
	if native {
		if err := d.clientFS(ctx, w, "move", map[string]any{"path": relPath(w.ws.Root, from), "to": relPath(w.ws.Root, to)}, nil); err != nil {
			return nil, err
		}
		return d.recordChange(ctx, w, ai.WorkspaceChange{Path: cleanRel(w.ws.Root, from), Kind: "move", ToPath: cleanRel(w.ws.Root, to), BeforeHash: "", AfterHash: absentDigest, Snapshot: snap}, "")
	}
	move := fmt.Sprintf("inside %s\nF=\"$P\"\ninside %s\nmkdir -p -- \"$(dirname -- \"$P\")\" && mv -n -- \"$F\" \"$P\" && [ -e \"$P\" ] && [ ! -e \"$F\" ] && echo MOVED", shQuote(from), shQuote(to))
	output, _, err := d.runInWorkspace(ctx, w, move, 60*time.Second)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(output, "MOVED") {
		return nil, fmt.Errorf("move failed: %s", truncate(strings.TrimSpace(output), 200))
	}
	result, err := d.recordChange(ctx, w, ai.WorkspaceChange{Path: cleanRel(w.ws.Root, from), Kind: "move", ToPath: cleanRel(w.ws.Root, to), BeforeHash: "", AfterHash: absentDigest, Snapshot: snap}, "")
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (d *Deps) codeDelete(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	abs, err := w.target("path")
	if err != nil {
		return nil, err
	}
	if abs == w.ws.Root || strings.HasPrefix(abs, w.ws.Root+"/"+wsPanelDir) || strings.HasSuffix(abs, "/.git") || abs == w.ws.Root+"/.git" {
		return nil, errors.New("不能删除工作区根目录、.git 或面板目录")
	}
	recursive, _ := call.Arguments["recursive"].(bool)
	var fields []string
	if d.nativeFS(w) {
		entry, err := d.nativeStat(ctx, w, abs, false, 0)
		if err != nil {
			return nil, err
		}
		switch entry.Kind {
		case "missing":
			return nil, errors.New("路径不存在")
		case "dir":
			fields = []string{"DIR"}
		default:
			fields = []string{"LINES", strconv.Itoa(entry.Lines)}
			if entry.Digest != "" {
				fields = append(fields, entry.Digest)
			}
		}
	} else {
		check := fmt.Sprintf("inside %s\nif [ -d \"$P\" ] && [ ! -L \"$P\" ]; then echo DIR; elif [ -e \"$P\" ] || [ -L \"$P\" ]; then echo \"LINES $(wc -l < \"$P\" 2>/dev/null || echo 0) $(sha256sum < \"$P\" 2>/dev/null | cut -d' ' -f1)\"; else echo 'ERR 路径不存在'; exit 3; fi", shQuote(abs))
		output, _, err := d.runInWorkspace(ctx, w, check, 30*time.Second)
		if err != nil {
			return nil, err
		}
		fields = strings.Fields(lastLine(output))
	}
	removed, before := 0, ""
	if len(fields) > 0 && fields[0] == "DIR" {
		if !recursive {
			return nil, errors.New("这是目录：删除目录需要 recursive=true")
		}
	} else if len(fields) >= 2 {
		fmt.Sscan(fields[1], &removed)
		if len(fields) == 3 {
			before = fields[2]
		}
	}
	snap, err := d.snapshot(ctx, w, workspaceRunID(ctx), abs, true)
	if err != nil {
		return nil, err
	}
	return d.recordChange(ctx, w, ai.WorkspaceChange{Path: cleanRel(w.ws.Root, abs), Kind: "delete", BeforeHash: before, AfterHash: absentDigest, Removed: removed, Snapshot: snap}, "")
}

func argStrings(arguments map[string]any, key string) []string {
	raw, _ := arguments[key].([]any)
	out := []string{}
	for _, item := range raw {
		if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
			out = append(out, strings.TrimSpace(text))
		}
	}
	return out
}

// revertSelection is the changes a ws_revert call brings back.
func (d *Deps) revertSelection(ctx context.Context, call ai.LocalCall) (workspaceCall, []ai.WorkspaceChange, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return workspaceCall{}, nil, err
	}
	run := arg(call.Arguments, "runId")
	ids, paths := argStrings(call.Arguments, "changeIds"), argStrings(call.Arguments, "paths")
	if run == "" && len(ids) == 0 && len(paths) == 0 {
		run = workspaceRunID(ctx)
	}
	all, err := d.AI.WorkspaceChanges(ctx, call.UserID, w.ws.ID, run, 2000)
	if err != nil {
		return workspaceCall{}, nil, err
	}
	selected := []ai.WorkspaceChange{}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	files := map[string]bool{}
	for _, item := range paths {
		abs, err := workspacePath(w.ws.Root, item)
		if err != nil {
			return workspaceCall{}, nil, err
		}
		files[cleanRel(w.ws.Root, abs)] = true
	}
	// A change asked for by id brings back its file as before the run, so
	// every change of that file in that run goes with it.
	runsOf := map[string]bool{}
	for _, change := range all {
		if wanted[change.ID] {
			runsOf[change.RunID+"\x00"+change.Path] = true
		}
	}
	for _, change := range all {
		if len(ids) == 0 && len(paths) == 0 || runsOf[change.RunID+"\x00"+change.Path] || files[change.Path] {
			selected = append(selected, change)
		}
	}
	return w, selected, nil
}

func (d *Deps) wsRevert(ctx context.Context, call ai.LocalCall) (any, error) {
	w, selected, err := d.revertSelection(ctx, call)
	if err != nil {
		return nil, err
	}
	force, _ := call.Arguments["force"].(bool)
	return d.revertChanges(ctx, w, selected, force)
}

// prepareRevert names the files a revert brings back on its card.
func (d *Deps) prepareRevert(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	_, selected, err := d.revertSelection(ctx, call)
	if err != nil {
		return "", nil, err
	}
	seen := map[string]bool{}
	names := []string{}
	for _, change := range selected {
		if change.Reverted || seen[change.Path] {
			continue
		}
		seen[change.Path] = true
		names = append(names, change.Path)
	}
	if len(names) == 0 {
		return "", nil, errors.New("没有可以撤销的改动：这些改动已经撤销过，或者不是 AI 在这个工作区里做的；先用 ws_changes 看看有哪些改动")
	}
	shown := names
	if len(shown) > 12 {
		shown = shown[:12]
	}
	summary := fmt.Sprintf("撤销 %d 个文件的改动，恢复到改动前（当前内容会移到回收目录）：\n- %s", len(names), strings.Join(shown, "\n- "))
	if len(names) > len(shown) {
		summary += fmt.Sprintf("\n… 另外 %d 个", len(names)-len(shown))
	}
	return summary, call.Arguments, nil
}

func (d *Deps) wsChanges(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	run := arg(call.Arguments, "runId")
	switch run {
	case "":
		run = workspaceRunID(ctx)
	case "all":
		run = ""
	}
	changes, err := d.AI.WorkspaceChanges(ctx, call.UserID, w.ws.ID, run, 300)
	if err != nil {
		return nil, err
	}
	added, removed := 0, 0
	for _, change := range changes {
		if !change.Reverted {
			added += change.Added
			removed += change.Removed
		}
	}
	return map[string]any{"workspaceId": w.ws.ID, "changes": changes, "added": added, "removed": removed}, nil
}

// askForCodeChange: a change asks while the workspace is not yet writable,
// and always for the project instruction files (DA4), which steer the
// assistant: the card shows the diff before anything is written.
func (d *Deps) askForCodeChange(ctx context.Context, call ai.LocalCall) bool {
	// Review mode stages edits: the review is the check (DA7).
	if _, reviewing := ai.ReviewEdits(ctx); reviewing {
		return false
	}
	if steeringFile(call.Arguments) {
		return true
	}
	return d.askUnlessWritable(ctx, call)
}

// steeringFile: the call changes a file that steers the assistant: the
// project instructions (DA4), or the workspace's permission rules and hooks
// (DA6). Such a change always shows its card, whatever the mode or rules.
func steeringFile(arguments map[string]any) bool {
	for _, key := range []string{"path", "from", "to"} {
		if value := arg(arguments, key); value != "" && (isInstructionFile(value) || ai.IsWorkspaceConfigFile(value)) {
			return true
		}
	}
	return false
}
