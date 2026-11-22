package aitools

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// The workspace window's editor (AG6): the person reads a file whole with
// its hash, saves it back only if nobody changed it since (or chooses to
// overwrite), and compares it with how it was before the assistant's run.
// A person's save is snapshotted and logged like the assistant's changes,
// under the run "you-<date>", and the assistant must read the file again
// before it overwrites it.

// SaveConflict: the file changed on the host since the editor loaded it.
type SaveConflict struct{ Current string }

func (e SaveConflict) Error() string { return "文件在打开后被改动过" }

// personWorkspace is a workspace the person edits: the same checks as the
// assistant's reads, plus manage rights on the host to write.
func (d *Deps) personWorkspace(ctx context.Context, userID, role, workspaceID string, write bool) (workspaceCall, error) {
	call := ai.LocalCall{UserID: userID, Role: role, Arguments: map[string]any{"workspaceId": workspaceID}}
	w, err := d.workspace(ctx, call)
	if err != nil {
		return w, err
	}
	// A folder on the person's computer has no host level to check (DA1).
	if write && d.workspaceHost == nil && !w.onClient() {
		if err := d.requireLevel(call, w.ws.HostID, hosts.LevelManage); err != nil {
			return w, err
		}
	}
	return w, nil
}

// WorkspaceFile is a whole file for the editor: content, hash and whether it
// can be shown as text. With changeID it is the file as it was before that
// change's run first changed it (absent when the run created it).
func (d *Deps) WorkspaceFile(ctx context.Context, userID, role, workspaceID, file, changeID string) (any, error) {
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, false)
	if err != nil {
		return nil, err
	}
	abs, err := workspacePath(w.ws.Root, file)
	if err != nil {
		return nil, UserFacingError{err}
	}
	if strings.TrimSpace(changeID) != "" {
		change, err := d.AI.WorkspaceChangeByID(ctx, userID, w.ws.ID, changeID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, UserFacingError{errors.New("改动记录不存在")}
		}
		if err != nil {
			return nil, err
		}
		out := map[string]any{"path": change.Path, "changeId": change.ID, "exists": change.Snapshot != ""}
		if change.Snapshot == "" {
			out["content"], out["hash"] = "", absentDigest
			return out, nil
		}
		snapshot, err := workspacePath(w.ws.Root, change.Snapshot)
		if err != nil || !strings.HasPrefix(change.Snapshot, wsPanelDir+"/snapshots/") {
			return nil, UserFacingError{errors.New("快照路径不合法")}
		}
		state, err := d.readWorkspaceFileAt(ctx, w, snapshot, true)
		if err != nil {
			return forPerson(nil, err)
		}
		return fileForEditor(out, state), nil
	}
	state, err := d.readWorkspaceFile(ctx, w, abs)
	if err != nil {
		return forPerson(nil, err)
	}
	if state.isDir {
		return nil, UserFacingError{errors.New("这是目录，不是文件")}
	}
	return fileForEditor(map[string]any{"path": relPath(w.ws.Root, abs), "exists": state.exists}, state), nil
}

func fileForEditor(out map[string]any, state fileState) map[string]any {
	out["hash"], out["size"] = state.digest, len(state.data)
	if isBinary(state.data) || !utf8.Valid(state.data) {
		out["binary"], out["content"] = true, ""
		return out
	}
	out["content"] = string(state.data)
	return out
}

// WorkspaceSave writes a file from the editor. expectedHash is the hash the
// editor loaded ("absent" for a new file); "" overwrites whatever is there.
func (d *Deps) WorkspaceSave(ctx context.Context, userID, role, workspaceID, file, content, expectedHash string) (any, error) {
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, true)
	if err != nil {
		return nil, err
	}
	abs, err := workspacePath(w.ws.Root, file)
	if err != nil || abs == w.ws.Root {
		return nil, UserFacingError{errWorkspacePath}
	}
	if len(content) > maxWorkspaceEdit {
		return nil, UserFacingError{errFileTooLarge}
	}
	ctx = ai.WithRequestID(ctx, "you-"+time.Now().UTC().Format("20060102"))
	before, err := d.readWorkspaceFile(ctx, w, abs)
	if err != nil {
		return forPerson(nil, err)
	}
	if before.isDir {
		return nil, UserFacingError{errors.New("这是目录，不是文件")}
	}
	if expectedHash != "" && expectedHash != before.digest {
		return nil, SaveConflict{Current: before.digest}
	}
	data := []byte(content)
	if before.exists && string(before.data) == content {
		return map[string]any{"path": before.rel, "hash": before.digest, "unchanged": true}, nil
	}
	run := workspaceRunID(ctx)
	snap, err := d.snapshot(ctx, w, run, abs, false)
	if err != nil {
		return forPerson(nil, err)
	}
	if isInstructionFile(before.rel) {
		defer ai.ForgetProjectFiles(w.ws.ID)
	}
	if isAgentFile(before.rel) {
		defer ai.ForgetAgentDefs()
	}
	if isExtensionFile(before.rel) {
		defer ai.ForgetExtensionFiles()
	}
	if ai.IsWorkspaceConfigFile(before.rel) {
		defer ai.ForgetWorkspaceConfig(w.ws.ID)
	}
	if err := d.writeWorkspaceFile(ctx, w, abs, data, before.digest); err != nil {
		if errors.Is(err, errFileChanged) {
			return nil, SaveConflict{}
		}
		return forPerson(nil, err)
	}
	forgetReads(w.ws.ID, abs)
	kind := "edit"
	if !before.exists {
		kind = "create"
	}
	_, added, removed := unifiedDiff(string(before.data), content)
	change := ai.WorkspaceChange{UserID: userID, WorkspaceID: w.ws.ID, RunID: run, Path: before.rel, Kind: kind, BeforeHash: before.digest, AfterHash: hostexec.Digest(data), Added: added, Removed: removed, Snapshot: snap}
	if _, err := d.AI.RecordWorkspaceChange(ctx, change); err != nil {
		return nil, err
	}
	return map[string]any{"path": before.rel, "hash": change.AfterHash, "added": added, "removed": removed}, nil
}

// forgetReads makes every run read the file again before overwriting it,
// after the person changed it.
func forgetReads(workspaceID, abs string) {
	suffix := "\x00" + workspaceID + "\x00" + abs
	readSet.Range(func(key, _ any) bool {
		if strings.HasSuffix(key.(string), suffix) {
			readSet.Delete(key)
		}
		return true
	})
}

// WorkspaceBuild runs the project's build command for the person (the
// window's rebuild button), as the folder's owner.
func (d *Deps) WorkspaceBuild(ctx context.Context, userID, role, workspaceID string) (any, error) {
	if _, err := d.personWorkspace(ctx, userID, role, workspaceID, true); err != nil {
		return nil, err
	}
	return forPerson(d.runStandard("build")(ctx, ai.LocalCall{UserID: userID, Role: role, Arguments: map[string]any{"workspaceId": workspaceID}}))
}
