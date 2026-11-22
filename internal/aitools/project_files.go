package aitools

import (
	"context"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Project instruction files (DA4): AGENTS.md, CLAUDE.md and
// .server-panel/PANEL.md at a workspace's root go into the prompt (through
// ai.Service.SetProjectFilesLoader); the same names in a subfolder are handed
// to the assistant with the first file it reads there in a run. Links that
// lead outside the workspace are not followed.

const (
	instructionMarker = "@@SP-FILE "
	notesMarker       = "@@SP-NOTES"
	nestedNoteLimit   = 8 << 10
	nestedNotesLimit  = 16 << 10
)

// instructionNames are the names a subfolder's instructions go by.
var instructionNames = []string{"AGENTS.md", "CLAUDE.md"}

// instructionScript prints each file that exists inside the workspace after a
// marker line with its name and size, up to limit bytes in all.
func instructionScript(files []string, limit int) string {
	quoted := make([]string, len(files))
	for i, file := range files {
		quoted[i] = shQuote(file)
	}
	return "L=" + strconv.Itoa(limit) + "\n" +
		"for f in " + strings.Join(quoted, " ") + "; do\n" +
		"  [ -f \"$R/$f\" ] || continue\n" +
		"  Q=$(realpath -m -- \"$R/$f\" 2>/dev/null || readlink -f -- \"$R/$f\" 2>/dev/null || echo \"$R/$f\")\n" +
		"  case \"$Q\" in \"$R\"/*) ;; *) continue;; esac\n" +
		"  [ \"$L\" -gt 0 ] || break\n" +
		"  n=$(wc -c < \"$Q\" | tr -d ' ')\n" +
		"  printf '\\n" + instructionMarker + "%s %s\\n' \"$f\" \"$n\"\n" +
		"  head -c \"$L\" -- \"$Q\"\n" +
		"  if [ \"$n\" -lt \"$L\" ]; then L=$((L-n)); else L=0; fi\n" +
		"done\n"
}

// parseInstructions reads instructionScript's output.
func parseInstructions(output string, limit int) []ai.InstructionFile {
	var files []ai.InstructionFile
	parts := strings.Split(output, "\n"+instructionMarker)
	if strings.HasPrefix(output, instructionMarker) {
		parts[0] = strings.TrimPrefix(parts[0], instructionMarker)
	} else {
		parts = parts[1:]
	}
	used := 0
	for _, part := range parts {
		header, text, _ := strings.Cut(part, "\n")
		name, sizeText, _ := strings.Cut(header, " ")
		size, _ := strconv.Atoi(strings.TrimSpace(sizeText))
		if name == "" {
			continue
		}
		used += len(text)
		files = append(files, ai.InstructionFile{Path: name, Text: strings.ToValidUTF8(text, ""), Truncated: size > len(text) || used >= limit})
	}
	return files
}

// LoadProjectFiles reads a workspace's instruction files for the prompt.
func (d *Deps) LoadProjectFiles(ctx context.Context, role string, ws ai.Workspace) ([]ai.InstructionFile, error) {
	w := newWorkspaceCall(ws, ai.LocalCall{UserID: ws.UserID, Role: role})
	if err := backendOf(ws).authorize(ctx, d, w.call, ws); err != nil {
		return nil, err
	}
	output, _, err := d.runInWorkspace(ctx, w, instructionScript(ai.InstructionFileNames, ai.ProjectFilesLimit), 15*time.Second)
	if err != nil {
		return nil, err
	}
	return parseInstructions(output, ai.ProjectFilesLimit), nil
}

// isInstructionFile: a file the prompt carries, at the root or in a subfolder.
func isInstructionFile(rel string) bool {
	rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
	for _, name := range ai.InstructionFileNames {
		if rel == name {
			return true
		}
	}
	base := path.Base(rel)
	return base == "AGENTS.md" || base == "CLAUDE.md" || base == "PANEL.md" && path.Base(path.Dir(rel)) == ".server-panel"
}

// noteDirsSeen are the subfolders whose instructions a run already got.
var noteDirsSeen sync.Map

// unseenNoteDirs are the subfolders from the root down to rel's folder whose
// instructions this run has not been handed yet; they count as seen now.
func unseenNoteDirs(ctx context.Context, w workspaceCall, rel string) []string {
	startNotesSweep()
	run := ai.RequestIDFrom(ctx)
	if run == "" {
		return nil
	}
	dir := path.Dir(strings.TrimPrefix(path.Clean("/"+rel), "/"))
	var chain []string
	for dir != "." && dir != "/" && dir != "" {
		chain = append([]string{dir}, chain...)
		dir = path.Dir(dir)
	}
	var out []string
	for _, item := range chain {
		if _, seen := noteDirsSeen.LoadOrStore(run+"|"+w.ws.ID+"|"+item, time.Now()); !seen {
			out = append(out, item)
		}
	}
	return out
}

// nestedNotesScript prints the subfolders' instructions after notesMarker.
func nestedNotesScript(dirs []string) string {
	if len(dirs) == 0 {
		return ""
	}
	var files []string
	for _, dir := range dirs {
		for _, name := range instructionNames {
			files = append(files, dir+"/"+name)
		}
	}
	return "\necho '" + notesMarker + "'\n" + instructionScript(files, nestedNotesLimit)
}

// splitNotes takes nestedNotesScript's part off a tool's output.
func splitNotes(output string) (string, []ai.InstructionFile) {
	head, notes, found := strings.Cut(output, "\n"+notesMarker+"\n")
	if !found {
		if rest, ok := strings.CutPrefix(output, notesMarker+"\n"); ok {
			return "", parseInstructions(rest, nestedNotesLimit)
		}
		return output, nil
	}
	return head, parseInstructions(notes, nestedNotesLimit)
}

// notesForResult is the subfolders' instructions as a tool result field.
func notesForResult(files []ai.InstructionFile) []map[string]any {
	out := make([]map[string]any, 0, len(files))
	for _, file := range files {
		text := file.Text
		if len(text) > nestedNoteLimit {
			text = text[:nestedNoteLimit]
		}
		item := map[string]any{"path": file.Path, "text": strings.TrimSpace(text)}
		if file.Truncated {
			item["truncated"] = true
		}
		out = append(out, item)
	}
	return out
}

// sweepNoteDirs drops the records of runs older than six hours.
func sweepNoteDirs() {
	cutoff := time.Now().Add(-6 * time.Hour)
	noteDirsSeen.Range(func(key, value any) bool {
		if at, ok := value.(time.Time); ok && at.Before(cutoff) {
			noteDirsSeen.Delete(key)
		}
		return true
	})
}

var sweepNotesOnce sync.Once

func startNotesSweep() {
	sweepNotesOnce.Do(func() {
		go func() {
			for range time.Tick(time.Hour) {
				sweepNoteDirs()
			}
		}()
	})
}

// saveWorkspaceMemory is memory_save with scope=workspace (DA4).
func (d *Deps) saveWorkspaceMemory(ctx context.Context, call ai.LocalCall, content string) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	saved, same, err := d.AI.SaveWorkspaceMemory(ctx, call.UserID, w.ws.ID, arg(call.Arguments, "id"), truncate(content, 2000), false)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"saved": true, "id": saved.ID, "scope": "workspace", "workspaceId": w.ws.ID}
	if same {
		out["note"] = "already remembered"
	}
	return out, nil
}
