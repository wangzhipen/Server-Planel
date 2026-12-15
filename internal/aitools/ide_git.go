package aitools

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Source control in the code editor: the project's git status (marks in the
// tree, the changed files), a file as it is in HEAD for the diff, and the
// person's own commit, pull, push, branch switch and discard. Commands run as
// the folder's owner, like the person's terminals; a commit uses the git
// name and email set on that machine (never the panel's AI identity), so it
// is refused until they are set.

// EditorGitInput is one source-control request from the editor.
type EditorGitInput struct {
	Op      string
	Path    string
	Paths   []string
	Message string
	Branch  string
	// Ref is the pull mode ("merge", "rebase"), the side to keep ("mine",
	// "theirs") or a stash entry ("stash@{2}").
	Ref string
}

var stashRef = regexp.MustCompile(`^stash@\{[0-9]{1,3}\}$`)

// gitOperation prints which unfinished operation the repository is in, if any.
const gitOperation = `if [ -e "$(git rev-parse --git-path MERGE_HEAD)" ]; then echo "@@SP-OP merge"; elif [ -d "$(git rev-parse --git-path rebase-merge)" ] || [ -d "$(git rev-parse --git-path rebase-apply)" ]; then echo "@@SP-OP rebase"; elif [ -e "$(git rev-parse --git-path CHERRY_PICK_HEAD)" ]; then echo "@@SP-OP cherry-pick"; fi`

// gitConflictExit turns git stopping on conflicts into a normal answer
// (the editor then shows the files to resolve) instead of a failure.
func gitConflictExit(command string) string {
	return "out=$(" + command + " 2>&1); c=$?; printf '%s\\n' \"$out\"; if [ $c -ne 0 ] && printf '%s' \"$out\" | grep -qiE 'CONFLICT|could not apply|after resolving the conflicts'; then echo @@SP-CONFLICT; exit 0; fi; exit $c"
}

const (
	gitStatusMax    = 2000
	gitShowMax      = 2 << 20
	gitNetSeconds   = 120
	gitLocalSeconds = 60
)

var gitNoPrompt = "export GIT_TERMINAL_PROMPT=0 GIT_SSH_COMMAND='ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new'; "

// IDEGit runs one source-control request for the person.
func (d *Deps) IDEGit(ctx context.Context, userID, role, workspaceID string, in EditorGitInput) (any, error) {
	ctx = ideContext(ctx)
	write := map[string]bool{"commit": true, "pull": true, "push": true, "checkout": true, "create": true, "discard": true, "init": true,
		"abort": true, "continue": true, "resolve": true, "take": true, "stash-save": true, "stash-apply": true, "stash-pop": true, "stash-drop": true}[in.Op]
	read := map[string]bool{"status": true, "head": true, "branches": true, "log": true, "show": true, "stash-list": true}[in.Op]
	if !write && !read {
		return nil, UserFacingError{errors.New("不认识的 Git 操作")}
	}
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, write)
	if err != nil {
		return forPerson(nil, err)
	}
	switch in.Op {
	case "status":
		return d.gitEditorStatus(ctx, w)
	case "head":
		return d.gitEditorHead(ctx, userID, role, w, in.Path)
	case "branches":
		return d.gitEditorBranches(ctx, w)
	case "log":
		return d.gitEditorLog(ctx, w)
	case "show":
		return d.gitEditorShow(ctx, w, in.Branch)
	case "init":
		return d.gitEditorInit(ctx, w)
	case "commit":
		return d.gitEditorCommit(ctx, w, in)
	case "pull":
		return d.gitEditorPull(ctx, w, in.Ref)
	case "abort", "continue", "resolve", "take":
		return d.gitEditorConflict(ctx, w, in)
	case "stash-list", "stash-save", "stash-apply", "stash-pop", "stash-drop":
		return d.gitEditorStash(ctx, w, in)
	case "push":
		return d.gitEditorRun(ctx, w, gitNoPrompt+"if git rev-parse --abbrev-ref '@{u}' >/dev/null 2>&1; then git push 2>&1; else git push -u origin HEAD 2>&1; fi", gitNetSeconds, "push")
	case "checkout", "create":
		branch := strings.TrimSpace(in.Branch)
		if branch == "" || strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, " \t\n~^:?*[\\") || strings.Contains(branch, "..") {
			return nil, UserFacingError{errors.New("分支名不合法")}
		}
		command := "git switch -q " + shQuote(branch) + " 2>&1"
		if in.Op == "create" {
			command = "git check-ref-format --branch " + shQuote(branch) + " >/dev/null 2>&1 || { echo '分支名不合法'; exit 2; }; git switch -q -c " + shQuote(branch) + " 2>&1"
		}
		return d.gitEditorRun(ctx, w, command, gitLocalSeconds, "switch")
	default: // discard
		paths, err := gitEditorPaths(w.ws.Root, in.Paths)
		if err != nil {
			return nil, err
		}
		checks := []string{}
		for _, path := range paths {
			checks = append(checks, "git cat-file -e HEAD:./"+shQuote(path)+" 2>/dev/null || { echo "+shQuote("新文件没有可以恢复的版本："+path)+"; exit 2; }")
		}
		command := strings.Join(checks, "; ") + "; git restore --source=HEAD --staged --worktree -- " + quoteAll(paths) + " 2>&1"
		out, err := d.gitEditorRun(ctx, w, command, gitLocalSeconds, "discard")
		if err == nil {
			out["paths"] = paths
		}
		return out, err
	}
}

func quoteAll(paths []string) string {
	quoted := make([]string, len(paths))
	for index, path := range paths {
		quoted[index] = shQuote(path)
	}
	return strings.Join(quoted, " ")
}

// gitEditorPaths are workspace-relative paths, inside the workspace and
// outside the panel's own folder.
func gitEditorPaths(root string, raw []string) ([]string, error) {
	if len(raw) == 0 || len(raw) > 500 {
		return nil, UserFacingError{errors.New("要选 1 到 500 个文件")}
	}
	out := []string{}
	for _, item := range raw {
		abs, err := workspacePath(root, item)
		if err != nil || abs == root {
			return nil, UserFacingError{errWorkspacePath}
		}
		rel := relPath(root, abs)
		if rel == wsPanelDir || strings.HasPrefix(rel, wsPanelDir+"/") {
			return nil, UserFacingError{errPanelArea}
		}
		out = append(out, rel)
	}
	return out, nil
}

// gitEditorRun runs a git command in the workspace and reports its output;
// a failure becomes the person's error with git's own last lines.
func (d *Deps) gitEditorRun(ctx context.Context, w workspaceCall, command string, seconds int, failed string) (map[string]any, error) {
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, gitInRepo+command, seconds)
	if err != nil {
		return nil, forPersonErr(err)
	}
	output := strings.TrimSpace(result.output)
	if strings.Contains(output, "@@SP-NOGIT") {
		return nil, UserFacingError{errors.New("这里没有装 git")}
	}
	if strings.Contains(output, "@@SP-NOREPO") {
		return nil, UserFacingError{errors.New("这个文件夹不是 git 仓库")}
	}
	if result.timedOut {
		return nil, UserFacingError{errors.New("Git 操作超时了（网络或远端没有响应）")}
	}
	if result.exitCode != 0 {
		return nil, UserFacingError{gitFailure(failed, gitProblem(output))}
	}
	return map[string]any{"output": truncate(output, 4000)}, nil
}

// gitFailure says which step failed, with git's words (written out per step
// so each has its English).
func gitFailure(step, detail string) error {
	switch step {
	case "pull":
		return fmt.Errorf("拉取失败：%s", detail)
	case "push":
		return fmt.Errorf("推送失败：%s", detail)
	case "switch":
		return fmt.Errorf("切换分支失败：%s", detail)
	case "discard":
		return fmt.Errorf("撤销改动失败：%s", detail)
	case "merge":
		return fmt.Errorf("合并或变基失败：%s", detail)
	case "resolve":
		return fmt.Errorf("处理冲突失败：%s", detail)
	case "stash":
		return fmt.Errorf("暂存改动失败：%s", detail)
	default:
		return fmt.Errorf("提交失败：%s", detail)
	}
}

func forPersonErr(err error) error {
	_, out := forPerson(nil, err)
	return out
}

// gitProblem is the part of git's output that says what went wrong.
func gitProblem(output string) string {
	lines := []string{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "hint:") {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) > 6 {
		lines = lines[len(lines)-6:]
	}
	if len(lines) == 0 {
		return "git 没有说明原因"
	}
	return truncate(strings.Join(lines, "\n"), 600)
}

const gitInRepo = "command -v git >/dev/null 2>&1 || { echo @@SP-NOGIT; exit 0; }; git rev-parse --is-inside-work-tree >/dev/null 2>&1 || { echo @@SP-NOREPO; exit 0; }; "

// gitExcludePanel keeps the panel's own folder (snapshots, terminals,
// language servers) out of the repository. A save adds it only when the
// folder is already a repository, so one made later (the init button, git
// init in a terminal) would otherwise commit it with everything else.
const gitExcludePanel = "G=$(git rev-parse --git-common-dir 2>/dev/null) && { grep -qx '" + wsPanelDir + "/' \"$G/info/exclude\" 2>/dev/null || { mkdir -p \"$G/info\" && echo '" + wsPanelDir + "/' >> \"$G/info/exclude\"; }; }"

// GitFile is one changed file in the status.
type GitFile struct {
	Path   string `json:"path"`
	Index  string `json:"index"`
	Work   string `json:"work"`
	Status string `json:"status"`
}

func (d *Deps) gitEditorStatus(ctx context.Context, w workspaceCall) (any, error) {
	command := strings.Join([]string{
		"command -v git >/dev/null 2>&1 || { echo @@SP-NOGIT; exit 0; }",
		"git rev-parse --is-inside-work-tree >/dev/null 2>&1 || { echo @@SP-NOREPO; exit 0; }",
		"git status --porcelain=v1 --untracked-files=all -z -- . 2>/dev/null | tr '\\000' '\\n' | head -n " + strconv.Itoa(gitStatusMax*2+10),
		"echo \"@@SP-PREFIX $(git rev-parse --show-prefix 2>/dev/null)\"",
		"echo \"@@SP-BRANCH $(git branch --show-current 2>/dev/null)\"",
		"echo \"@@SP-HEAD $(git rev-parse --short HEAD 2>/dev/null)\"",
		"echo \"@@SP-TRACK $(git rev-list --left-right --count '@{u}...HEAD' 2>/dev/null)\"",
		"echo \"@@SP-UPSTREAM $(git rev-parse --abbrev-ref '@{u}' 2>/dev/null)\"",
		"echo \"@@SP-NAME $(git config user.name >/dev/null 2>&1 && git config user.email >/dev/null 2>&1 && echo yes)\"",
		gitOperation,
		"echo \"@@SP-STASH $(git stash list 2>/dev/null | wc -l)\"",
	}, "\n")
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, gitLocalSeconds)
	if err != nil {
		// A Windows computer without Git for Windows cannot run git at all:
		// answer "no git" so the editor stops asking, instead of failing
		// every status poll.
		if noWindowsGit(err) {
			return map[string]any{"git": false, "repo": false, "windowsGit": true}, nil
		}
		return forPerson(nil, err)
	}
	return parseGitStatus(result.output, result.size > commandOutputBytes), nil
}

// noWindowsGit reports the client's answer when Git for Windows is missing.
func noWindowsGit(err error) bool {
	text := err.Error()
	return strings.Contains(text, "Git for Windows") || strings.Contains(text, "git-scm.com")
}

func parseGitStatus(output string, cut bool) map[string]any {
	if strings.Contains(output, "@@SP-NOGIT") {
		return map[string]any{"git": false, "repo": false}
	}
	if strings.Contains(output, "@@SP-NOREPO") {
		return map[string]any{"git": true, "repo": false}
	}
	out := map[string]any{"git": true, "repo": true}
	prefix := ""
	files := []GitFile{}
	lines := strings.Split(output, "\n")
	skip := false
	for _, line := range lines {
		if strings.HasPrefix(line, "@@SP-") {
			key, value, _ := strings.Cut(strings.TrimPrefix(line, "@@SP-"), " ")
			value = strings.TrimSpace(value)
			switch key {
			case "PREFIX":
				prefix = value
			case "BRANCH":
				out["branch"] = value
			case "HEAD":
				out["head"] = value
			case "UPSTREAM":
				out["upstream"] = value
			case "NAME":
				out["identity"] = value == "yes"
			case "OP":
				out["operation"] = value
			case "STASH":
				if count, err := strconv.Atoi(value); err == nil {
					out["stashes"] = count
				}
			case "TRACK":
				fields := strings.Fields(value)
				if len(fields) == 2 {
					behind, _ := strconv.Atoi(fields[0])
					ahead, _ := strconv.Atoi(fields[1])
					out["behind"], out["ahead"] = behind, ahead
				}
			}
		}
	}
	for _, line := range lines {
		if skip {
			// The old name of a rename or copy.
			skip = false
			continue
		}
		if strings.HasPrefix(line, "@@SP-") || len(line) < 4 || line[2] != ' ' {
			continue
		}
		index, work, path := line[0:1], line[1:2], line[3:]
		if index == "R" || index == "C" {
			skip = true
		}
		if !strings.HasPrefix(path, prefix) {
			continue
		}
		path = strings.TrimPrefix(path, prefix)
		if path == "" || path == wsPanelDir || strings.HasPrefix(path, wsPanelDir+"/") {
			continue
		}
		if len(files) >= gitStatusMax {
			cut = true
			break
		}
		files = append(files, GitFile{Path: path, Index: index, Work: work, Status: gitStatusWord(index, work)})
	}
	out["files"] = files
	if cut {
		out["truncated"] = true
	}
	return out
}

// gitStatusWord is one word for a file's state: what the tree and the list show.
func gitStatusWord(index, work string) string {
	switch {
	case index == "?" && work == "?":
		return "untracked"
	case index == "U" || work == "U" || index == "A" && work == "A" || index == "D" && work == "D":
		return "conflict"
	case index == "A":
		return "added"
	case index == "D" || work == "D":
		return "deleted"
	case index == "R" || index == "C":
		return "renamed"
	default:
		return "modified"
	}
}

func (d *Deps) gitEditorBranches(ctx context.Context, w workspaceCall) (any, error) {
	command := gitInRepo + "echo \"@@SP-CURRENT $(git branch --show-current 2>/dev/null)\"; git for-each-ref --format='%(refname)' refs/heads refs/remotes 2>/dev/null | head -n 400"
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, gitLocalSeconds)
	if err != nil {
		return forPerson(nil, err)
	}
	if strings.Contains(result.output, "@@SP-NOGIT") || strings.Contains(result.output, "@@SP-NOREPO") {
		return nil, UserFacingError{errors.New("这个文件夹不是 git 仓库")}
	}
	current, local, remote := "", []string{}, []string{}
	for _, line := range strings.Split(result.output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "@@SP-CURRENT"):
			current = strings.TrimSpace(strings.TrimPrefix(line, "@@SP-CURRENT"))
		case strings.HasPrefix(line, "refs/heads/"):
			local = append(local, strings.TrimPrefix(line, "refs/heads/"))
		case strings.HasPrefix(line, "refs/remotes/") && !strings.HasSuffix(line, "/HEAD"):
			remote = append(remote, strings.TrimPrefix(line, "refs/remotes/"))
		}
	}
	return map[string]any{"current": current, "local": local, "remote": remote}, nil
}

// GitCommit is one commit in the history.
type GitCommit struct {
	Hash    string `json:"hash"`
	Author  string `json:"author"`
	When    string `json:"when"`
	Date    string `json:"date"`
	Subject string `json:"subject"`
}

const gitLogMax = 100

// gitEditorLog is the branch's recent history; a repository without commits
// has none.
func (d *Deps) gitEditorLog(ctx context.Context, w workspaceCall) (any, error) {
	command := gitInRepo + "git rev-parse --verify -q HEAD >/dev/null 2>&1 || exit 0; git log -n " + fmt.Sprint(gitLogMax) + " --format='@@SP-C %h%x1f%an%x1f%ar%x1f%aI%x1f%s' 2>&1"
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, gitLocalSeconds)
	if err != nil {
		return forPerson(nil, err)
	}
	if strings.Contains(result.output, "@@SP-NOGIT") || strings.Contains(result.output, "@@SP-NOREPO") {
		return nil, UserFacingError{errors.New("这个文件夹不是 git 仓库")}
	}
	return map[string]any{"commits": parseGitLog(result.output)}, nil
}

func parseGitLog(output string) []GitCommit {
	commits := []GitCommit{}
	for _, line := range strings.Split(output, "\n") {
		if !strings.HasPrefix(line, "@@SP-C ") {
			continue
		}
		parts := strings.SplitN(strings.TrimPrefix(line, "@@SP-C "), "\x1f", 5)
		if len(parts) < 5 {
			continue
		}
		commits = append(commits, GitCommit{Hash: parts[0], Author: truncate(parts[1], 120), When: parts[2], Date: parts[3], Subject: truncate(strings.TrimRight(parts[4], "\r"), 300)})
	}
	return commits
}

// gitEditorShow is one commit: its full message and the files it changed.
func (d *Deps) gitEditorShow(ctx context.Context, w workspaceCall, hash string) (any, error) {
	if !gitHash.MatchString(hash) {
		return nil, UserFacingError{errors.New("提交编号不合法")}
	}
	command := gitInRepo + "git show -s --format='%B' " + hash + " 2>&1 | head -c 8000; echo @@SP-FILES; git show --name-status --format= " + hash + " 2>&1 | head -n 500"
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, gitLocalSeconds)
	if err != nil {
		return forPerson(nil, err)
	}
	message, files := parseGitShow(result.output)
	return map[string]any{"hash": hash, "message": message, "files": files}, nil
}

func parseGitShow(output string) (string, []map[string]string) {
	message, rest, _ := strings.Cut(output, "@@SP-FILES")
	files := []map[string]string{}
	for _, line := range strings.Split(rest, "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) < 2 || fields[0] == "" {
			continue
		}
		files = append(files, map[string]string{"status": fields[0][:1], "path": fields[len(fields)-1]})
	}
	return strings.TrimSpace(message), files
}

var gitHash = regexp.MustCompile(`^[0-9a-f]{4,40}$`)

// gitEditorInit makes the project folder a repository.
func (d *Deps) gitEditorInit(ctx context.Context, w workspaceCall) (any, error) {
	command := "command -v git >/dev/null 2>&1 || { echo @@SP-NOGIT; exit 0; }; if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then echo @@SP-ALREADY; exit 0; fi; git init -q 2>&1 || exit 1; " + gitExcludePanel
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, gitLocalSeconds)
	if err != nil {
		return forPerson(nil, err)
	}
	switch {
	case strings.Contains(result.output, "@@SP-NOGIT"):
		return nil, UserFacingError{errors.New("这里没有装 git")}
	case strings.Contains(result.output, "@@SP-ALREADY"):
		return nil, UserFacingError{errors.New("这个文件夹已经是 git 仓库了")}
	case result.exitCode != 0:
		return nil, UserFacingError{fmt.Errorf("初始化仓库失败：%s", gitProblem(result.output))}
	}
	return map[string]any{"output": "ok"}, nil
}

func (d *Deps) gitEditorCommit(ctx context.Context, w workspaceCall, in EditorGitInput) (any, error) {
	message := strings.TrimSpace(in.Message)
	if message == "" || len(message) > 4000 {
		return nil, UserFacingError{errors.New("需要提交说明（不超过 4000 字符）")}
	}
	pathspec := "."
	if len(in.Paths) > 0 {
		paths, err := gitEditorPaths(w.ws.Root, in.Paths)
		if err != nil {
			return nil, err
		}
		pathspec = quoteAll(paths)
	}
	command := strings.Join([]string{
		"{ git config user.name >/dev/null 2>&1 && git config user.email >/dev/null 2>&1; } || { echo @@SP-NOIDENTITY; exit 0; }",
		gitExcludePanel,
		"git add -A -- " + pathspec + " 2>&1 || exit 1",
		"git diff --cached --quiet -- " + pathspec + " && { echo @@SP-NOTHING; exit 0; }",
		"git commit -q -m " + shQuote(message) + " -- " + pathspec + " 2>&1 || exit 1",
		"echo \"@@SP-COMMIT $(git rev-parse --short HEAD)\"",
	}, "; ")
	out, err := d.gitEditorRun(ctx, w, command, gitLocalSeconds, "commit")
	if err != nil {
		return nil, err
	}
	output, _ := out["output"].(string)
	switch {
	case strings.Contains(output, "@@SP-NOIDENTITY"):
		return nil, UserFacingError{errors.New("这台机器上的 git 还没设置提交者：在终端里用 git config --global user.name 和 git config --global user.email 设好名字和邮箱后再提交")}
	case strings.Contains(output, "@@SP-NOTHING"):
		return nil, UserFacingError{errors.New("没有需要提交的改动")}
	}
	if _, rest, ok := strings.Cut(output, "@@SP-COMMIT "); ok {
		return map[string]any{"commit": strings.TrimSpace(strings.Split(rest, "\n")[0])}, nil
	}
	return nil, UserFacingError{gitFailure("commit", gitProblem(output))}
}

// gitEditorHead is a file as it is in HEAD, for the diff against the
// working copy: absent when HEAD does not have it.
func (d *Deps) gitEditorHead(ctx context.Context, userID, role string, w workspaceCall, file string) (any, error) {
	paths, err := gitEditorPaths(w.ws.Root, []string{file})
	if err != nil {
		return nil, err
	}
	rel := paths[0]
	abs, _ := workspacePath(w.ws.Root, rel)
	if err := d.checkReadable(ai.LocalCall{UserID: userID, Role: role}, w.ws.HostID, abs); err != nil {
		return forPerson(nil, err)
	}
	// Read as the owner: git refuses a repository someone else owns.
	size, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, gitInRepo+"git cat-file -s HEAD:./"+shQuote(rel)+" 2>/dev/null || echo @@SP-ABSENT", gitLocalSeconds)
	if err != nil {
		return forPerson(nil, err)
	}
	text := strings.TrimSpace(size.output)
	out := map[string]any{"path": rel}
	switch {
	case strings.Contains(text, "@@SP-NOGIT"), strings.Contains(text, "@@SP-NOREPO"):
		return nil, UserFacingError{errors.New("这个文件夹不是 git 仓库")}
	case strings.Contains(text, "@@SP-ABSENT"):
		out["exists"], out["content"] = false, ""
		return out, nil
	}
	total, err := strconv.Atoi(text)
	if err != nil {
		return nil, UserFacingError{errors.New("读不到这个文件在 HEAD 里的版本")}
	}
	if total > gitShowMax {
		return nil, UserFacingError{errFileTooLarge}
	}
	const chunk = 40 << 10
	var data bytes.Buffer
	for offset := 0; offset < total; offset += chunk {
		// Straight from the shell, not through the command runner: its secret
		// masking must never touch the encoded file.
		command := "cd " + shQuote(w.ws.Root) + " && git show HEAD:./" + shQuote(rel) + " 2>/dev/null | dd bs=" + strconv.Itoa(chunk) + " skip=" + strconv.Itoa(offset/chunk) + " count=1 iflag=fullblock 2>/dev/null | base64 | tr -d '\\n'"
		encoded, _, err := d.runInWorkspace(ctx, w, asOwner(w.ws.Owner, command), 60*time.Second)
		if err != nil {
			return forPerson(nil, err)
		}
		piece, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
		if err != nil {
			return nil, UserFacingError{errors.New("读不到这个文件在 HEAD 里的版本")}
		}
		data.Write(piece)
	}
	out["exists"] = true
	if isBinary(data.Bytes()) || !utf8.Valid(data.Bytes()) {
		out["binary"], out["content"] = true, ""
		return out, nil
	}
	out["content"] = data.String()
	return out, nil
}
