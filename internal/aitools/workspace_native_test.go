package aitools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// fakeComputer stands in for a client that does the file operations itself
// ("ws.fs", r519): a folder kept in memory.
type fakeComputer struct {
	files map[string][]byte
	dirs  map[string]bool
	ops   []string
}

func (f *fakeComputer) exists(rel string) bool { return f.files[rel] != nil || f.dirs[rel] }

func (f *fakeComputer) under(rel string) []string {
	out := []string{}
	for name := range f.files {
		if strings.HasPrefix(name, rel+"/") {
			out = append(out, name)
		}
	}
	for name := range f.dirs {
		if strings.HasPrefix(name, rel+"/") {
			out = append(out, name)
		}
	}
	return out
}

func (f *fakeComputer) copyTo(from, to string, move bool) {
	if data := f.files[from]; data != nil {
		f.files[to] = append([]byte{}, data...)
	}
	if f.dirs[from] {
		f.dirs[to] = true
	}
	for _, name := range f.under(from) {
		if data := f.files[name]; data != nil {
			f.files[to+strings.TrimPrefix(name, from)] = append([]byte{}, data...)
		} else {
			f.dirs[to+strings.TrimPrefix(name, from)] = true
		}
	}
	if move {
		f.remove(from)
	}
}

func (f *fakeComputer) remove(rel string) {
	for _, name := range append(f.under(rel), rel) {
		delete(f.files, name)
		delete(f.dirs, name)
	}
}

func (f *fakeComputer) exec(_ context.Context, _, _, op string, rawArgs, out any) error {
	if op != nativeFSOp {
		return errors.New("this client has no Git Bash: " + op)
	}
	encoded, _ := json.Marshal(rawArgs)
	var args struct {
		Action, Root, Path, To, Snap, Trash, Data, Expected, Pattern string
		Move, WithData, QuickProbe                                   bool
		Depth, Offset, Length                                        int
		Also                                                         []string
	}
	_ = json.Unmarshal(encoded, &args)
	if args.Root != `D:\code\shop` {
		return errors.New("not the granted folder: " + args.Root)
	}
	f.ops = append(f.ops, args.Action)
	rel := strings.Trim(args.Path, "/")
	var result any
	switch args.Action {
	case "probe":
		if !args.QuickProbe {
			return errors.New("expected a lightweight workspace open")
		}
		result = map[string]any{"output": "ROOT D:\\code\\shop\nFILE package.json\nCOUNT 2\nSIZE 1K"}
	case "tree":
		lines := []string{}
		prefix := ""
		if rel != "." && rel != "" {
			prefix = rel + "/"
		}
		for name := range f.files {
			if strings.HasPrefix(name, prefix) && !strings.Contains(strings.TrimPrefix(name, prefix), "/") {
				lines = append(lines, fmt.Sprintf("f %d %s", len(f.files[name]), strings.TrimPrefix(name, prefix)))
			}
		}
		for name := range f.dirs {
			if strings.HasPrefix(name, prefix) && !strings.Contains(strings.TrimPrefix(name, prefix), "/") && !strings.HasPrefix(name, ".server-panel") {
				lines = append(lines, "d 0 "+strings.TrimPrefix(name, prefix))
			}
		}
		sort.Strings(lines)
		result = map[string]any{"output": strings.Join(lines, "\n")}
	case "read":
		switch {
		case f.dirs[rel]:
			result = map[string]any{"kind": "dir", "real": rel}
		case f.files[rel] == nil:
			result = map[string]any{"kind": "missing", "real": rel}
		default:
			data := f.files[rel]
			entry := map[string]any{"kind": "file", "real": rel, "size": len(data), "digest": hostexec.Digest(data), "lines": strings.Count(string(data), "\n")}
			if args.WithData {
				end := len(data)
				if args.Length > 0 {
					end = min(args.Offset+args.Length, len(data))
				}
				entry["data"] = base64.StdEncoding.EncodeToString(data[args.Offset:end])
			}
			result = entry
		}
	case "write":
		current := absentDigest
		if data := f.files[rel]; data != nil {
			current = hostexec.Digest(data)
		}
		if args.Expected != "" && args.Expected != current {
			result = map[string]any{"changed": true}
			break
		}
		data, _ := base64.StdEncoding.DecodeString(args.Data)
		f.files[rel] = append([]byte{}, data...)
		for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
			f.dirs[dir] = true
		}
		result = map[string]any{"written": true}
	case "snapshot":
		state := "SAVED"
		switch {
		case f.exists(args.Snap):
			state = "KEPT"
		case f.files[args.Snap+".absent"] != nil:
			state = "KEPTABSENT"
		case !f.exists(rel):
			f.files[args.Snap+".absent"] = []byte{}
			state = "ABSENT"
		default:
			f.copyTo(rel, args.Snap, args.Move)
		}
		if args.Move && state != "SAVED" {
			f.remove(rel)
		}
		result = map[string]any{"state": state}
	case "restore":
		if f.exists(rel) {
			f.copyTo(rel, args.Trash+"/"+rel, true)
		}
		if args.Snap != "" {
			f.copyTo(args.Snap, rel, false)
		}
		for _, other := range args.Also {
			f.copyTo(other, args.Trash+"/"+other, true)
		}
		result = map[string]any{"state": "RESTORED"}
	case "mkdir":
		if f.exists(rel) {
			return errors.New("已经有同名的文件或文件夹")
		}
		f.dirs[rel] = true
		result = map[string]any{"made": true}
	case "move":
		f.copyTo(rel, strings.Trim(args.To, "/"), true)
		result = map[string]any{"moved": true}
	case "grep":
		lines := []string{}
		for name, data := range f.files {
			if strings.HasPrefix(name, ".server-panel") {
				continue
			}
			for index, line := range strings.Split(string(data), "\n") {
				if strings.Contains(line, args.Pattern) {
					lines = append(lines, fmt.Sprintf("%s:%d:%s", name, index+1, line))
				}
			}
		}
		sort.Strings(lines)
		result = map[string]any{"output": strings.Join(lines, "\n")}
	default:
		return errors.New("unknown action " + args.Action)
	}
	if out != nil {
		data, _ := json.Marshal(result)
		return json.Unmarshal(data, out)
	}
	return nil
}

// TestCodeEditorWithoutGitBash opens, browses, edits, saves, searches,
// moves, deletes and reverts in a folder on a computer whose client does the
// file operations itself, with no Git Bash there (found by Joan, r518: local
// folders could not be added without Git).
func TestCodeEditorWithoutGitBash(t *testing.T) {
	ctx := ai.WithClientDevice(context.Background(), "device-0001")
	computer := &fakeComputer{files: map[string][]byte{"package.json": []byte("{}\n"), "src/main.go": []byte("package main\n\nfunc handleLogin() {}\n")}, dirs: map[string]bool{"src": true}}
	deps := &Deps{AI: backendService(t), clientExec: computer.exec, clientNative: func(op string) bool { return op == nativeFSOp }}

	opened, err := deps.WorkspaceOpenLocal(ctx, "u1", "admin", "device-0001", `D:\code\shop`)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ws := opened.(map[string]any)["workspace"].(ai.Workspace)
	if ws.Root != `D:\code\shop` || toJSON(ws.Detected["markers"]) != `["package.json"]` {
		t.Fatalf("workspace = %+v", ws)
	}
	tree, err := deps.WorkspaceTree(ctx, "u1", "admin", ws.ID, ".", 1)
	if err != nil || !strings.Contains(toJSON(tree), "src/") || !strings.Contains(toJSON(tree), "package.json") {
		t.Fatalf("tree = %s, %v", toJSON(tree), err)
	}
	file, err := deps.WorkspaceFile(ctx, "u1", "admin", ws.ID, "src/main.go", "")
	if err != nil {
		t.Fatalf("file: %v", err)
	}
	loaded := file.(map[string]any)
	if !strings.Contains(loaded["content"].(string), "handleLogin") {
		t.Fatalf("file = %v", loaded)
	}
	if _, err := deps.WorkspaceSave(ctx, "u1", "admin", ws.ID, "src/main.go", "package main\n\nfunc handleLogin() { check() }\n", loaded["hash"].(string)); err != nil {
		t.Fatalf("save: %v", err)
	}
	if !strings.Contains(string(computer.files["src/main.go"]), "check()") || computer.files[".server-panel/snapshots/you-"+todayUTC()+"/src/main.go"] == nil {
		t.Fatalf("after save: %v", computer.files)
	}
	var conflict SaveConflict
	if _, err := deps.WorkspaceSave(ctx, "u1", "admin", ws.ID, "src/main.go", "stale", loaded["hash"].(string)); !errors.As(err, &conflict) {
		t.Fatalf("stale save = %v", err)
	}
	if _, err := deps.IDEFileOp(ctx, "u1", "admin", ws.ID, "mkdir", "web", ""); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, err := deps.IDEFileOp(ctx, "u1", "admin", ws.ID, "create", "web/index.html", ""); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := deps.IDEFileOp(ctx, "u1", "admin", ws.ID, "move", "web/index.html", "web/home.html"); err != nil {
		t.Fatalf("move: %v", err)
	}
	if computer.files["web/home.html"] == nil || computer.files["web/index.html"] != nil {
		t.Fatalf("after move: %v", computer.files)
	}
	if _, err := deps.IDEFileOp(ctx, "u1", "admin", ws.ID, "move", "src/main.go", "package.json"); err == nil {
		t.Fatal("a move over an existing file")
	}
	// Upload (binary kept byte for byte; an existing name is only replaced
	// when asked) and download (r535).
	picture := []byte{0x89, 'P', 'N', 'G', 0, 1, 2, 0xff}
	encoded := base64.StdEncoding.EncodeToString(picture)
	if _, err := deps.IDEFileTransfer(ctx, "u1", "admin", ws.ID, "upload", "web/logo.png", encoded, false); err != nil || string(computer.files["web/logo.png"]) != string(picture) {
		t.Fatalf("upload: %v %v", err, computer.files["web/logo.png"])
	}
	again, err := deps.IDEFileTransfer(ctx, "u1", "admin", ws.ID, "upload", "web/logo.png", base64.StdEncoding.EncodeToString([]byte("new")), false)
	if err != nil || again.(map[string]any)["exists"] != true || string(computer.files["web/logo.png"]) != string(picture) {
		t.Fatalf("an upload over an existing file must ask first: %v %v", again, err)
	}
	if _, err := deps.IDEFileTransfer(ctx, "u1", "admin", ws.ID, "upload", "web/logo.png", base64.StdEncoding.EncodeToString([]byte("new")), true); err != nil || string(computer.files["web/logo.png"]) != "new" {
		t.Fatalf("overwrite: %v", err)
	}
	if _, err := deps.IDEFileTransfer(ctx, "u1", "admin", ws.ID, "upload", "web/x.bin", "not base64!", false); err == nil {
		t.Fatal("bad base64 accepted")
	}
	got, err := deps.IDEFileTransfer(ctx, "u1", "admin", ws.ID, "download", "web/logo.png", "", false)
	if err != nil || got.(map[string]any)["content"] != base64.StdEncoding.EncodeToString([]byte("new")) || got.(map[string]any)["name"] != "logo.png" {
		t.Fatalf("download: %v %v", got, err)
	}
	if _, err := deps.IDEFileTransfer(ctx, "u1", "admin", ws.ID, "download", "web", "", false); err == nil {
		t.Fatal("a local folder needs no download")
	}
	if _, err := deps.IDEFileOp(ctx, "u1", "admin", ws.ID, "delete", "src", ""); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if computer.files["src/main.go"] != nil {
		t.Fatal("the deleted folder is still there")
	}
	search, err := deps.IDESearch(ctx, "u1", "admin", ws.ID, "{}", "", "", false, false)
	if err != nil || !strings.Contains(toJSON(search), "package.json:1:{}") {
		t.Fatalf("search = %s, %v", toJSON(search), err)
	}
	// Putting the deleted folder back.
	if _, err := deps.WorkspaceRevert(ctx, "u1", "admin", ws.ID, nil, []string{"src"}, "", false); err != nil {
		t.Fatalf("revert: %v", err)
	}
	if !strings.Contains(string(computer.files["src/main.go"]), "check()") {
		t.Fatalf("after revert: %v", computer.files)
	}
	// Every step went through the native operation (the fake has no bash).
	if got := strings.Join(computer.ops, ","); !strings.HasPrefix(got, "probe,tree,read") || !strings.HasSuffix(got, "grep,restore") {
		t.Fatalf("ops = %s", got)
	}
}

func todayUTC() string { return time.Now().UTC().Format("20060102") }
