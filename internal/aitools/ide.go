package aitools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// The code editor (IDE): a person opens a project folder on a Linux host (or,
// in the Windows client, on their own computer) and edits, searches, runs
// and configures it. It uses the assistant's workspaces underneath, with the
// same checks: the folder must not be a system folder, keys are never shown,
// commands and terminals run as the folder's owner, and changing anything
// needs the manage level on the host. What the person does here is their own
// work, so the per-host AI access setting (AI off / read-only) does not
// apply: that setting limits the assistant, not the person.

type ideKey struct{}

// WithIDE marks ctx as a person working in the code editor.
func WithIDE(ctx context.Context) context.Context { return context.WithValue(ctx, ideKey{}, true) }

func inIDE(ctx context.Context) bool {
	value, _ := ctx.Value(ideKey{}).(bool)
	return value
}

// ideRunID groups the person's editor changes of a day in the change list.
func ideContext(ctx context.Context) context.Context {
	return ai.WithRequestID(WithIDE(ctx), "you-"+time.Now().UTC().Format("20060102"))
}

func ideCall(userID, role, workspaceID string, arguments map[string]any) ai.LocalCall {
	if arguments == nil {
		arguments = map[string]any{}
	}
	arguments["workspaceId"] = workspaceID
	return ai.LocalCall{UserID: userID, Role: role, Arguments: arguments}
}

// IDEOpen opens a folder on a Linux host as a workspace for the person.
func (d *Deps) IDEOpen(ctx context.Context, userID, role, hostID, root string) (any, error) {
	if d.AI == nil {
		return nil, errors.New("workspaces are unavailable")
	}
	if strings.TrimSpace(hostID) == "" {
		return nil, UserFacingError{errors.New("先选一台主机")}
	}
	if windowsRootPattern.MatchString(strings.TrimSpace(root)) {
		return nil, UserFacingError{errors.New("电脑上的文件夹请在客户端里用「本机文件夹」打开")}
	}
	call := ai.LocalCall{UserID: userID, Role: role, HostID: hostID, Arguments: map[string]any{"hostId": hostID, "root": root}}
	return forPerson(d.wsOpen(WithIDE(ctx), call))
}

// IDESearch searches the workspace's text for the person.
func (d *Deps) IDESearch(ctx context.Context, userID, role, workspaceID, pattern, glob, dir string, regex, ignoreCase bool) (any, error) {
	return forPerson(d.codeGrep(WithIDE(ctx), ideCall(userID, role, workspaceID, map[string]any{"pattern": pattern, "glob": glob, "path": dir, "regex": regex, "ignoreCase": ignoreCase, "limit": float64(500)})))
}

// IDEFileOp creates, moves or deletes a file or folder for the person. A
// deleted or moved file is kept as a snapshot and can be put back from the
// change list.
func (d *Deps) IDEFileOp(ctx context.Context, userID, role, workspaceID, op, file, to string) (any, error) {
	ctx = ideContext(ctx)
	switch op {
	case "create":
		return d.WorkspaceSave(ctx, userID, role, workspaceID, file, "", absentDigest)
	case "mkdir":
		return d.ideMkdir(ctx, ideCall(userID, role, workspaceID, map[string]any{"path": file}))
	case "move":
		return forPerson(d.codeMove(ctx, ideCall(userID, role, workspaceID, map[string]any{"from": file, "to": to})))
	case "delete":
		return forPerson(d.codeDelete(ctx, ideCall(userID, role, workspaceID, map[string]any{"path": file, "recursive": true})))
	default:
		return nil, UserFacingError{errors.New("不认识的文件操作")}
	}
}

func (d *Deps) ideMkdir(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return forPerson(nil, err)
	}
	abs, err := w.target("path")
	if err != nil || abs == w.ws.Root {
		return nil, UserFacingError{errWorkspacePath}
	}
	if strings.HasPrefix(abs, w.ws.Root+"/"+wsPanelDir) {
		return nil, UserFacingError{errPanelArea}
	}
	if d.nativeFS(w) {
		if err := d.clientFS(ctx, w, "mkdir", map[string]any{"path": relPath(w.ws.Root, abs)}, nil); err != nil {
			return forPerson(nil, err)
		}
		return map[string]any{"path": relPath(w.ws.Root, abs), "created": true}, nil
	}
	body := fmt.Sprintf("inside %s\n[ -e \"$P\" ] && { echo 'ERR 已经有同名的文件或文件夹'; exit 3; }\nmkdir -p -- \"$P\" && echo MADE", shQuote(abs))
	if w.ws.Owner != "" && w.ws.Owner != "root" && ownerName.MatchString(w.ws.Owner) && !w.onClient() {
		body += "\nchown " + shQuote(w.ws.Owner) + " -- \"$P\" 2>/dev/null || true"
	}
	output, _, err := d.runInWorkspace(ctx, w, body, 30*time.Second)
	if err != nil {
		return forPerson(nil, err)
	}
	if !strings.Contains(output, "MADE") {
		return nil, UserFacingError{errors.New("新建文件夹失败")}
	}
	return map[string]any{"path": relPath(w.ws.Root, abs), "created": true}, nil
}

// IDESettings reads the run configurations and environment of a workspace,
// with the runs the project itself suggests (package.json scripts, Makefile
// targets, go.mod and so on).
func (d *Deps) IDESettings(ctx context.Context, userID, role, workspaceID string) (any, error) {
	w, err := d.personWorkspace(WithIDE(ctx), userID, role, workspaceID, false)
	if err != nil {
		return forPerson(nil, err)
	}
	settings, err := d.AI.IDESettings(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"settings": settings, "suggested": suggestedRuns(w.ws), "workspace": w.ws}, nil
}

// IDESaveSettings stores them.
func (d *Deps) IDESaveSettings(ctx context.Context, userID, role, workspaceID string, input ai.IDESettings) (any, error) {
	if _, err := d.personWorkspace(WithIDE(ctx), userID, role, workspaceID, true); err != nil {
		return forPerson(nil, err)
	}
	saved, err := d.AI.SaveIDESettings(ctx, userID, workspaceID, input)
	if err != nil {
		return nil, UserFacingError{err}
	}
	return map[string]any{"settings": saved}, nil
}

// IDETerminalOpen opens a terminal in the workspace for the person, with the
// workspace's environment, and types command into it when one is given (a
// run). Running code needs the manage level on the host.
func (d *Deps) IDETerminalOpen(ctx context.Context, userID, role, workspaceID, cwd, name, command string) (any, error) {
	ctx = ideContext(ctx)
	if len(command) > 4000 || hasControlExceptNewline(command) {
		return nil, UserFacingError{errors.New("命令太长或含有控制字符")}
	}
	call := ideCall(userID, role, workspaceID, map[string]any{"cwd": cwd, "name": name, "keep": true})
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return forPerson(nil, err)
	}
	if !w.onClient() && strings.EqualFold(role, "readonly") {
		return nil, hosts.ErrDenied
	}
	opened, err := d.termOpenTool(ctx, call)
	if err != nil {
		return forPerson(nil, err)
	}
	out, _ := opened.(map[string]any)
	id, _ := out["termId"].(string)
	if id == "" {
		return nil, UserFacingError{errors.New("终端没有打开")}
	}
	settings, err := d.AI.IDESettings(ctx, userID, w.ws.ID)
	if err != nil {
		settings = ai.IDESettings{}
	}
	shell, _ := out["shell"].(string)
	input := ideShellInput(settings.Env, command, shell)
	if input != "" {
		data := []byte(strings.ReplaceAll(input, "\n", "\r") + "\r")
		if err := d.termWrite(ctx, w, id, data, data); err != nil {
			return forPerson(nil, personTerm(err))
		}
	}
	return map[string]any{"termId": id, "name": name, "dir": out["dir"], "shell": out["shell"], "workspaceId": w.ws.ID}, nil
}

// ideShellInput is what is typed into a new terminal: the workspace's
// environment, then the command. Values are quoted for the shell the
// terminal runs: sh (a host, or Git Bash on a computer), PowerShell or cmd
// (a computer without Git Bash).
func ideShellInput(env []ai.IDEEnv, command, shell string) string {
	parts := []string{}
	for _, item := range env {
		switch shell {
		case "powershell":
			parts = append(parts, "$env:"+item.Name+" = '"+strings.ReplaceAll(item.Value, "'", "''")+"'")
		case "cmd":
			parts = append(parts, `set "`+item.Name+"="+strings.ReplaceAll(item.Value, `"`, "")+`"`)
		default:
			parts = append(parts, "export "+item.Name+"="+shQuote(item.Value))
		}
	}
	if len(parts) > 0 {
		switch shell {
		case "powershell":
			parts = []string{strings.Join(parts, "; ") + "; Clear-Host"}
		case "cmd":
			parts = []string{strings.Join(parts, " & ") + " & cls"}
		default:
			parts = []string{strings.Join(parts, "; ") + "; clear"}
		}
	}
	if command = strings.TrimSpace(command); command != "" {
		parts = append(parts, command)
	}
	return strings.Join(parts, "\n")
}

func hasControlExceptNewline(value string) bool {
	for _, r := range value {
		if r == '\n' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// suggestedRuns are run configurations the project's own files suggest, from
// what was found when the workspace was opened.
func suggestedRuns(ws ai.Workspace) []ai.IDERun {
	out := []ai.IDERun{}
	files := map[string]bool{}
	for _, name := range ideStrings(ws.Detected["markers"]) {
		files[name] = true
	}
	manager := "npm run"
	switch {
	case files["pnpm-lock.yaml"]:
		manager = "pnpm run"
	case files["yarn.lock"]:
		manager = "yarn"
	case files["bun.lockb"]:
		manager = "bun run"
	}
	for _, script := range ideStrings(ws.Detected["scripts"]) {
		name, _, _ := strings.Cut(script, ":")
		name = strings.TrimSpace(name)
		if name != "" {
			out = append(out, ai.IDERun{Name: name, Command: manager + " " + name})
		}
	}
	for _, target := range ideStrings(ws.Detected["makeTargets"]) {
		if target != "" && !strings.HasPrefix(target, ".") {
			out = append(out, ai.IDERun{Name: "make " + target, Command: "make " + target})
		}
	}
	if files["go.mod"] {
		out = append(out, ai.IDERun{Name: "go run", Command: "go run ."}, ai.IDERun{Name: "go test", Command: "go test ./..."})
	}
	if files["Cargo.toml"] {
		out = append(out, ai.IDERun{Name: "cargo run", Command: "cargo run"}, ai.IDERun{Name: "cargo test", Command: "cargo test"})
	}
	if files["manage.py"] {
		out = append(out, ai.IDERun{Name: "runserver", Command: "python3 manage.py runserver"})
	}
	if files["requirements.txt"] && !files["manage.py"] {
		out = append(out, ai.IDERun{Name: "pip install", Command: "pip3 install -r requirements.txt"})
	}
	if files["docker-compose.yml"] || files["docker-compose.yaml"] || files["compose.yaml"] {
		out = append(out, ai.IDERun{Name: "compose up", Command: "docker compose up -d"}, ai.IDERun{Name: "compose logs", Command: "docker compose logs -f --tail=100"})
	}
	if files["artisan"] {
		out = append(out, ai.IDERun{Name: "artisan serve", Command: "php artisan serve"})
	}
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func ideStrings(value any) []string {
	switch list := value.(type) {
	case []string:
		return list
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	}
	return nil
}
