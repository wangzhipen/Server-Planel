package aitools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// EditorLSPInput is one request from the editor's language features. Text is
// the editor's document as it is now (completion and formatting work on
// unsaved text); NewName is a rename's new name; TabSize and InsertSpaces
// are how formatting indents.
type EditorLSPInput struct {
	Op           string
	Path         string
	Line         int
	Column       int
	Text         *string
	NewName      string
	TabSize      int
	InsertSpaces bool
}

const (
	lspMaxCompletions = 200
	lspMaxReferences  = 300
	lspMaxProblems    = 500
	lspMaxRenameFiles = 200
)

// syncText gives the server the editor's document instead of the file on
// disk. The digest "editor" makes the next read from disk send the saved
// text again.
func (s *lspSession) syncText(abs, languageID, text string) (string, bool) {
	uri := lspURI(abs, s.onClient)
	doc := s.docs[abs]
	if doc == nil {
		s.docs[abs] = &lspDoc{version: 1, digest: "editor", content: text}
		s.outbox = append(s.outbox, lspNotify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": languageID, "version": 1, "text": text}})...)
		return text, true
	}
	if doc.content == text {
		return text, false
	}
	doc.version++
	doc.digest, doc.content = "editor", text
	s.outbox = append(s.outbox, lspNotify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uri, "version": doc.version}, "contentChanges": []map[string]any{{"text": text}}})...)
	return text, true
}

// capable says whether the server said it does provider (for example
// "documentFormattingProvider").
func (s *lspSession) capable(provider string) bool {
	var caps map[string]json.RawMessage
	if json.Unmarshal(s.caps, &caps) != nil {
		return false
	}
	value, ok := caps[provider]
	return ok && string(value) != "false" && string(value) != "null"
}

// editorLSP answers the editor's completion, formatting, references,
// outline, problem list and rename. The session is locked and synced.
func (d *Deps) editorLSP(ctx context.Context, userID, role, workspaceID string, in EditorLSPInput, t lspTarget, call ai.LocalCall, changed bool, seen int, status map[string]any) (any, error) {
	s, w := t.s, t.w
	switch in.Op {
	case "completion":
		params, err := t.position(call)
		if err != nil {
			status["items"] = []lspCompletion{}
			return status, nil
		}
		params["context"] = map[string]any{"triggerKind": 1}
		raw, err := s.call(ctx, d, w, "textDocument/completion", params, 10*time.Second)
		if err != nil {
			return forPerson(nil, err)
		}
		items, incomplete := lspCompletions(raw, lspLineText(t.content, in.Line))
		status["items"] = items
		if incomplete {
			status["incomplete"] = true
		}
		return status, nil
	case "format":
		if !s.capable("documentFormattingProvider") {
			status["formatUnsupported"] = true
			return status, nil
		}
		tab := in.TabSize
		if tab <= 0 || tab > 16 {
			tab = 4
		}
		raw, err := s.call(ctx, d, w, "textDocument/formatting", map[string]any{"textDocument": map[string]any{"uri": t.uri}, "options": map[string]any{"tabSize": tab, "insertSpaces": in.InsertSpaces}}, 20*time.Second)
		if err != nil {
			return forPerson(nil, err)
		}
		var edits []lspTextEdit
		_ = json.Unmarshal(raw, &edits)
		formatted, err := lspApplyEdits(t.content, edits)
		if err != nil {
			return forPerson(nil, err)
		}
		status["formatted"], status["changed"] = formatted, formatted != t.content
		return status, nil
	case "references":
		params, err := t.position(call)
		if err != nil {
			status["references"] = []lspPlace{}
			return status, nil
		}
		params["context"] = map[string]any{"includeDeclaration": true}
		raw, err := s.call(ctx, d, w, "textDocument/references", params, 20*time.Second)
		if err != nil {
			return forPerson(nil, err)
		}
		inside, _ := lspPlaces(lspLocations(raw), w.ws.Root, w.onClient())
		if len(inside) > lspMaxReferences {
			inside, status["truncated"] = inside[:lspMaxReferences], true
		}
		d.lspSnippets(ctx, w, inside)
		status["references"] = inside
		return status, nil
	case "symbols":
		raw, err := s.call(ctx, d, w, "textDocument/documentSymbol", map[string]any{"textDocument": map[string]any{"uri": t.uri}}, 15*time.Second)
		if err != nil {
			return forPerson(nil, err)
		}
		rows, more := lspSymbols(raw, w.ws.Root, w.onClient(), 600)
		status["symbols"] = rows
		if more {
			status["truncated"] = true
		}
		return status, nil
	case "problems":
		if changed {
			s.waitDiagnostics(ctx, d, w, t.abs, seen, 3*time.Second)
		}
		problems, more := lspAllProblems(w.ws.Root, s.diags)
		status["problems"] = problems
		if more {
			status["truncated"] = true
		}
		return status, nil
	}
	return d.editorRename(ctx, userID, role, workspaceID, in, t, call, status)
}

// editorRename renames the symbol at the cursor in every file the server
// names, as the person's own edits (each file saved as from the editor,
// refused when it changed since the server read it).
func (d *Deps) editorRename(ctx context.Context, userID, role, workspaceID string, in EditorLSPInput, t lspTarget, call ai.LocalCall, status map[string]any) (any, error) {
	newName := strings.TrimSpace(in.NewName)
	if newName == "" || len(newName) > 200 || strings.ContainsAny(newName, "\r\n") {
		return nil, UserFacingError{errors.New("新名字不能为空，也不能换行")}
	}
	params, err := t.position(call)
	if err != nil {
		return nil, UserFacingError{err}
	}
	params["newName"] = newName
	raw, err := t.s.call(ctx, d, t.w, "textDocument/rename", params, 30*time.Second)
	if err != nil {
		return forPerson(nil, err)
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, UserFacingError{errors.New("语言服务器说这里不能重命名（不是一个名字，或是库里的东西）")}
	}
	changes, err := lspWorkspaceEdit(raw, t.w.onClient())
	if err != nil {
		return forPerson(nil, err)
	}
	if len(changes) > lspMaxRenameFiles {
		return nil, UserFacingError{fmt.Errorf("这次重命名要改 %d 个文件，太多了；请分步改", len(changes))}
	}
	root := strings.TrimRight(t.w.ws.Root, "/") + "/"
	type planned struct {
		rel, edited, hash string
		edits             int
	}
	plan := []planned{}
	files := make([]string, 0, len(changes))
	for abs := range changes {
		files = append(files, abs)
	}
	sort.Strings(files)
	for _, abs := range files {
		if !strings.HasPrefix(abs, root) {
			return nil, UserFacingError{fmt.Errorf("重命名会改到工作区外的文件 %s，没有做", abs)}
		}
		if err := d.checkReadable(call, t.w.ws.HostID, abs); err != nil {
			return nil, UserFacingError{err}
		}
		before, err := d.readWorkspaceFile(ctx, t.w, abs)
		if err != nil {
			return forPerson(nil, err)
		}
		if !before.exists || before.isDir || isBinary(before.data) {
			return nil, UserFacingError{fmt.Errorf("%s 不能改", relPath(t.w.ws.Root, abs))}
		}
		edited, err := lspApplyEdits(string(before.data), changes[abs])
		if err != nil {
			return forPerson(nil, err)
		}
		if edited != string(before.data) {
			plan = append(plan, planned{rel: before.rel, edited: edited, hash: before.digest, edits: len(changes[abs])})
		}
	}
	if len(plan) == 0 {
		return nil, UserFacingError{errors.New("没有需要改的地方")}
	}
	done := []map[string]any{}
	for _, file := range plan {
		if _, err := d.WorkspaceSave(ctx, userID, role, workspaceID, file.rel, file.edited, file.hash); err != nil {
			status["renamed"] = done
			if len(done) == 0 {
				return nil, err
			}
			status["failed"] = file.rel
			return status, nil
		}
		done = append(done, map[string]any{"path": file.rel, "edits": file.edits})
	}
	status["renamed"] = done
	return status, nil
}

// lspLineText is line (1-based) of content.
func lspLineText(content string, line int) string {
	lines := strings.Split(content, "\n")
	if line < 1 || line > len(lines) {
		return ""
	}
	return strings.TrimSuffix(lines[line-1], "\r")
}

type lspCompletion struct {
	Label  string `json:"label"`
	Kind   string `json:"kind,omitempty"`
	Detail string `json:"detail,omitempty"`
	Insert string `json:"insert"`
	// From is the 1-based column (in characters) where the inserted text
	// starts replacing; 0: the word before the cursor.
	From int    `json:"from,omitempty"`
	sort string `json:"-"`
}

var lspCompletionKinds = []string{"", "text", "method", "function", "constructor", "field", "variable", "class", "interface", "module", "property", "unit", "value", "enum", "keyword", "snippet", "color", "file", "reference", "folder", "enumMember", "constant", "struct", "event", "operator", "typeParameter"}

var (
	snippetPlaceholder = regexp.MustCompile(`\$\{\d+:([^}]*)\}`)
	snippetTabstop     = regexp.MustCompile(`\$\{\d+\}|\$\d+`)
)

// lspPlainSnippet keeps a snippet's default text and drops its tab stops.
func lspPlainSnippet(text string) string {
	text = snippetPlaceholder.ReplaceAllString(text, "$1")
	text = snippetTabstop.ReplaceAllString(text, "")
	return strings.ReplaceAll(text, `\$`, "$")
}

// lspCompletions reads a completion answer (a list, or {isIncomplete, items}).
func lspCompletions(raw json.RawMessage, line string) ([]lspCompletion, bool) {
	type edit struct {
		Range   *lspRange `json:"range"`
		Insert  *lspRange `json:"insert"`
		NewText string    `json:"newText"`
	}
	type item struct {
		Label            string `json:"label"`
		Kind             int    `json:"kind"`
		Detail           string `json:"detail"`
		InsertText       string `json:"insertText"`
		InsertTextFormat int    `json:"insertTextFormat"`
		TextEdit         *edit  `json:"textEdit"`
		SortText         string `json:"sortText"`
	}
	var items []item
	incomplete := false
	if json.Unmarshal(raw, &items) != nil {
		var list struct {
			IsIncomplete bool   `json:"isIncomplete"`
			Items        []item `json:"items"`
		}
		if json.Unmarshal(raw, &list) != nil {
			return []lspCompletion{}, false
		}
		items, incomplete = list.Items, list.IsIncomplete
	}
	out := make([]lspCompletion, 0, min(len(items), lspMaxCompletions))
	for _, it := range items {
		if it.Label == "" {
			continue
		}
		row := lspCompletion{Label: truncate(it.Label, 200), Detail: truncate(it.Detail, 160), Insert: it.Label, sort: it.SortText}
		if it.Kind > 0 && it.Kind < len(lspCompletionKinds) {
			row.Kind = lspCompletionKinds[it.Kind]
		}
		if it.InsertText != "" {
			row.Insert = it.InsertText
		}
		if it.TextEdit != nil {
			row.Insert = it.TextEdit.NewText
			where := it.TextEdit.Range
			if where == nil {
				where = it.TextEdit.Insert
			}
			if where != nil && where.Start.Line == where.End.Line {
				row.From = runeColumn(line, where.Start.Character) + 1
			}
		}
		if it.InsertTextFormat == 2 {
			row.Insert = lspPlainSnippet(row.Insert)
		}
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].sort, out[j].sort
		if a == "" {
			a = out[i].Label
		}
		if b == "" {
			b = out[j].Label
		}
		return a < b
	})
	if len(out) > lspMaxCompletions {
		out, incomplete = out[:lspMaxCompletions], true
	}
	return out, incomplete
}

// lspAllProblems is every problem the server reported in the project,
// errors first.
func lspAllProblems(root string, diags map[string][]lspDiagnostic) ([]lspProblem, bool) {
	prefix := strings.TrimRight(root, "/") + "/"
	files := make([]string, 0, len(diags))
	for abs := range diags {
		if strings.HasPrefix(abs, prefix) {
			files = append(files, abs)
		}
	}
	sort.Strings(files)
	problems := []lspProblem{}
	for _, abs := range files {
		problems = append(problems, lspProblems(relPath(root, abs), diags[abs], false)...)
	}
	rank := map[string]int{"error": 0, "warning": 1, "info": 2, "hint": 3}
	sort.SliceStable(problems, func(i, j int) bool { return rank[problems[i].Severity] < rank[problems[j].Severity] })
	if len(problems) > lspMaxProblems {
		return problems[:lspMaxProblems], true
	}
	return problems, false
}
