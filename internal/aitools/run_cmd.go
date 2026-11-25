package aitools

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// Building, testing and running in a workspace (AG4 §3.4–3.5). Commands run
// as the workspace directory's owner, never as root for someone else's code
// (decision D7). The project's own build, test and lint commands need no
// card once the workspace is writable; any other command asks the first time
// and is trusted in this workspace after (decision D2). Committing in a
// writable workspace needs no card; branches, pushes and pulls always ask
// (decision D6).

const (
	maxSyncCommandSeconds = 540
	commandOutputBytes    = 60_000
)

var (
	scriptName    = regexp.MustCompile(`^[A-Za-z0-9:_.-]{1,60}$`)
	errorBlock    = regexp.MustCompile(`(?i)(\berror\b|\bfail(ed|ure)?\b|panic:|traceback|exception|✗|×)`)
	failingTest   = regexp.MustCompile(`(?m)^(--- FAIL: .*|FAIL\s+\S+.*|\s*(✗|×|✕)\s+.*|FAILED\s+.*|\s+\d+\) .*)$`)
	ownerName     = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
	errCommandLen = errors.New("command 需要一行到 4000 字符")
)

// asOwner wraps a shell command to run as owner with a login shell's
// environment (so tools the owner installed, such as nvm's node, are found).
func asOwner(owner, command string) string {
	if owner == "" || owner == "root" || !ownerName.MatchString(owner) {
		return "sh -c " + shQuote(command)
	}
	// One simple command (not a { } group), so it can follow timeout or
	// nohup. When the shell already runs as the owner (an Agent running as
	// that user, or the tests under a normal account) it runs the command
	// directly, since runuser and su need root.
	q, c := shQuote(owner), shQuote(command)
	return "sh -c " + shQuote("if [ \"$(id -un 2>/dev/null)\" = "+q+" ]; then exec sh -lc "+c+"; elif command -v runuser >/dev/null 2>&1; then exec runuser -u "+q+" -- sh -lc "+c+"; else exec su -s /bin/sh "+q+" -c "+c+"; fi")
}

// commandScript runs command in dir (inside the workspace) as the owner,
// bounded by seconds, keeping the end of its output and its exit code.
// In a workspace with the sandbox on (DA11) the command runs in bwrap or
// systemd-run, writing only inside the workspace root.
func commandScript(ws ai.Workspace, dir, command string, seconds int) string {
	return strings.Join([]string{
		"inside " + shQuote(dir),
		"cd -- \"$P\" 2>/dev/null || { echo 'ERR 目录不存在'; exit 3; }",
		sandboxCheck(ws),
		"O=$(mktemp 2>/dev/null || echo /tmp/.sp-run-$)",
		"if command -v timeout >/dev/null 2>&1; then TO=\"timeout -k 10 " + strconv.Itoa(seconds) + "\"; else TO=; fi",
		"$TO " + workspaceCommand(ws, dir, command, seconds) + " > \"$O\" 2>&1 < /dev/null; c=$?",
		"echo \"__SIZE $(wc -c < \"$O\")\"; tail -c " + strconv.Itoa(commandOutputBytes) + " \"$O\"; rm -f \"$O\"; echo; echo \"__EXIT $c\"",
	}, "\n")
}

type commandResult struct {
	output   string
	exitCode int
	size     int
	timedOut bool
	duration time.Duration
}

func (d *Deps) runWorkspaceCommand(ctx context.Context, w workspaceCall, dir, command string, seconds int) (commandResult, error) {
	started := time.Now()
	output, result, err := d.runInWorkspace(ctx, w, commandScript(w.ws, dir, command, seconds), time.Duration(seconds+30)*time.Second)
	if err != nil {
		return commandResult{}, err
	}
	out := commandResult{exitCode: -1, duration: time.Since(started), timedOut: result.TimedOut}
	body := output
	if index := strings.LastIndex(body, "__EXIT "); index >= 0 {
		out.exitCode, _ = strconv.Atoi(strings.TrimSpace(body[index+7:]))
		body = body[:index]
	}
	if strings.HasPrefix(body, "__SIZE ") {
		line, rest, _ := strings.Cut(body, "\n")
		out.size, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "__SIZE ")))
		body = rest
	}
	if out.exitCode == 124 || out.exitCode == 137 && out.duration >= time.Duration(seconds)*time.Second {
		out.timedOut = true
	}
	out.output = strings.TrimRight(maskSecrets(body), "\n")
	return out, nil
}

// firstError is the first block of output that looks like an error, so the
// model does not need the whole log.
func firstError(output string) string {
	lines := strings.Split(output, "\n")
	for index, line := range lines {
		if errorBlock.MatchString(line) {
			end := min(index+8, len(lines))
			return truncate(strings.Join(lines[max(index-2, 0):end], "\n"), 1500)
		}
	}
	return ""
}

func (r commandResult) toMap(command string) map[string]any {
	out := map[string]any{"command": command, "exitCode": r.exitCode, "seconds": round(r.duration.Seconds()), "output": r.output}
	if r.size > commandOutputBytes {
		out["note"] = fmt.Sprintf("输出共 %d 字节，只保留了最后 %d 字节", r.size, commandOutputBytes)
	}
	if r.timedOut {
		out["timedOut"] = true
	}
	if r.exitCode != 0 {
		if block := firstError(r.output); block != "" {
			out["firstError"] = block
		}
	}
	return out
}

func (d *Deps) runTools() []ai.LocalTool {
	return []ai.LocalTool{
		{Name: "run_command", Risk: "L2", ConfirmWhen: d.askForCommand, RiskFor: func(arguments map[string]any) string { return hostexec.CommandRisk(arg(arguments, "command")) }, Description: "在工作区里以目录属主身份运行一条命令（构建、脚本、生成代码、启动检查等），返回退出码、耗时、输出末尾和第一段错误。只读命令直接运行；其他命令第一次需要用户确认，确认后这个工作区里同样的命令不再询问。超过约 9 分钟的用 background=true 后台运行，再用 host_job_status 查看。", Parameters: wsParams(map[string]any{"command": str("命令（非交互式）"), "cwd": str("相对工作区根的目录，默认根目录"), "timeoutSec": integer("超时秒数，默认 300，最大 540"), "background": map[string]any{"type": "boolean", "description": "后台运行（长时间任务、开发服务器）"}, "reason": str("运行原因，展示给用户")}, "command"), Summary: func(arguments map[string]any) string {
			return strings.Replace(execSummary(arguments), "执行命令：", "在工作区运行：", 1) + "\n确认后，这个工作区里同样的命令不再询问。"
		}, Run: d.runCommand},
		{Name: "run_build", Risk: "L2", ConfirmWhen: d.askUnlessWritable, Description: "构建工作区项目：按探测结果运行 npm/pnpm/yarn run build、go build ./...、cargo build、mvn package、make build 等；可用 target 指定 package.json 里的脚本名。", Parameters: wsParams(map[string]any{"target": str("可选：package.json 里的脚本名或 make 目标")}), Summary: func(map[string]any) string { return "构建项目" + writableNote }, Run: d.runStandard("build")},
		{Name: "run_test", Risk: "L2", ConfirmWhen: d.askUnlessWritable, Description: "运行工作区项目的测试（npm test、go test ./...、pytest、cargo test、mvn test、make test 等），返回失败的用例列表和第一段错误。", Parameters: wsParams(map[string]any{"target": str("可选：脚本名，或 go 的包路径如 ./internal/...")}), Summary: func(map[string]any) string { return "运行测试" + writableNote }, Run: d.runStandard("test")},
		{Name: "run_lint", Risk: "L2", ConfirmWhen: d.askUnlessWritable, Description: "运行工作区项目的代码检查（npm run lint、go vet ./...、cargo clippy、ruff 等）。", Parameters: wsParams(map[string]any{"target": str("可选：脚本名")}), Summary: func(map[string]any) string { return "代码检查" + writableNote }, Run: d.runStandard("lint")},
		{Name: "deps_install", Risk: "L2", Description: "安装工作区项目的依赖（npm ci / pnpm install / yarn install、go mod download、pip install -r requirements.txt 到 .venv、composer install、cargo fetch），每次都需要用户确认。", Parameters: wsParams(map[string]any{"background": map[string]any{"type": "boolean", "description": "后台运行（依赖多、耗时长时）"}}), Summary: func(map[string]any) string {
			return "安装项目依赖（以目录属主身份，使用主机自身的网络和软件源）"
		}, Run: d.depsInstall},
		{Name: "git_commit", Risk: "L2", ConfirmWhen: d.askUnlessWritable, Description: "在工作区的 git 仓库里提交改动（默认全部改动，可用 paths 只提交部分文件），以目录属主身份提交。", Parameters: wsParams(map[string]any{"message": str("提交说明"), "paths": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "只提交这些文件"}}, "message"), Summary: func(arguments map[string]any) string { return "git 提交：" + arg(arguments, "message") }, Run: d.gitCommit},
		{Name: "git_branch", Risk: "L2", Description: "新建分支（可从某个版本），可选切换过去；有未提交改动时不切换。", Parameters: wsParams(map[string]any{"name": str("分支名"), "from": str("从哪个版本建，默认当前"), "checkout": map[string]any{"type": "boolean", "description": "建好后切换过去"}}, "name"), Summary: func(arguments map[string]any) string { return "新建 git 分支：" + arg(arguments, "name") }, Run: d.gitBranch},
		{Name: "git_push", Risk: "L2", Description: "把当前分支推送到远端（使用主机上已有的凭据），每次都需要用户确认。", Parameters: wsParams(map[string]any{"remote": str("远端，默认 origin"), "branch": str("分支，默认当前分支")}), Summary: func(arguments map[string]any) string {
			return "git 推送到 " + firstNonEmpty(arg(arguments, "remote"), "origin") + " " + arg(arguments, "branch")
		}, Run: d.gitRemote("push")},
		{Name: "git_pull", Risk: "L2", Description: "从远端拉取并快进当前分支（--ff-only，不产生合并提交），每次都需要用户确认。", Parameters: wsParams(map[string]any{"remote": str("远端，默认 origin"), "branch": str("分支，默认当前分支的上游")}), Summary: func(arguments map[string]any) string {
			return "git 拉取（只快进）" + arg(arguments, "remote") + " " + arg(arguments, "branch")
		}, Run: d.gitRemote("pull")},
	}
}

// askForCommand: read-only commands and ones the user already approved in
// this workspace run without a card.
func (d *Deps) askForCommand(ctx context.Context, call ai.LocalCall) bool {
	command := arg(call.Arguments, "command")
	if background, _ := call.Arguments["background"].(bool); !background && hostexec.ReadOnly(command) {
		return false
	}
	w, err := d.workspace(ctx, call)
	if err != nil {
		return false
	}
	for _, trusted := range w.ws.Trusted {
		if trusted == command {
			return false
		}
	}
	return true
}

func (d *Deps) runCommand(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	command := arg(call.Arguments, "command")
	if command == "" || len(command) > 4000 || strings.ContainsRune(command, 0) {
		return nil, errCommandLen
	}
	dir, err := w.target("cwd")
	if err != nil {
		return nil, err
	}
	readOnly := hostexec.ReadOnly(command)
	background, _ := call.Arguments["background"].(bool)
	var out map[string]any
	if background {
		out, err = d.startWorkspaceJob(ctx, w, dir, command)
		if err != nil {
			return nil, err
		}
	} else {
		seconds := intArg(call.Arguments, "timeoutSec", 300, 5, maxSyncCommandSeconds)
		result, err := d.runWorkspaceCommand(ctx, w, dir, command, seconds)
		if err != nil {
			return nil, err
		}
		out = result.toMap(command)
	}
	// It ran, so the user allowed it: the same command is trusted here from
	// now on, unless it is destructive.
	if !readOnly && hostexec.CommandRisk(command) != "L3" {
		_ = d.AI.TrustWorkspaceCommand(ctx, call.UserID, w.ws.ID, command)
	}
	return out, nil
}

// startWorkspaceJob runs command in the background as the owner; the model
// follows it with host_job_status.
func (d *Deps) startWorkspaceJob(ctx context.Context, w workspaceCall, dir, command string) (map[string]any, error) {
	id := newJobID()
	inner := "cd " + shQuote(dir) + " && " + workspaceCommand(w.ws, dir, command, 240*60)
	check := sandboxCheck(w.ws)
	if check != "" {
		// Checked before starting, so a missing sandbox is an error now, and
		// again in the job itself, which reads SB.
		inner = check + "\n" + inner
		check += "\n"
	}
	output, _, err := d.runInWorkspace(ctx, w, "inside "+shQuote(dir)+"\n"+check+jobStartScript(jobDir, id, inner, 240), 30*time.Second)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(output, "STARTED") {
		return nil, fmt.Errorf("the job did not start: %s", truncate(strings.TrimSpace(output), 300))
	}
	return map[string]any{"command": command, "hostId": w.ws.HostID, "jobId": id, "status": "running", "maxMinutes": 240, "note": "后台运行中：用 host_job_status（hostId + jobId）查看输出，不要循环等待。"}, nil
}

// standardCommand is the project's own command for kind (build, test, lint).
func standardCommand(ws ai.Workspace, kind, target string) (string, error) {
	detected := ws.Detected
	stack, _ := detected["stack"].(map[string]any)
	manager, _ := stack["packageManager"].(string)
	markers := map[string]bool{}
	for _, item := range anyStringList(detected["markers"]) {
		markers[item] = true
	}
	scripts := map[string]bool{}
	for _, item := range anyStringList(detected["scripts"]) {
		name, _, _ := strings.Cut(item, ":")
		scripts[strings.TrimSpace(name)] = true
	}
	makeTargets := map[string]bool{}
	for _, item := range anyStringList(detected["makeTargets"]) {
		makeTargets[item] = true
	}
	if target != "" {
		switch {
		case strings.HasPrefix(target, "./") && markers["go.mod"] && kind == "test":
			if !regexp.MustCompile(`^\./[A-Za-z0-9_./-]*$`).MatchString(target) {
				return "", errors.New("target 不合法")
			}
			return "go test " + target, nil
		case !scriptName.MatchString(target):
			return "", errors.New("target 不合法")
		case scripts[target] && manager != "":
			return manager + " run " + target, nil
		case makeTargets[target]:
			return "make " + target, nil
		}
		return "", fmt.Errorf("没有叫 %s 的脚本或 make 目标；可用的见 ws_open 的探测结果，或用 run_command", target)
	}
	run := func(script string) string {
		if manager == "" {
			manager = "npm"
		}
		if script == "test" {
			return manager + " test"
		}
		return manager + " run " + script
	}
	switch {
	case scripts[kind]:
		return run(kind), nil
	case markers["go.mod"]:
		return map[string]string{"build": "go build ./...", "test": "go test ./...", "lint": "go vet ./..."}[kind], nil
	case markers["Cargo.toml"]:
		return map[string]string{"build": "cargo build", "test": "cargo test", "lint": "cargo clippy"}[kind], nil
	case markers["pom.xml"]:
		return map[string]string{"build": "mvn -q -DskipTests package", "test": "mvn -q test", "lint": "mvn -q verify -DskipTests"}[kind], nil
	case makeTargets[kind]:
		return "make " + kind, nil
	case markers["pyproject.toml"] || markers["requirements.txt"] || markers["setup.py"] || markers["manage.py"]:
		return map[string]string{"build": "python3 -m compileall -q .", "test": "P=python3; [ -x .venv/bin/python ] && P=.venv/bin/python; $P -m pytest -q", "lint": "P=python3; [ -x .venv/bin/python ] && P=.venv/bin/python; $P -m ruff check . || $P -m pyflakes ."}[kind], nil
	case kind == "lint" && scripts["lint"]:
		return run("lint"), nil
	}
	return "", fmt.Errorf("没认出这个项目的 %s 命令；用 run_command 直接运行", kind)
}

func anyStringList(value any) []string { return anyStringsOf(value) }

func anyStringsOf(value any) []string {
	switch typed := value.(type) {
	case []string:
		return typed
	case []any:
		out := []string{}
		for _, item := range typed {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	}
	return nil
}

func (d *Deps) runStandard(kind string) func(context.Context, ai.LocalCall) (any, error) {
	return func(ctx context.Context, call ai.LocalCall) (any, error) {
		w, err := d.changeWorkspace(ctx, call)
		if err != nil {
			return nil, err
		}
		command, err := standardCommand(w.ws, kind, arg(call.Arguments, "target"))
		if err != nil {
			return nil, err
		}
		result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, maxSyncCommandSeconds)
		if err != nil {
			return nil, err
		}
		if !w.ws.Writable {
			_ = d.AI.SetWorkspaceWritable(ctx, call.UserID, w.ws.ID, true)
		}
		out := result.toMap(command)
		out["passed"] = result.exitCode == 0
		if kind == "test" && result.exitCode != 0 {
			failures := failingTest.FindAllString(result.output, 30)
			if len(failures) > 0 {
				out["failures"] = failures
			}
		}
		return out, nil
	}
}

func (d *Deps) depsInstall(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	markers := map[string]bool{}
	for _, item := range anyStringList(w.ws.Detected["markers"]) {
		markers[item] = true
	}
	commands := []string{}
	switch {
	case markers["pnpm-lock.yaml"]:
		commands = append(commands, "pnpm install --frozen-lockfile")
	case markers["yarn.lock"]:
		commands = append(commands, "yarn install --frozen-lockfile")
	case markers["bun.lockb"]:
		commands = append(commands, "bun install")
	case markers["package-lock.json"]:
		commands = append(commands, "npm ci")
	case markers["package.json"]:
		commands = append(commands, "npm install")
	}
	if markers["go.mod"] {
		commands = append(commands, "go mod download")
	}
	if markers["requirements.txt"] {
		commands = append(commands, "{ [ -d .venv ] || python3 -m venv .venv; } && .venv/bin/pip install -r requirements.txt")
	} else if markers["pyproject.toml"] {
		commands = append(commands, "{ [ -d .venv ] || python3 -m venv .venv; } && .venv/bin/pip install -e .")
	}
	if markers["composer.json"] {
		commands = append(commands, "composer install --no-interaction")
	}
	if markers["Cargo.toml"] {
		commands = append(commands, "cargo fetch")
	}
	if len(commands) == 0 {
		return nil, errors.New("没有认出依赖文件（package.json、go.mod、requirements.txt 等）；用 run_command 安装")
	}
	command := strings.Join(commands, " && ")
	if background, _ := call.Arguments["background"].(bool); background {
		return d.startWorkspaceJob(ctx, w, w.ws.Root, command)
	}
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, maxSyncCommandSeconds)
	if err != nil {
		return nil, err
	}
	return result.toMap(command), nil
}

const commitTrailer = "\n\nCo-authored-by: Server Panel AI <ai@server-panel.local>"

func (d *Deps) gitCommit(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	message := strings.TrimSpace(arg(call.Arguments, "message"))
	if message == "" || len(message) > 2000 {
		return nil, errors.New("需要提交说明（不超过 2000 字符）")
	}
	add := "git add -A"
	if paths := argStrings(call.Arguments, "paths"); len(paths) > 0 {
		quoted := []string{}
		for _, item := range paths {
			abs, err := workspacePath(w.ws.Root, item)
			if err != nil {
				return nil, err
			}
			quoted = append(quoted, shQuote(relPath(w.ws.Root, abs)))
		}
		add = "git add -- " + strings.Join(quoted, " ")
	}
	command := add + " && { git config user.email >/dev/null 2>&1 || set -- -c user.name='Server Panel AI' -c user.email=ai@server-panel.local; } && git \"$@\" commit -q -m " + shQuote(message+commitTrailer) + " && git log -1 --pretty=format:'COMMIT %h %s'"
	if _, _, err := d.runInWorkspace(ctx, w, requireGit, 20*time.Second); err != nil {
		return nil, err
	}
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, 120)
	if err != nil {
		return nil, err
	}
	out := result.toMap("git commit")
	if index := strings.Index(result.output, "COMMIT "); index >= 0 && result.exitCode == 0 {
		fields := strings.Fields(result.output[index+7:])
		if len(fields) > 0 {
			out["commit"] = fields[0]
		}
	} else if strings.Contains(result.output, "nothing to commit") {
		out["note"] = "没有需要提交的改动"
	}
	return out, nil
}

func (d *Deps) gitBranch(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	name := arg(call.Arguments, "name")
	if !gitRevision.MatchString(name) || strings.HasPrefix(name, "-") || strings.Contains(name, "..") {
		return nil, errors.New("分支名不合法")
	}
	from, err := gitRev(arg(call.Arguments, "from"), "HEAD")
	if err != nil {
		return nil, err
	}
	command := "git check-ref-format --branch " + shQuote(name) + " >/dev/null && git branch " + shQuote(name) + " " + shQuote(from)
	if checkout, _ := call.Arguments["checkout"].(bool); checkout {
		command = "[ -z \"$(git status --porcelain --untracked-files=no)\" ] || { echo '有未提交的改动，不切换分支'; exit 9; }; " + command + " && git switch -q " + shQuote(name)
	}
	if _, _, err := d.runInWorkspace(ctx, w, requireGit, 20*time.Second); err != nil {
		return nil, err
	}
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, 60)
	if err != nil {
		return nil, err
	}
	out := result.toMap("git branch " + name)
	if result.exitCode == 0 {
		out["branch"] = name
	}
	return out, nil
}

func (d *Deps) gitRemote(kind string) func(context.Context, ai.LocalCall) (any, error) {
	return func(ctx context.Context, call ai.LocalCall) (any, error) {
		w, err := d.changeWorkspace(ctx, call)
		if err != nil {
			return nil, err
		}
		remote := firstNonEmpty(arg(call.Arguments, "remote"), "origin")
		branch := arg(call.Arguments, "branch")
		for _, value := range []string{remote, branch} {
			if value != "" && (!gitRevision.MatchString(value) || strings.HasPrefix(value, "-")) {
				return nil, errors.New("远端或分支名不合法")
			}
		}
		command := "GIT_TERMINAL_PROMPT=0 git push " + shQuote(remote)
		if kind == "pull" {
			command = "GIT_TERMINAL_PROMPT=0 git pull --ff-only " + shQuote(remote)
		}
		if branch != "" {
			command += " " + shQuote(branch)
		} else if kind == "push" {
			command += " HEAD"
		}
		if _, _, err := d.runInWorkspace(ctx, w, requireGit, 20*time.Second); err != nil {
			return nil, err
		}
		result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, 300)
		if err != nil {
			return nil, err
		}
		out := result.toMap("git " + kind)
		out["output"] = credentialURL.ReplaceAllString(result.output, "://***@")
		return out, nil
	}
}
