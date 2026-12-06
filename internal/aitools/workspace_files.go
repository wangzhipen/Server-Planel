package aitools

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// Changing files in a workspace (AG4 §2, §3.3). Files travel in pieces small
// enough for the host channel (a command is at most 8 KiB, its output 256
// KiB): read in 160 KiB pieces, written in 90 KiB pieces to a staging folder
// inside the workspace, checked by SHA-256, then moved into place keeping the
// original's owner and mode. Before a run first changes a file, its earlier
// content is kept under .server-panel/snapshots/<run>/, so every change can
// be put back. Each change is recorded with the lines added and removed.

const (
	maxWorkspaceEdit = 4 << 20
	wsReadChunk      = 160 << 10
	wsWriteChunk     = 90 << 10
	wsPanelDir       = ".server-panel"
)

var (
	errFileChanged   = errors.New("文件在读取后被改动过，请重新 code_read 后再改")
	errFileTooLarge  = errors.New("文件超过 4 MiB，不能用这个工具整体修改")
	errBinaryFile    = errors.New("这是二进制文件，不能按文本修改")
	errPanelArea     = errors.New(".server-panel 目录由面板管理（快照、回收），不能直接修改")
	runIDUnsafe      = regexp.MustCompile(`[^A-Za-z0-9_-]+`)
	errNoSuchFile    = errors.New("文件不存在")
	errNotWorkspaceW = errors.New("这个工作区的主机不允许 AI 修改")
)

// workspaceRunID names a run's snapshot folder; a sub-agent's changes go
// with the run that started it (DA5).
func workspaceRunID(ctx context.Context) string {
	id := runIDUnsafe.ReplaceAllString(ai.ChangeRunID(ctx), "")
	if len(id) > 64 {
		id = id[:64]
	}
	if id == "" {
		id = "manual-" + time.Now().UTC().Format("20060102")
	}
	return id
}

// fileState is one read of a workspace file.
type fileState struct {
	exists  bool
	data    []byte
	digest  string
	isDir   bool
	lines   int
	rel     string
	resolve string
}

// absentDigest stands for "no file" in change records and checks.
const absentDigest = "absent"

// readWorkspaceFile reads a whole file of at most maxWorkspaceEdit.
func (d *Deps) readWorkspaceFile(ctx context.Context, w workspaceCall, abs string) (fileState, error) {
	return d.readWorkspaceFileAt(ctx, w, abs, false)
}

// readWorkspaceFileAt reads a file; allowPanel lets the panel read its own
// snapshots under .server-panel/.
func (d *Deps) readWorkspaceFileAt(ctx context.Context, w workspaceCall, abs string, allowPanel bool) (fileState, error) {
	if d.nativeFS(w) {
		return d.nativeReadFile(ctx, w, abs, allowPanel)
	}
	state := fileState{rel: relPath(w.ws.Root, abs), digest: absentDigest}
	body := fmt.Sprintf("inside %s\nif [ ! -e \"$P\" ] && [ ! -L \"$P\" ]; then echo MISSING; elif [ -d \"$P\" ]; then echo DIR; elif [ ! -f \"$P\" ]; then echo NOTFILE; else echo \"FILE $(wc -c < \"$P\") $(sha256sum < \"$P\" | cut -d' ' -f1)\"; fi\necho \"PATH $P\"", shQuote(abs))
	output, _, err := d.runInWorkspace(ctx, w, body, 30*time.Second)
	if err != nil {
		return state, err
	}
	head, rest, _ := strings.Cut(output, "\n")
	state.resolve = strings.TrimPrefix(strings.TrimSpace(rest), "PATH ")
	if !allowPanel && strings.HasPrefix(state.resolve, w.ws.Root+"/"+wsPanelDir) {
		return state, errPanelArea
	}
	fields := strings.Fields(head)
	switch {
	case len(fields) == 0:
		return state, fmt.Errorf("could not read %s", state.rel)
	case fields[0] == "MISSING":
		return state, nil
	case fields[0] == "DIR":
		state.exists, state.isDir = true, true
		return state, nil
	case fields[0] == "NOTFILE":
		return state, errors.New("不是普通文件")
	case fields[0] != "FILE" || len(fields) != 3:
		return state, fmt.Errorf("could not read %s", state.rel)
	}
	size, _ := strconv.Atoi(fields[1])
	if size > maxWorkspaceEdit {
		return state, errFileTooLarge
	}
	var data bytes.Buffer
	for offset := 0; offset < size; offset += wsReadChunk {
		chunk := fmt.Sprintf("inside %s\ndd if=\"$P\" bs=%d skip=%d count=1 2>/dev/null | base64 | tr -d '\\n'", shQuote(abs), wsReadChunk, offset/wsReadChunk)
		encoded, _, err := d.runInWorkspace(ctx, w, chunk, 60*time.Second)
		if err != nil {
			return state, err
		}
		piece, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
		if err != nil {
			return state, fmt.Errorf("could not decode %s", state.rel)
		}
		data.Write(piece)
	}
	state.exists, state.data, state.digest = true, data.Bytes(), hostexec.Digest(data.Bytes())
	if state.digest != fields[2] {
		return state, errFileChanged
	}
	state.lines = len(splitLines(string(state.data)))
	return state, nil
}

func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0
}

// putFile stands in for the host file channel in tests.
func (d *Deps) putFile(ctx context.Context, w workspaceCall, file string, data []byte) error {
	return backendOf(w.ws).put(ctx, d, w, file, data)
}

func randomHex(size int) string {
	buffer := make([]byte, size)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

// writeWorkspaceFile replaces (or creates) abs with data, if it still has
// the content expected (a digest, absentDigest for "must not exist").
func (d *Deps) writeWorkspaceFile(ctx context.Context, w workspaceCall, abs string, data []byte, expected string) error {
	if len(data) > maxWorkspaceEdit {
		return errFileTooLarge
	}
	if d.nativeFS(w) {
		return d.nativeWrite(ctx, w, abs, data, expected)
	}
	staging := w.ws.Root + "/" + wsPanelDir + "/tmp/" + randomHex(8)
	prepare := fmt.Sprintf("inside %s\nmkdir -p %s && chmod 700 %s && echo READY", shQuote(abs), shQuote(staging), shQuote(w.ws.Root+"/"+wsPanelDir))
	if output, _, err := d.runInWorkspace(ctx, w, prepare, 30*time.Second); err != nil || !strings.Contains(output, "READY") {
		if err == nil {
			err = fmt.Errorf("could not prepare the write: %s", truncate(output, 200))
		}
		return err
	}
	cleanup := func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		_, _, _ = d.runInWorkspace(cleanupCtx, w, "rm -rf -- "+shQuote(staging), 15*time.Second)
	}
	for index, offset := 0, 0; offset < len(data); index, offset = index+1, offset+wsWriteChunk {
		end := min(offset+wsWriteChunk, len(data))
		if err := d.putFile(ctx, w, fmt.Sprintf("%s/part-%05d", staging, index), data[offset:end]); err != nil {
			cleanup()
			return fmt.Errorf("upload failed: %w", err)
		}
	}
	assemble := strings.Join([]string{
		"inside " + shQuote(abs),
		"T=" + shQuote(staging) + "; D=$(dirname -- \"$P\")",
		"if [ -e \"$P\" ]; then cur=$(sha256sum < \"$P\" | cut -d' ' -f1); else cur=" + absentDigest + "; fi",
		"[ \"$cur\" = " + shQuote(expected) + " ] || { rm -rf -- \"$T\"; echo 'ERR " + errFileChanged.Error() + "'; exit 5; }",
		"if [ ! -d \"$D\" ]; then N=\"$D\"; while [ ! -d \"$(dirname -- \"$N\")\" ]; do N=$(dirname -- \"$N\"); done; mkdir -p -- \"$D\" && chown -R --reference=\"$R\" -- \"$N\" 2>/dev/null; fi",
		"if ls \"$T\"/part-* >/dev/null 2>&1; then cat \"$T\"/part-* > \"$T/new\"; else : > \"$T/new\"; fi",
		"[ \"$(sha256sum < \"$T/new\" | cut -d' ' -f1)\" = " + hostexec.Digest(data) + " ] || { rm -rf -- \"$T\"; echo 'ERR the upload arrived damaged'; exit 5; }",
		"if [ -e \"$P\" ]; then chmod --reference=\"$P\" \"$T/new\"; chown --reference=\"$P\" \"$T/new\" 2>/dev/null; else chmod 644 \"$T/new\"; chown --reference=\"$D\" \"$T/new\" 2>/dev/null; fi",
		"mv -f -- \"$T/new\" \"$P\" && rm -rf -- \"$T\" && echo WRITTEN",
	}, "\n")
	output, _, err := d.runInWorkspace(ctx, w, assemble, 60*time.Second)
	if err != nil {
		cleanup()
		return err
	}
	if !strings.Contains(output, "WRITTEN") {
		cleanup()
		return fmt.Errorf("write failed: %s", truncate(strings.TrimSpace(output), 300))
	}
	return nil
}

// snapshotScript keeps what abs is now, once per run: the file or folder
// copied (or, with move, moved) to S, or a marker that it did not exist.
// It prints SAVED, ABSENT, KEPT or KEPTABSENT.
func snapshotScript(root, run, abs string, move bool) string {
	rel := relPath(root, abs)
	snap := root + "/" + wsPanelDir + "/snapshots/" + run + "/" + rel
	keep := "cp -pR -- \"$P\" \"$S\""
	if move {
		keep = "mv -- \"$P\" \"$S\""
	}
	return strings.Join([]string{
		"inside " + shQuote(abs),
		"S=" + shQuote(snap),
		"if [ -d .git ] && ! grep -qx '" + wsPanelDir + "/' .git/info/exclude 2>/dev/null; then mkdir -p .git/info && echo '" + wsPanelDir + "/' >> .git/info/exclude; fi",
		"if [ -e \"$S\" ]; then echo KEPT; [ " + strconv.FormatBool(move) + " = true ] && rm -rf -- \"$P\"; exit 0; fi",
		"if [ -e \"$S.absent\" ]; then echo KEPTABSENT; [ " + strconv.FormatBool(move) + " = true ] && rm -rf -- \"$P\"; exit 0; fi",
		"mkdir -p -- \"$(dirname -- \"$S\")\" && chmod 700 " + shQuote(root+"/"+wsPanelDir),
		"if [ -e \"$P\" ] || [ -L \"$P\" ]; then " + keep + " && echo SAVED; else : > \"$S.absent\" && echo ABSENT; fi",
	}, "\n")
}

// snapshot keeps abs before its first change in this run and returns the
// snapshot's place relative to the root ("" when abs did not exist).
func (d *Deps) snapshot(ctx context.Context, w workspaceCall, run, abs string, move bool) (string, error) {
	place := wsPanelDir + "/snapshots/" + run + "/" + relPath(w.ws.Root, abs)
	var output string
	var err error
	if d.nativeFS(w) {
		output, err = d.nativeState(ctx, w, "snapshot", map[string]any{"path": relPath(w.ws.Root, abs), "snap": place, "move": move})
	} else {
		output, _, err = d.runInWorkspace(ctx, w, snapshotScript(w.ws.Root, run, abs, move), 120*time.Second)
	}
	if err != nil {
		return "", err
	}
	switch strings.TrimSpace(lastLine(output)) {
	case "SAVED", "KEPT":
		return place, nil
	case "ABSENT", "KEPTABSENT":
		return "", nil
	}
	return "", fmt.Errorf("could not keep a snapshot of %s: %s", relPath(w.ws.Root, abs), truncate(output, 200))
}

func lastLine(text string) string {
	lines := nonEmptyLines(text)
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

// readSet remembers which files a run read, so code_write does not overwrite
// a file blind.
var readSet sync.Map

func readKey(ctx context.Context, w workspaceCall, abs string) string {
	return workspaceRunID(ctx) + "\x00" + w.ws.ID + "\x00" + abs
}

func markRead(ctx context.Context, w workspaceCall, abs string) {
	readSet.Store(readKey(ctx, w, abs), time.Now())
	pruneReadSet()
}

var readSetPruned time.Time
var readSetMu sync.Mutex

func pruneReadSet() {
	readSetMu.Lock()
	defer readSetMu.Unlock()
	if time.Since(readSetPruned) < time.Hour {
		return
	}
	readSetPruned = time.Now()
	readSet.Range(func(key, value any) bool {
		if time.Since(value.(time.Time)) > 12*time.Hour {
			readSet.Delete(key)
		}
		return true
	})
}

func wasRead(ctx context.Context, w workspaceCall, abs string) bool {
	_, ok := readSet.Load(readKey(ctx, w, abs))
	return ok
}

// changeResult records a change and builds what the tool returns.
func (d *Deps) recordChange(ctx context.Context, w workspaceCall, change ai.WorkspaceChange, diff string) (map[string]any, error) {
	change.UserID, change.WorkspaceID, change.RunID = w.call.UserID, w.ws.ID, workspaceRunID(ctx)
	if isInstructionFile(change.Path) || isInstructionFile(change.ToPath) {
		ai.ForgetProjectFiles(w.ws.ID)
	}
	if isAgentFile(change.Path) || isAgentFile(change.ToPath) {
		ai.ForgetAgentDefs()
	}
	if isExtensionFile(change.Path) || isExtensionFile(change.ToPath) {
		ai.ForgetExtensionFiles()
	}
	if ai.IsWorkspaceConfigFile(change.Path) || ai.IsWorkspaceConfigFile(change.ToPath) {
		ai.ForgetWorkspaceConfig(w.ws.ID)
	}
	stored, err := d.AI.RecordWorkspaceChange(ctx, change)
	if err != nil {
		return nil, fmt.Errorf("the file changed but the change could not be recorded: %w", err)
	}
	if !w.ws.Writable {
		// The change ran, so the user allowed it (a card, or automatic
		// changes for the conversation): later ones here need no card.
		_ = d.AI.SetWorkspaceWritable(ctx, w.call.UserID, w.ws.ID, true)
	}
	out := map[string]any{"changeId": stored.ID, "path": change.Path, "kind": change.Kind, "added": change.Added, "removed": change.Removed, "verified": true}
	if change.ToPath != "" {
		out["toPath"] = change.ToPath
	}
	if diff != "" {
		out["diff"] = truncate(diff, 4000)
	}
	return out, nil
}

// revertChanges puts files back as they were before the runs first changed
// them. Files changed again after the AI's last change are left alone unless
// force.
func (d *Deps) revertChanges(ctx context.Context, w workspaceCall, changes []ai.WorkspaceChange, force bool) (map[string]any, error) {
	type key struct{ run, path string }
	groups := map[key][]ai.WorkspaceChange{}
	order := []key{}
	for _, change := range changes {
		if change.Reverted {
			continue
		}
		k := key{change.RunID, change.Path}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], change)
	}
	// A file several runs changed is put back newest run first, so each
	// run's snapshot is restored over the state the run after it started
	// from, ending at the earliest one.
	started := map[key]string{}
	for k, group := range groups {
		started[k] = group[0].CreatedAt
		for _, change := range group {
			started[k] = min(started[k], change.CreatedAt)
		}
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].path != order[j].path {
			return order[i].path < order[j].path
		}
		return started[order[i]] > started[order[j]]
	})
	restored, skipped := []string{}, []map[string]any{}
	trash := wsPanelDir + "/trash/" + workspaceRunID(ctx) + "-" + randomHex(3)
	for _, k := range order {
		group := groups[k]
		sort.Slice(group, func(i, j int) bool { return group[i].CreatedAt < group[j].CreatedAt })
		first, last := group[0], group[len(group)-1]
		abs := w.ws.Root + "/" + k.path
		var output string
		var err error
		if d.nativeFS(w) {
			args := map[string]any{"path": k.path, "snap": first.Snapshot, "trash": trash}
			if !force && last.Kind != "delete" && last.Kind != "move" && last.AfterHash != "" && last.AfterHash != absentDigest {
				args["expected"] = last.AfterHash
			}
			also := []string{}
			for _, change := range group {
				if change.Kind == "move" && change.ToPath != "" {
					also = append(also, change.ToPath)
				}
			}
			args["also"] = also
			output, err = d.nativeState(ctx, w, "restore", args)
		} else {
			output, err = d.runRestoreScript(ctx, w, abs, k.path, trash, first, last, group, force)
		}
		switch {
		case err != nil:
			skipped = append(skipped, map[string]any{"path": k.path, "reason": err.Error()})
			continue
		case strings.Contains(output, "CHANGED"):
			skipped = append(skipped, map[string]any{"path": k.path, "reason": "AI 改过之后文件又被改动过；确认要覆盖时用 force=true"})
			continue
		case !strings.Contains(output, "RESTORED"):
			skipped = append(skipped, map[string]any{"path": k.path, "reason": truncate(strings.TrimSpace(output), 200)})
			continue
		}
		ids := make([]string, 0, len(group))
		for _, change := range group {
			ids = append(ids, change.ID)
		}
		if err := d.AI.MarkWorkspaceChangesReverted(ctx, w.call.UserID, ids); err != nil {
			return nil, err
		}
		restored = append(restored, k.path)
	}
	out := map[string]any{"restored": restored, "skipped": skipped, "verified": len(skipped) == 0}
	if len(restored) > 0 {
		out["note"] = "被撤销前的内容移到了 " + trash + "/，需要时可以找回"
	}
	if len(restored) == 0 && len(skipped) == 0 {
		out["note"] = "没有可撤销的改动"
	}
	return out, nil
}

// runRestoreScript puts one path back on a host (or with Git Bash).
func (d *Deps) runRestoreScript(ctx context.Context, w workspaceCall, abs, rel, trash string, first, last ai.WorkspaceChange, group []ai.WorkspaceChange, force bool) (string, error) {
	lines := []string{"inside " + shQuote(abs)}
	if !force && last.Kind != "delete" && last.Kind != "move" && last.AfterHash != "" && last.AfterHash != absentDigest {
		lines = append(lines, "if [ -f \"$P\" ] && [ \"$(sha256sum < \"$P\" | cut -d' ' -f1)\" != "+shQuote(last.AfterHash)+" ]; then echo CHANGED; exit 0; fi")
	}
	// Whatever is there now goes to the trash, never lost.
	lines = append(lines, "if [ -e \"$P\" ] || [ -L \"$P\" ]; then mkdir -p -- \"$(dirname -- "+shQuote(w.ws.Root+"/"+trash+"/"+rel)+")\" && mv -- \"$P\" "+shQuote(w.ws.Root+"/"+trash+"/"+rel)+"; fi")
	if first.Snapshot != "" {
		lines = append(lines, "mkdir -p -- \"$(dirname -- \"$P\")\" && cp -pR -- "+shQuote(w.ws.Root+"/"+first.Snapshot)+" \"$P\" && echo RESTORED")
	} else {
		lines = append(lines, "echo RESTORED")
	}
	for _, change := range group {
		if change.Kind == "move" && change.ToPath != "" {
			to := w.ws.Root + "/" + change.ToPath
			lines = append(lines, "if [ -e "+shQuote(to)+" ]; then mkdir -p -- \"$(dirname -- "+shQuote(w.ws.Root+"/"+trash+"/"+change.ToPath)+")\" && mv -- "+shQuote(to)+" "+shQuote(w.ws.Root+"/"+trash+"/"+change.ToPath)+"; fi")
		}
	}
	output, _, err := d.runInWorkspace(ctx, w, strings.Join(lines, "\n"), 120*time.Second)
	return output, err
}

// cleanRel is a workspace path for the change record.
func cleanRel(root, abs string) string { return path.Clean(relPath(root, abs)) }
