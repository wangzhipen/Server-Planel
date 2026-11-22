package aitools

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// Review mode (DA7): in a run with review on, code_edit, code_multi_edit and
// code_write keep the new content in the staging layer (internal/ai
// staging.go) instead of writing it. Reads and later edits of a staged file
// see its staged content. The person accepts a file, or some of its blocks,
// and only that is written, through the same snapshot and change record as
// any edit, so it can be undone like one.

var errStagedBaseChanged = UserFacingError{errors.New("文件在改动放进待审区之后又被改过；拒绝这个改动，让 AI 按现在的内容重做")}

// stagedFor is the file's pending staged edit in a run with review on.
func (d *Deps) stagedFor(ctx context.Context, w workspaceCall, rel string) (ai.StagedChange, bool) {
	if _, reviewing := ai.ReviewEdits(ctx); !reviewing || d.AI == nil {
		return ai.StagedChange{}, false
	}
	return d.AI.PendingStaged(ctx, w.call.UserID, w.ws.ID, rel)
}

// stagedRead answers code_read from a staged file.
func stagedRead(staged ai.StagedChange, start, count int) map[string]any {
	lines := splitLines(staged.NewContent)
	end := min(start+count-1, len(lines))
	var out strings.Builder
	for index := start; index <= end; index++ {
		line := lines[index-1]
		if len(line) > 2000 {
			line = line[:2000] + "…"
		}
		fmt.Fprintf(&out, "%6d  %s\n", index, line)
	}
	text, _ := clip(out.String())
	result := map[string]any{"path": staged.Path, "startLine": start, "endLine": end, "totalLines": len(lines), "content": text, "staged": true, "stagedNote": "这是待审版本：用户还没审阅，工作区里的文件还是原来的内容"}
	if end < len(lines) {
		result["more"] = fmt.Sprintf("还有内容：用 startLine=%d 继续读", end+1)
	}
	return result
}

// stageCodeEdit keeps a planned edit for review instead of writing it.
func (d *Deps) stageCodeEdit(ctx context.Context, plan codeEditPlan, staged *ai.StagedChange) (any, error) {
	conversationID, _ := ai.ReviewEdits(ctx)
	change := ai.StagedChange{WorkspaceID: plan.w.ws.ID, ConversationID: conversationID, RunID: workspaceRunID(ctx), Path: plan.before.rel, Kind: plan.kind, BaseHash: plan.before.digest, BaseContent: string(plan.before.data), NewContent: string(plan.after)}
	if !plan.before.exists {
		change.BaseHash, change.BaseContent = absentDigest, ""
	}
	if staged != nil {
		change.Kind = staged.Kind
	}
	stored, dropped, err := d.AI.StageChange(ctx, plan.w.call.UserID, change)
	if err != nil {
		return nil, err
	}
	if dropped {
		return map[string]any{"path": plan.before.rel, "staged": false, "note": "改回了原来的内容，待审区里这个文件的改动已撤掉"}, nil
	}
	diff, added, removed := unifiedDiff(stored.BaseContent, stored.NewContent)
	return map[string]any{"stagedId": stored.ID, "path": stored.Path, "kind": stored.Kind, "staged": true, "added": added, "removed": removed, "diff": truncate(diff, 4000), "note": "改动放进了待审区，还没有写入工作区；用户审阅后才生效。继续改这个文件时按待审版本来"}, nil
}

/* ---------- blocks ---------- */

// StagedHunk is one block of a staged edit, as the review shows it.
type StagedHunk struct {
	Index int      `json:"index"`
	Line  int      `json:"line"`
	Lines []string `json:"lines"`
}

// stagedHunks splits the edit from base to new into blocks of changed lines,
// each shown with two lines of context.
func stagedHunks(base, next string) []StagedHunk {
	ops := diffOps(base, next)
	hunks := []StagedHunk{}
	line := 1
	for index := 0; index < len(ops); {
		if ops[index].kind == ' ' {
			line++
			index++
			continue
		}
		start := index
		for index < len(ops) && ops[index].kind != ' ' {
			index++
		}
		hunk := StagedHunk{Index: len(hunks), Line: line}
		from := start
		for from > 0 && from > start-diffContext && ops[from-1].kind == ' ' {
			from--
		}
		for k := from; k < start; k++ {
			hunk.Lines = append(hunk.Lines, "  "+ops[k].text)
		}
		for k := start; k < index; k++ {
			hunk.Lines = append(hunk.Lines, string(ops[k].kind)+" "+ops[k].text)
			if ops[k].kind == '-' {
				line++
			}
		}
		for k := index; k < len(ops) && k < index+diffContext && ops[k].kind == ' '; k++ {
			hunk.Lines = append(hunk.Lines, "  "+ops[k].text)
		}
		hunks = append(hunks, hunk)
	}
	return hunks
}

// applyHunks is base with the accepted blocks of the edit to next.
func applyHunks(base, next string, accepted map[int]bool) string {
	ops := diffOps(base, next)
	out := []string{}
	block := -1
	for index, op := range ops {
		if op.kind != ' ' && (index == 0 || ops[index-1].kind == ' ') {
			block++
		}
		switch {
		case op.kind == ' ':
			out = append(out, op.text)
		case op.kind == '+' && accepted[block], op.kind == '-' && !accepted[block]:
			out = append(out, op.text)
		}
	}
	if len(out) == 0 {
		return ""
	}
	text := strings.Join(out, "\n")
	if strings.HasSuffix(next, "\n") || next == "" && strings.HasSuffix(base, "\n") {
		text += "\n"
	}
	return text
}

/* ---------- the person's review ---------- */

// WorkspaceStaged lists a workspace's staged edits with their blocks.
func (d *Deps) WorkspaceStaged(ctx context.Context, userID, role, workspaceID string) (any, error) {
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, false)
	if err != nil {
		return nil, err
	}
	items, err := d.AI.StagedChanges(ctx, userID, w.ws.ID, "")
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		hunks := stagedHunks(item.BaseContent, item.NewContent)
		added, removed := 0, 0
		for _, op := range diffOps(item.BaseContent, item.NewContent) {
			switch op.kind {
			case '+':
				added++
			case '-':
				removed++
			}
		}
		if len(hunks) > 200 {
			hunks = hunks[:200]
		}
		out = append(out, map[string]any{"id": item.ID, "path": item.Path, "kind": item.Kind, "conversationId": item.ConversationID, "runId": item.RunID, "createdAt": item.CreatedAt, "updatedAt": item.UpdatedAt, "added": added, "removed": removed, "hunks": hunks})
	}
	return map[string]any{"workspaceId": w.ws.ID, "staged": out}, nil
}

// WorkspaceStagedDecide accepts a staged edit (all of it, or the blocks
// given) or rejects it with an optional reason.
func (d *Deps) WorkspaceStagedDecide(ctx context.Context, userID, role, workspaceID, id string, accept bool, blocks []int, reason string) (any, error) {
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, accept)
	if err != nil {
		return nil, err
	}
	staged, err := d.AI.StagedChangeByID(ctx, userID, w.ws.ID, id)
	if err != nil {
		return nil, err
	}
	if staged.Status != ai.StagedPending {
		return nil, ai.ErrStagedResolved
	}
	if !accept {
		if err := d.AI.ResolveStaged(ctx, userID, staged.ID, ai.StagedRejected, "none", reason); err != nil {
			return nil, err
		}
		return map[string]any{"id": staged.ID, "path": staged.Path, "status": ai.StagedRejected}, nil
	}
	hunks := stagedHunks(staged.BaseContent, staged.NewContent)
	chosen := map[int]bool{}
	for _, block := range blocks {
		if block >= 0 && block < len(hunks) {
			chosen[block] = true
		}
	}
	all := len(blocks) == 0 || len(chosen) == len(hunks)
	if len(blocks) > 0 && len(chosen) == 0 {
		return nil, UserFacingError{errors.New("没有选中要接受的块")}
	}
	content, status, accepted := staged.NewContent, ai.StagedAccepted, "all"
	if !all {
		content = applyHunks(staged.BaseContent, staged.NewContent, chosen)
		status = ai.StagedPartial
		names := make([]int, 0, len(chosen))
		for block := range chosen {
			names = append(names, block+1)
		}
		sort.Ints(names)
		parts := make([]string, 0, len(names))
		for _, block := range names {
			parts = append(parts, strconv.Itoa(block))
		}
		accepted = strings.Join(parts, ",") + "/" + strconv.Itoa(len(hunks))
	}
	abs, err := workspacePath(w.ws.Root, staged.Path)
	if err != nil {
		return nil, err
	}
	before, err := d.readWorkspaceFile(ctx, w, abs)
	if err != nil {
		return nil, err
	}
	current := before.digest
	if !before.exists {
		current = absentDigest
	}
	if current != staged.BaseHash {
		return nil, errStagedBaseChanged
	}
	// The write belongs to the run that staged it, so undo and going back to
	// a message treat it like that run's own edit.
	runCtx := ai.WithRequestID(ctx, staged.RunID)
	kind := "edit"
	if !before.exists {
		kind = "create"
	}
	snap, err := d.snapshot(runCtx, w, workspaceRunID(runCtx), abs, false)
	if err != nil {
		return nil, err
	}
	if err := d.writeWorkspaceFile(runCtx, w, abs, []byte(content), before.digest); err != nil {
		return nil, err
	}
	diff, added, removed := unifiedDiff(string(before.data), content)
	// The person wrote this; it does not make the workspace writable for
	// the assistant.
	w.ws.Writable = true
	result, err := d.recordChange(runCtx, w, ai.WorkspaceChange{Path: staged.Path, Kind: kind, BeforeHash: before.digest, AfterHash: hostexec.Digest([]byte(content)), Added: added, Removed: removed, Snapshot: snap}, diff)
	if err != nil {
		return nil, err
	}
	if err := d.AI.ResolveStaged(ctx, userID, staged.ID, status, accepted, reason); err != nil {
		return nil, err
	}
	result["id"], result["status"] = staged.ID, status
	return result, nil
}
