package aitools

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Workspaces (AG3, docs/ai-agent-upgrade-design-2026-11.md §2–3): a project
// directory on a Linux host the assistant reads (and, from AG4, changes) like
// a developer would. Every path is relative to the workspace root and is
// resolved on the host (symbolic links included) before use, so nothing
// outside the root is read. Scripts are POSIX sh without literal tabs.

// workspaceResultChars bounds what one tool call returns to the model.
const workspaceResultChars = 32_000

var (
	errWorkspaceRoot    = errors.New("工作区根目录不能是系统目录、面板目录或 /、/home、/srv 这类顶层目录本身，请选项目所在的子目录")
	errWorkspaceWindows = errors.New("工作区只支持 Linux 主机")
	errWorkspacePath    = errors.New("路径必须在工作区根目录之内（相对路径，如 src/main.go）")
	errWorkspaceAIOff   = errors.New("这台主机已关闭 AI 访问")
)

// workspaceSkipDirs are left out of trees, searches and counts.
var workspaceSkipDirs = []string{".git", "node_modules", "dist", "build", "target", "vendor", ".venv", "venv", "__pycache__", ".next", ".nuxt", ".cache", ".server-panel", "coverage"}

// rootForbidden are trees no workspace may be in; rootTopLevel may not be a
// workspace themselves, only hold one.
var rootForbidden = []string{"/proc", "/sys", "/dev", "/run", "/boot", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/var/lib/server-panel", "/var/log", "/opt/server-panel", "/usr/local/bin/server-panel"}

// cleanWorkspaceRoot checks a root as the user or model gave it, and again
// after the host resolved its links.
func cleanWorkspaceRoot(raw string) (string, error) {
	root, err := cleanFilePath(raw, false)
	if err != nil {
		return "", err
	}
	if guardedLinux[root] || root == "/var/www" || root == "/var/lib" {
		return "", errWorkspaceRoot
	}
	for _, prefix := range rootForbidden {
		if root == prefix || strings.HasPrefix(root, prefix+"/") {
			return "", errWorkspaceRoot
		}
	}
	return root, nil
}

// workspacePath turns a path the model gave into one under root (still to be
// resolved on the host). Empty means the root.
func workspacePath(root, raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if strings.ContainsAny(value, "\x00\r\n") || len(value) > 1024 {
		return "", errWorkspacePath
	}
	if value == "" || value == "." {
		return root, nil
	}
	if !strings.HasPrefix(value, "/") {
		value = root + "/" + value
	}
	clean := path.Clean(value)
	if clean != root && !strings.HasPrefix(clean, root+"/") {
		return "", errWorkspacePath
	}
	return clean, nil
}

// relPath is p relative to root, "." for the root itself.
func relPath(root, p string) string {
	if p == root {
		return "."
	}
	return strings.TrimPrefix(p, root+"/")
}

// resolveScript opens every workspace script: R is the root; inside() puts
// the resolved form of a path in P and fails for one outside R. realpath -m
// follows links in the parts that exist.
func resolveScript(root string) string {
	return "export LC_ALL=C; R=" + shQuote(root) + "; cd -- \"$R\" 2>/dev/null || { echo 'ERR workspace root is missing'; exit 3; }\n" +
		"inside() { P=$(realpath -m -- \"$1\" 2>/dev/null) || P=$(readlink -f -- \"$1\" 2>/dev/null) || P=\"$1\"; case \"$P\" in \"$R\"|\"$R\"/*) return 0;; esac; echo 'ERR path leads outside the workspace'; exit 4; }\n"
}

// pruneExpr is a find expression that skips workspaceSkipDirs.
func pruneExpr() string {
	parts := make([]string, 0, len(workspaceSkipDirs))
	for _, name := range workspaceSkipDirs {
		parts = append(parts, "-name "+shQuote(name))
	}
	return "\\( -type d \\( " + strings.Join(parts, " -o ") + " \\) \\) -prune"
}

// workspaceCall is a resolved call: the workspace and its host checks done.
type workspaceCall struct {
	ws   ai.Workspace
	call ai.LocalCall
	// winRoot is a client workspace's folder as Windows names it
	// (D:\code\shop); ws.Root is then the same folder as Git Bash names it
	// (/d/code/shop), which the scripts and path checks use (DA1).
	winRoot string
}

func (w workspaceCall) onClient() bool { return w.ws.Backend == ai.WorkspaceOnClient }

// newWorkspaceCall resolves a workspace for the tools.
func newWorkspaceCall(ws ai.Workspace, call ai.LocalCall) workspaceCall {
	w := workspaceCall{ws: ws, call: call}
	if ws.Backend == ai.WorkspaceOnClient {
		w.winRoot = ws.Root
		w.ws.Root = msysPath(ws.Root)
	}
	return w
}

// msysPath is a Windows folder as Git Bash names it: D:\code\shop is
// /d/code/shop.
func msysPath(windowsPath string) string {
	value := strings.ReplaceAll(strings.TrimSpace(windowsPath), "\\", "/")
	if len(value) >= 2 && value[1] == ':' {
		value = "/" + strings.ToLower(value[:1]) + value[2:]
	}
	return strings.TrimRight(path.Clean(value), "/")
}

// linuxHostForAI checks the caller may work on a host's files with the AI.
func (d *Deps) linuxHostForAI(ctx context.Context, call ai.LocalCall, hostID string) error {
	if d.workspaceHost != nil {
		return d.workspaceHost(hostID)
	}
	if d.Hosts == nil {
		return errors.New("host inventory is unavailable")
	}
	host, err := d.Hosts.AuthorizeHost(d.user(call), hostID)
	if err != nil {
		return hosts.ErrDenied
	}
	if hostexec.IsWindows(host.OS) {
		return errWorkspaceWindows
	}
	if d.hostAccess(ctx, hostID) == ai.HostAIOff {
		return errWorkspaceAIOff
	}
	// Source trees hold configuration and keys: reading them is work on the
	// host, not a look at its health.
	return d.requireLevel(call, hostID, hosts.LevelOperate)
}

// workspace finds the workspace a call names, the one the conversation is
// working in (the folder picked in the client), or the one the user used
// last on the conversation's host.
func (d *Deps) workspace(ctx context.Context, call ai.LocalCall) (workspaceCall, error) {
	if d.AI == nil {
		return workspaceCall{}, errors.New("workspaces are unavailable")
	}
	var ws ai.Workspace
	id := arg(call.Arguments, "workspaceId")
	if id == "" {
		id = ai.ActiveWorkspace(ctx)
	}
	if id != "" {
		found, err := d.AI.Workspace(ctx, call.UserID, id)
		if err != nil {
			return workspaceCall{}, err
		}
		ws = found
	} else {
		// A selected host can hold several unrelated projects. While a run
		// is in progress only consider its own workspaces, including when
		// the run deliberately has none until a new project is opened.
		used, inRun := ai.RunWorkspacesOf(ctx)
		if inRun && len(used) == 0 {
			return workspaceCall{}, ai.ErrWorkspaceNotFound
		}
		items, err := d.AI.Workspaces(ctx, call.UserID)
		if err != nil {
			return workspaceCall{}, err
		}
		if inRun {
			items = usedWorkspaces(items, used)
		}
		for _, item := range items {
			// A folder on a computer is used only when named or picked.
			if item.Backend == ai.WorkspaceOnClient {
				continue
			}
			if call.HostID == "" || item.HostID == call.HostID {
				ws = item
				break
			}
		}
		if ws.ID == "" {
			return workspaceCall{}, ai.ErrWorkspaceNotFound
		}
	}
	if err := backendOf(ws).authorize(ctx, d, call, ws); err != nil {
		return workspaceCall{}, err
	}
	d.AI.NoteRunWorkspace(ctx, call.UserID, ws.ID)
	return newWorkspaceCall(ws, call), nil
}

// usedWorkspaces keeps the workspaces that are among used, in used's order
// (the conversation's most recent first).
func usedWorkspaces(items, used []ai.Workspace) []ai.Workspace {
	byID := make(map[string]ai.Workspace, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	out := []ai.Workspace{}
	for _, ws := range used {
		if item, ok := byID[ws.ID]; ok {
			out = append(out, item)
		}
	}
	return out
}

// hostWorkspace is workspace for the tools that work only on a Linux host
// (services, sites, deploys, previews through the Agent tunnel).
func (d *Deps) hostWorkspace(ctx context.Context, call ai.LocalCall) (workspaceCall, error) {
	w, err := d.workspace(ctx, call)
	if err == nil && w.onClient() {
		return workspaceCall{}, errClientWorkspaceTool
	}
	return w, err
}

// hostChangeWorkspace is changeWorkspace for host-only tools.
func (d *Deps) hostChangeWorkspace(ctx context.Context, call ai.LocalCall) (workspaceCall, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err == nil && w.onClient() {
		return workspaceCall{}, errClientWorkspaceTool
	}
	return w, err
}

// run runs a workspace script (resolveScript is prepended) and returns its
// output; an "ERR …" first line becomes the error.
func (d *Deps) runInWorkspace(ctx context.Context, w workspaceCall, body string, timeout time.Duration) (string, hostexec.Result, error) {
	result, err := backendOf(w.ws).script(ctx, d, w, body, timeout)
	if errors.Is(err, errClientWorkspaceTool) || err != nil && w.onClient() {
		return "", result, err
	}
	if err != nil {
		return "", result, hostTransportError{err}
	}
	output := strings.TrimRight(result.Output, "\r\n")
	if strings.HasPrefix(output, "ERR ") {
		line, _, _ := strings.Cut(output, "\n")
		if line == "ERR workspace root is missing" {
			return "", result, errWorkspaceRootGone
		}
		return "", result, errors.New(strings.TrimPrefix(line, "ERR "))
	}
	return output, result, nil
}

// checkReadable refuses files the panel never shows the AI (keys, shadow)
// and sensitive ones the caller may not read.
func (d *Deps) checkReadable(call ai.LocalCall, hostID string, paths ...string) error {
	manage := func() bool { return d.requireLevel(call, hostID, hosts.LevelManage) == nil }
	return fileaccess.CheckRead(manage, paths...)
}

// clip bounds a result for the model and says so.
func clip(text string) (string, bool) {
	if len(text) <= workspaceResultChars {
		return text, false
	}
	return truncate(text, workspaceResultChars) + "\n…（结果过长已截断，请缩小范围）", true
}

const workspaceIDHelp = "工作区 ID（ws_open / ws_list 返回）；省略时用最近使用的工作区"

func wsParams(properties map[string]any, required ...string) map[string]any {
	properties["workspaceId"] = str(workspaceIDHelp)
	return object(properties, required...)
}

func (d *Deps) workspaceTools(operator bool) []ai.LocalTool {
	if !operator || (!d.definitions && ((d.Exec == nil && d.workspaceRun == nil) || d.AI == nil)) {
		return nil
	}
	tools := []ai.LocalTool{
		{Name: "ws_open", ReadOnly: true, Description: "把已有的 Linux 主机目录或客户端授权的 Windows 文件夹打开为工作区，返回属主、git、语言、包管理器、脚本和可用工具。已选目标工作区不重复打开。后续 code_* / git_* 使用返回的 workspaceId 和相对路径。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "root": str("项目目录的绝对路径：主机上如 /srv/apps/shop；用户电脑上如 D:\\code\\shop"), "deviceId": str("打开用户另一台电脑上的文件夹时填那台电脑的设备 ID；不填就是当前客户端"), "inventory": map[string]any{"type": "boolean", "description": "仅在需要文件数和目录体积时开启，会遍历目录"}}, "root"), Run: d.wsOpen},
		{Name: "ws_list", ReadOnly: true, Description: "列出你打开过的工作区（主机、目录、探测结果、最近使用时间）。", Parameters: object(map[string]any{}), Run: d.wsList},
		{Name: "ws_summary", ReadOnly: true, Description: "一次读懂工作区：前两层目录树、主要语言占比、入口与构建 / 测试 / 运行命令、README 开头、最近 10 条提交。读一个陌生的大项目时第一步调用。", Parameters: wsParams(map[string]any{}), Run: d.wsSummary},
	}
	tools = append(tools, d.codeTools()...)
	tools = append(tools, d.editTools()...)
	tools = append(tools, d.lspTools()...)
	tools = append(tools, d.runTools()...)
	tools = append(tools, d.previewTools()...)
	tools = append(tools, d.chainTools()...)
	tools = append(tools, d.gitTools()...)
	tools = append(tools, d.collabTools()...)
	tools = append(tools, d.termTools()...)
	return tools
}

func (d *Deps) wsOpen(ctx context.Context, call ai.LocalCall) (any, error) {
	if d.AI == nil {
		return nil, errors.New("workspaces are unavailable")
	}
	if raw := arg(call.Arguments, "root"); windowsRootPattern.MatchString(raw) {
		return d.wsOpenLocal(ctx, call, arg(call.Arguments, "deviceId"), raw)
	}
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	root, err := cleanWorkspaceRoot(arg(call.Arguments, "root"))
	if err != nil {
		return nil, err
	}
	if err := d.linuxHostForAI(ctx, call, hostID); err != nil {
		return nil, err
	}
	inventory, _ := call.Arguments["inventory"].(bool)
	output, _, err := d.runInWorkspace(ctx, workspaceCall{ws: ai.Workspace{HostID: hostID, Root: root}, call: call}, workspaceProbeScript(inventory), 60*time.Second)
	if err != nil {
		return nil, err
	}
	probe := parseProbe(output)
	// The root again, links resolved: a link into /etc is still /etc.
	resolved, err := cleanWorkspaceRoot(probe.root)
	if err != nil {
		return nil, err
	}
	if resolved != root {
		// The record is kept under the real path, so it matches later checks.
		root = resolved
	}
	ws, err := d.AI.SaveWorkspace(ctx, ai.Workspace{UserID: call.UserID, HostID: hostID, Root: root, Owner: probe.owner, Git: probe.git, Detected: probe.detected})
	if err != nil {
		return nil, err
	}
	d.AI.NoteRunWorkspace(ctx, call.UserID, ws.ID)
	return openedWorkspace(ws), nil
}

func openedWorkspace(ws ai.Workspace) map[string]any {
	return map[string]any{"workspace": ws, "next": "直接用返回的 workspaceId 读取已知文件或搜索相关代码；陌生项目需要概览时再用 ws_summary。", "howToWork": ai.WorkspaceModeGuide}
}

// probeScript prints KEY value lines about the workspace at R.
var probeScript = strings.Join([]string{
	`[ -d "$R" ] || { echo 'ERR not a directory'; exit 3; }`,
	`echo "ROOT $(pwd -P)"`,
	`echo "OWNER $(stat -c %U . 2>/dev/null)"`,
	`[ -e .git ] && echo GIT`,
	`for f in package.json go.mod pyproject.toml requirements.txt setup.py Pipfile Cargo.toml pom.xml build.gradle composer.json Gemfile Dockerfile docker-compose.yml docker-compose.yaml compose.yaml Makefile pnpm-lock.yaml yarn.lock package-lock.json bun.lockb manage.py artisan index.html tsconfig.json vite.config.ts vite.config.js next.config.js nuxt.config.ts .env.example README.md; do [ -e "$f" ] && echo "FILE $f"; done`,
	`for c in rg fd git node npm pnpm yarn bun go python3 pip3 java mvn php composer cargo docker ctags gopls typescript-language-server basedpyright-langserver pyright-langserver pylsp rust-analyzer clangd jdtls; do command -v "$c" >/dev/null 2>&1 && echo "CMD $c"; done`,
	`[ -f package.json ] && sed -n '/"scripts"[[:space:]]*:/,/}/p' package.json | head -n 40 | sed 's/^/PKG /'`,
	`[ -f Makefile ] && grep -E '^[A-Za-z0-9_.-]+:' Makefile | cut -d: -f1 | head -n 30 | sed 's/^/MAKE /'`,
	`true`,
}, "\n")

// Neither locating a project nor opening a file requires walking the tree.
// Keep full counts available on request, including on older shell clients.
func workspaceProbeScript(inventory bool) string {
	if !inventory {
		return probeScript
	}
	return probeScript + "\n" +
		`echo "COUNT $(timeout 15 find . ` + pruneExpr() + ` -o -type f -print 2>/dev/null | head -n 200001 | wc -l)"` + "\n" +
		`echo "SIZE $(timeout 15 du -sh . 2>/dev/null | cut -f1)"`
}

type workspaceProbe struct {
	root, owner string
	git         bool
	detected    map[string]any
}

func parseProbe(output string) workspaceProbe {
	probe := workspaceProbe{detected: map[string]any{}}
	files, commands, scripts, targets := []string{}, []string{}, []string{}, []string{}
	for _, line := range strings.Split(output, "\n") {
		key, value, _ := strings.Cut(strings.TrimRight(line, "\r"), " ")
		value = strings.TrimSpace(value)
		switch key {
		case "ROOT":
			probe.root = value
		case "OWNER":
			probe.owner = value
		case "GIT":
			probe.git = true
		case "FILE":
			files = append(files, value)
		case "CMD":
			commands = append(commands, value)
		case "PKG":
			// "build": "vite build",
			if name, command, ok := strings.Cut(value, ":"); ok {
				name = strings.Trim(strings.TrimSpace(name), `"`)
				command = strings.Trim(strings.TrimSpace(command), `",`)
				if name != "" && name != "scripts" && command != "" && command != "{" {
					scripts = append(scripts, name+": "+command)
				}
			}
		case "MAKE":
			targets = append(targets, value)
		case "COUNT":
			if count, err := strconv.Atoi(value); err == nil {
				probe.detected["files"] = count
			}
		case "SIZE":
			probe.detected["size"] = value
		}
	}
	probe.detected["markers"] = files
	probe.detected["tools"] = commands
	if len(scripts) > 0 {
		probe.detected["scripts"] = scripts
	}
	if len(targets) > 0 {
		probe.detected["makeTargets"] = targets
	}
	probe.detected["stack"] = detectStack(files)
	if servers := lspForStack(probe.detected["stack"], commands); len(servers) > 0 {
		probe.detected["languageServers"] = servers
	}
	return probe
}

// detectStack names the languages and package manager the marker files
// point to.
func detectStack(files []string) map[string]any {
	has := map[string]bool{}
	for _, file := range files {
		has[file] = true
	}
	languages := []string{}
	add := func(ok bool, name string) {
		if ok {
			languages = append(languages, name)
		}
	}
	add(has["package.json"], "javascript")
	add(has["tsconfig.json"], "typescript")
	add(has["go.mod"], "go")
	add(has["pyproject.toml"] || has["requirements.txt"] || has["setup.py"] || has["Pipfile"] || has["manage.py"], "python")
	add(has["Cargo.toml"], "rust")
	add(has["pom.xml"] || has["build.gradle"], "java")
	add(has["composer.json"] || has["artisan"], "php")
	add(has["Gemfile"], "ruby")
	stack := map[string]any{"languages": languages}
	switch {
	case has["pnpm-lock.yaml"]:
		stack["packageManager"] = "pnpm"
	case has["yarn.lock"]:
		stack["packageManager"] = "yarn"
	case has["bun.lockb"]:
		stack["packageManager"] = "bun"
	case has["package-lock.json"] || has["package.json"]:
		stack["packageManager"] = "npm"
	}
	if has["Dockerfile"] || has["docker-compose.yml"] || has["docker-compose.yaml"] || has["compose.yaml"] {
		stack["docker"] = true
	}
	return stack
}

func (d *Deps) wsList(ctx context.Context, call ai.LocalCall) (any, error) {
	if d.AI == nil {
		return nil, errors.New("workspaces are unavailable")
	}
	items, err := d.AI.Workspaces(ctx, call.UserID)
	if err != nil {
		return nil, err
	}
	if len(items) > 30 {
		items = items[:30]
	}
	return map[string]any{"workspaces": items, "count": len(items)}, nil
}

func (d *Deps) wsSummary(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	body := strings.Join([]string{
		`echo '== TREE'`,
		`find . -mindepth 1 -maxdepth 2 ` + pruneExpr() + ` -o -print 2>/dev/null | sed 's|^\./||' | sort | head -n 200`,
		`echo '== EXT'`,
		`timeout 15 find . ` + pruneExpr() + ` -o -type f -name '*.*' -print 2>/dev/null | head -n 100000 | sed 's|.*\.||' | sort | uniq -c | sort -rn | head -n 15`,
		`echo '== README'`,
		`for f in README.md README README.rst readme.md; do [ -f "$f" ] && { head -n 80 -- "$f" | cut -c1-300; break; }; done`,
		`echo '== GIT'`,
		`[ -e .git ] && git -c safe.directory='*' log --oneline --decorate -n 10 2>/dev/null`,
		`true`,
	}, "\n")
	output, _, err := d.runInWorkspace(ctx, w, body, 60*time.Second)
	if err != nil {
		return nil, err
	}
	sections := splitSections(output)
	d.AI.TouchWorkspace(ctx, call.UserID, w.ws.ID)
	tree, _ := clip(sections["TREE"])
	readme, _ := clip(maskSecrets(sections["README"]))
	return map[string]any{
		"workspace": w.ws, "tree": tree, "languages": parseExtCounts(sections["EXT"]),
		"readme": readme, "recentCommits": sections["GIT"],
	}, nil
}

// splitSections splits "== NAME" headed output.
func splitSections(output string) map[string]string {
	out := map[string]string{}
	name := ""
	var lines []string
	flush := func() {
		if name != "" {
			out[name] = strings.TrimSpace(strings.Join(lines, "\n"))
		}
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "== ") {
			flush()
			name, lines = strings.TrimSpace(strings.TrimPrefix(line, "== ")), nil
			continue
		}
		lines = append(lines, strings.TrimRight(line, "\r"))
	}
	flush()
	return out
}

func parseExtCounts(text string) []map[string]any {
	out := []map[string]any{}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || len(fields[1]) > 12 {
			continue
		}
		count, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		out = append(out, map[string]any{"ext": fields[1], "files": count})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i]["files"].(int) > out[j]["files"].(int) })
	return out
}

// workspaceError is a short line for a script failure without output.
func workspaceError(what string, result hostexec.Result) error {
	if result.TimedOut {
		return fmt.Errorf("%s timed out; narrow the path or pattern", what)
	}
	return fmt.Errorf("%s failed (exit %d)", what, result.ExitCode)
}

// WorkspaceTree and WorkspaceRead serve the workspace window (AG3 API): the
// same checks as the AI's code_tree and code_read, for the person.
func (d *Deps) WorkspaceTree(ctx context.Context, userID, role, workspaceID, dir string, depth int) (any, error) {
	// One level at a time is the file tree a person browses: it shows
	// node_modules, vendor and dist too; deeper lists (quick open) skip them.
	return forPerson(d.codeTree(ctx, ai.LocalCall{UserID: userID, Role: role, Arguments: map[string]any{"workspaceId": workspaceID, "path": dir, "depth": float64(depth), "showHidden": true, "all": depth == 1}}))
}

func (d *Deps) WorkspaceRead(ctx context.Context, userID, role, workspaceID, file string, start, lines int) (any, error) {
	return forPerson(d.codeRead(ctx, ai.LocalCall{UserID: userID, Role: role, Arguments: map[string]any{"workspaceId": workspaceID, "path": file, "startLine": float64(start), "lines": float64(lines)}}))
}

// hostTransportError is a failure to reach the host, as opposed to a refusal
// written for the person (outside the workspace, binary file and so on).
type hostTransportError struct{ error }

var errHostUnreachable = errors.New("连不上这台主机：它可能离线了，或 Agent 没有响应。到「主机」页看看它的状态，恢复后再重试")

func (e hostTransportError) Unwrap() error { return e.error }

// UserFacingError is a workspace error whose text is meant for the person.
type UserFacingError struct{ error }

func (e UserFacingError) Unwrap() error { return e.error }

// errWorkspaceRootGone: the project's folder was deleted, renamed or moved
// (found by Joan, r518: the tree only said "加载失败").
var errWorkspaceRootGone = errors.New("项目文件夹已经不存在了（可能被删除、改名或移走了）：可以从最近打开里移除它，或重新选择文件夹")

func forPerson(result any, err error) (any, error) {
	var transport hostTransportError
	if errors.As(err, &transport) {
		// The person sees what to do, not a bare "加载失败"; the transport's
		// own text (addresses, ssh output) stays in the log.
		return nil, UserFacingError{errHostUnreachable}
	}
	if err == nil || errors.Is(err, hosts.ErrDenied) || errors.Is(err, ai.ErrWorkspaceNotFound) {
		return result, err
	}
	return nil, UserFacingError{err}
}

// changeWorkspace is workspace for a call that changes something: the host
// must allow AI changes and the caller must manage it (changing code and
// running commands there is as strong as host_exec).
func (d *Deps) changeWorkspace(ctx context.Context, call ai.LocalCall) (workspaceCall, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return w, err
	}
	// A folder on the user's own computer: the person granted it to the
	// assistant in the client; there is no host level to check.
	if w.onClient() {
		return w, nil
	}
	if d.hostAccess(ctx, w.ws.HostID) == ai.HostAIReadOnly {
		return w, ai.ErrHostAIReadOnly
	}
	if d.workspaceHost == nil {
		if err := d.requireLevel(call, w.ws.HostID, hosts.LevelManage); err != nil {
			return w, err
		}
	}
	return w, nil
}

// askUnlessWritable: changes in a workspace the user already let the
// assistant change need no card (decision D1); the first one asks.
func (d *Deps) askUnlessWritable(ctx context.Context, call ai.LocalCall) bool {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return false // the tool itself reports the error
	}
	return !w.ws.Writable
}

// WorkspaceRevert puts files back as they were before the assistant changed
// them, for the person in the changes panel (the same as ws_revert; the
// person asked, so there is no card).
func (d *Deps) WorkspaceRevert(ctx context.Context, userID, role, workspaceID string, changeIDs, paths []string, runID string, force bool) (any, error) {
	if len(changeIDs) == 0 && len(paths) == 0 && strings.TrimSpace(runID) == "" {
		return nil, UserFacingError{errors.New("需要 changeIds、paths 或 runId")}
	}
	arguments := map[string]any{"workspaceId": workspaceID, "runId": runID, "force": force}
	if len(changeIDs) > 0 {
		arguments["changeIds"] = stringsToAny(changeIDs)
	}
	if len(paths) > 0 {
		arguments["paths"] = stringsToAny(paths)
	}
	return forPerson(d.wsRevert(ctx, ai.LocalCall{UserID: userID, Role: role, Arguments: arguments}))
}

func stringsToAny(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}
