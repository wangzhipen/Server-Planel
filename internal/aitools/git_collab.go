package aitools

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/gitforge"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Git collaboration (DA10): worktrees for a task, pull requests on GitHub
// and Gitee with the person's own token, and reading a PR to review it.
//
// A worktree is made with `git worktree add` under the workspace's
// .server-panel/worktrees/<task> on a new branch sp/<task>, and recorded as a
// workspace of its own (ParentID, Branch), so the code tools work in it as in
// any workspace. Merging commits what is left in the worktree, merges the
// branch into the parent's current branch (--no-ff; a conflict is aborted
// and reported, never left half done) and removes the worktree.

const (
	prPatchLimit = 12_000
	prDiffLimit  = 60_000
)

// gitIdentity lets a commit or merge go through on a host where the owner
// never set a git name: then the panel's AI identity is used for it.
const gitIdentity = "{ git config user.email >/dev/null 2>&1 || set -- -c user.name='Server Panel AI' -c user.email=ai@server-panel.local; }; "

func (d *Deps) collabTools() []ai.LocalTool {
	number := map[string]any{"type": "integer", "description": "PR 编号（和 workspaceId 一起用）"}
	prTarget := func(extra map[string]any, required ...string) map[string]any {
		properties := map[string]any{"workspaceId": str("工作区 ID：用它的 origin 远端找到仓库"), "number": number, "url": str("或者直接给 PR 的网址，如 https://github.com/o/r/pull/12")}
		for key, value := range extra {
			properties[key] = value
		}
		return object(properties, required...)
	}
	return []ai.LocalTool{
		{Name: "ws_worktree", Risk: "L2", ConfirmWhen: d.askUnlessWritable, Description: "为一个任务新建分支 sp/<task> 和 git worktree（在工作区的 .server-panel/worktrees/<task>），返回一个新的 workspaceId。实验性的改动、可能要丢掉的尝试、和用户手上的改动分开做的任务放在 worktree 里：之后的 code_* / run_* 工具用新的 workspaceId。做完用 ws_worktree_merge 合并回来，或用 ws_worktree_discard 丢弃。能改文件的子 Agent 会自动各用一个 worktree。", Parameters: wsParams(map[string]any{"task": str("任务名：小写字母、数字和连字符，如 fix-login"), "from": str("从哪个版本建，默认当前 HEAD")}, "task"), Summary: func(arguments map[string]any) string {
			return "新建 worktree 和分支 " + ai.WorktreeBranchPrefix + ai.WorktreeTask(arg(arguments, "task")) + writableNote
		}, Run: d.wsWorktree},
		{Name: "ws_worktree_list", ReadOnly: true, Description: "列出一个工作区的 worktree：分支、目录、有没有未提交的改动、比当前分支多几个提交。", Parameters: wsParams(map[string]any{}), Run: d.wsWorktreeList},
		{Name: "ws_worktree_merge", Risk: "L2", ConfirmWhen: d.askUnlessWritable, Description: "把一个 worktree 的改动合并回它所属的工作区：先提交 worktree 里还没提交的改动，再把分支合并到工作区当前的分支（--no-ff）。有冲突时自动放弃合并并列出冲突的文件，不会留下合并了一半的状态。合并成功后默认删除这个 worktree 和分支。", Parameters: wsParams(map[string]any{"message": str("worktree 里还有未提交的改动时用的提交说明"), "keep": map[string]any{"type": "boolean", "description": "合并后保留 worktree 和分支"}}), Summary: func(arguments map[string]any) string {
			return "把 worktree " + arg(arguments, "workspaceId") + " 的改动合并回工作区"
		}, Run: d.wsWorktreeMerge},
		{Name: "ws_worktree_discard", Risk: "L2", Description: "丢弃一个 worktree：删除它的目录和分支，里面没合并的改动都会丢失。每次都需要用户确认。", Parameters: wsParams(map[string]any{}), Summary: func(arguments map[string]any) string {
			return "丢弃 worktree " + arg(arguments, "workspaceId") + "（目录和分支一起删除，没合并的改动会丢失）"
		}, Run: d.wsWorktreeDiscard},
		{Name: "git_pr", Risk: "L2", Description: "在 GitHub 或 Gitee 上为工作区当前的分支创建 PR（用用户自己保存的访问令牌）。默认先把分支推送到 origin（用主机上已有的 git 凭据），base 默认是仓库的默认分支。每次都需要用户确认。", Parameters: wsParams(map[string]any{"title": str("PR 标题"), "body": str("PR 说明（Markdown）：改了什么、为什么、怎么验证"), "base": str("合并到哪个分支，默认仓库的默认分支"), "draft": map[string]any{"type": "boolean", "description": "创建为草稿"}, "push": map[string]any{"type": "boolean", "description": "创建前先推送当前分支，默认 true"}}, "title"), Summary: func(arguments map[string]any) string {
			summary := "创建 PR：" + arg(arguments, "title")
			if base := arg(arguments, "base"); base != "" {
				summary += "（合并到 " + base + "）"
			}
			if push, ok := arguments["push"].(bool); !ok || push {
				summary += "\n会先把当前分支推送到 origin。"
			}
			return summary
		}, Run: d.gitPR},
		{Name: "pr_review", ReadOnly: true, Description: "读取一个 PR：标题、说明、分支、改动的文件和每个文件的 diff、已有的评论。用来审查 PR：读完按代码审查清单检查，结论用 review_findings 列出；要在 PR 上发评论用 pr_comment。", Parameters: prTarget(map[string]any{}), Run: d.prReview},
		{Name: "pr_comment", Risk: "L2", Description: "在 PR 上发表一条评论（用用户的访问令牌，以用户的名义）。每次都需要用户确认。", Parameters: prTarget(map[string]any{"body": str("评论内容（Markdown）")}, "body"), Summary: func(arguments map[string]any) string {
			target := arg(arguments, "url")
			if target == "" {
				target = "PR #" + strconv.Itoa(intArg(arguments, "number", 0, 0, 1<<30))
			}
			return "以你的名义在 " + target + " 上发表评论：\n" + truncate(arg(arguments, "body"), 500)
		}, Run: d.prComment},
	}
}

// MakeWorktree is the worktree maker the AI service uses for sub-agents.
func (d *Deps) MakeWorktree(ctx context.Context, userID, role string, parent ai.Workspace, task string) (ai.Workspace, error) {
	call := ai.LocalCall{UserID: userID, Role: role, Arguments: map[string]any{"workspaceId": parent.ID}}
	if parent.Backend != ai.WorkspaceOnClient {
		call.HostID = parent.HostID
	}
	return d.makeWorktree(ctx, call, task, "")
}

func (d *Deps) makeWorktree(ctx context.Context, call ai.LocalCall, task, from string) (ai.Workspace, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return ai.Workspace{}, err
	}
	if w.ws.ParentID != "" {
		return ai.Workspace{}, errors.New("这已经是一个 worktree：在它所属的工作区里新建")
	}
	if !ai.ValidWorktreeTask(task) {
		return ai.Workspace{}, ai.ErrWorktreeTask
	}
	rev, err := gitRev(from, "HEAD")
	if err != nil {
		return ai.Workspace{}, err
	}
	root := ai.WorktreeRoot(w.storedWorkspace(), task)
	if existing, err := d.AI.Worktrees(ctx, call.UserID, w.ws.ID); err == nil {
		for _, item := range existing {
			if item.Root == root {
				return item, nil
			}
		}
		if len(existing) >= ai.MaxWorktrees {
			return ai.Workspace{}, ai.ErrWorktreeLimit
		}
	}
	rel := ai.WorktreeDir + "/" + task
	branch := ai.WorktreeBranchPrefix + task
	command := strings.Join([]string{
		"git rev-parse --is-inside-work-tree >/dev/null 2>&1 || { echo 'ERR 不是 git 仓库'; exit 3; }",
		// The panel's folder stays out of git in every worktree: exclude is
		// shared through the common directory.
		"C=$(git rev-parse --git-common-dir) && mkdir -p \"$C/info\" && { grep -qx '.server-panel/' \"$C/info/exclude\" 2>/dev/null || echo '.server-panel/' >> \"$C/info/exclude\"; }",
		"[ ! -e " + shQuote(rel) + " ] || { echo 'ERR 这个任务的 worktree 目录已经存在'; exit 4; }",
		"! git show-ref --verify --quiet " + shQuote("refs/heads/"+branch) + " || { echo 'ERR 分支 " + branch + " 已经存在，换一个任务名'; exit 4; }",
		"mkdir -p " + shQuote(ai.WorktreeDir) + " && git worktree add -q -b " + shQuote(branch) + " " + shQuote(rel) + " " + shQuote(rev) + " && echo \"WORKTREE $(git -C " + shQuote(rel) + " rev-parse --short HEAD)\"",
	}, "\n")
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, 120)
	if err != nil {
		return ai.Workspace{}, err
	}
	if result.exitCode != 0 || !strings.Contains(result.output, "WORKTREE ") {
		return ai.Workspace{}, fmt.Errorf("新建 worktree 失败：%s", commandProblem(result.output))
	}
	ws, err := d.AI.SaveWorktree(ctx, w.storedWorkspace(), root, branch, w.ws.Detected)
	if err != nil {
		return ai.Workspace{}, err
	}
	d.AI.NoteRunWorkspace(ctx, call.UserID, ws.ID)
	return ws, nil
}

// storedWorkspace is the workspace as stored (a client workspace's root in
// its Windows form).
func (w workspaceCall) storedWorkspace() ai.Workspace {
	ws := w.ws
	if w.onClient() {
		ws.Root = w.winRoot
	}
	return ws
}

// commandProblem is the useful part of a failed command's output.
func commandProblem(output string) string {
	text := strings.TrimSpace(output)
	if index := strings.LastIndex(text, "ERR "); index >= 0 {
		text = text[index+4:]
	}
	return truncate(text, 400)
}

func (d *Deps) wsWorktree(ctx context.Context, call ai.LocalCall) (any, error) {
	task := arg(call.Arguments, "task")
	if !ai.ValidWorktreeTask(task) {
		task = ai.WorktreeTask(task)
	}
	ws, err := d.makeWorktree(ctx, call, task, arg(call.Arguments, "from"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"workspaceId": ws.ID, "parentId": ws.ParentID, "branch": ws.Branch, "root": ws.Root,
		"note": "之后在这个任务里用 workspaceId=" + ws.ID + " 调用 code_* / run_* 工具；完成后用 ws_worktree_merge 合并回来，或用 ws_worktree_discard 丢弃。"}, nil
}

// worktreeOf resolves the worktree a call names and the workspace it was
// made from (checked for changing).
func (d *Deps) worktreeOf(ctx context.Context, call ai.LocalCall) (ai.Workspace, workspaceCall, error) {
	tree, err := d.workspace(ctx, call)
	if err != nil {
		return ai.Workspace{}, workspaceCall{}, err
	}
	if tree.ws.ParentID == "" {
		return ai.Workspace{}, workspaceCall{}, ai.ErrNotWorktree
	}
	parentCall := call
	parentCall.Arguments = map[string]any{"workspaceId": tree.ws.ParentID}
	parent, err := d.changeWorkspace(ctx, parentCall)
	if err != nil {
		return ai.Workspace{}, workspaceCall{}, err
	}
	return tree.storedWorkspace(), parent, nil
}

// worktreeRel is a worktree's folder relative to its parent's root.
func worktreeRel(tree ai.Workspace) string {
	root := strings.ReplaceAll(tree.Root, `\`, "/")
	task := root[strings.LastIndex(root, "/")+1:]
	return ai.WorktreeDir + "/" + task
}

func (d *Deps) wsWorktreeList(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, err
	}
	parentID := w.ws.ID
	if w.ws.ParentID != "" {
		parentID = w.ws.ParentID
		if w, err = d.workspace(ctx, ai.LocalCall{UserID: call.UserID, Role: call.Role, HostID: call.HostID, Arguments: map[string]any{"workspaceId": parentID}}); err != nil {
			return nil, err
		}
	}
	trees, err := d.AI.Worktrees(ctx, call.UserID, parentID)
	if err != nil {
		return nil, err
	}
	items := []map[string]any{}
	if len(trees) == 0 {
		return map[string]any{"workspaceId": parentID, "worktrees": items}, nil
	}
	lines := []string{}
	for index, tree := range trees {
		rel := shQuote(worktreeRel(tree))
		lines = append(lines, "if [ -d "+rel+" ]; then echo \"WT "+strconv.Itoa(index)+" $(git -C "+rel+" status --porcelain 2>/dev/null | wc -l) $(git rev-list --count HEAD.."+shQuote(tree.Branch)+" 2>/dev/null || echo 0)\"; else echo \"WT "+strconv.Itoa(index)+" gone 0\"; fi")
	}
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, strings.Join(lines, "\n"), 60)
	if err != nil {
		return nil, err
	}
	state := map[int][]string{}
	for _, line := range strings.Split(result.output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 4 && fields[0] == "WT" {
			index, _ := strconv.Atoi(fields[1])
			state[index] = fields[2:]
		}
	}
	for index, tree := range trees {
		item := map[string]any{"workspaceId": tree.ID, "branch": tree.Branch, "root": tree.Root, "createdAt": tree.CreatedAt}
		if fields, ok := state[index]; ok {
			if fields[0] == "gone" {
				item["missing"] = true
			} else {
				dirty, _ := strconv.Atoi(fields[0])
				ahead, _ := strconv.Atoi(fields[1])
				item["uncommitted"], item["ahead"] = dirty, ahead
			}
		}
		items = append(items, item)
	}
	return map[string]any{"workspaceId": parentID, "worktrees": items}, nil
}

func (d *Deps) wsWorktreeMerge(ctx context.Context, call ai.LocalCall) (any, error) {
	keep, _ := call.Arguments["keep"].(bool)
	return d.mergeWorktree(ctx, call, arg(call.Arguments, "message"), keep)
}

// WorktreeMerge merges a worktree for the person (the work panel's button).
func (d *Deps) WorktreeMerge(ctx context.Context, userID, role, workspaceID, message string, keep bool) (any, error) {
	return userFacing(d.mergeWorktree(ctx, ai.LocalCall{UserID: userID, Role: role, Arguments: map[string]any{"workspaceId": workspaceID}}, message, keep))
}

// userFacing marks a refusal for the page (shown as written), leaving
// missing workspaces and host failures to the handler's own answers.
func userFacing(out any, err error) (any, error) {
	var transport hostTransportError
	if err == nil || errors.Is(err, ai.ErrWorkspaceNotFound) || errors.Is(err, hosts.ErrDenied) || errors.As(err, &transport) {
		return out, err
	}
	return out, UserFacingError{err}
}

func (d *Deps) mergeWorktree(ctx context.Context, call ai.LocalCall, message string, keep bool) (any, error) {
	tree, parent, err := d.worktreeOf(ctx, call)
	if err != nil {
		return nil, err
	}
	message = strings.TrimSpace(message)
	if message == "" {
		message = "worktree " + tree.Branch + " 的改动"
	}
	if len(message) > 2000 {
		return nil, errors.New("提交说明不能超过 2000 字符")
	}
	rel := shQuote(worktreeRel(tree))
	branch := shQuote(tree.Branch)
	command := strings.Join([]string{
		"[ -d " + rel + " ] || { echo 'ERR worktree 的目录不见了，用 ws_worktree_discard 清掉它'; exit 3; }",
		gitIdentity,
		"if [ -n \"$(git -C " + rel + " status --porcelain)\" ]; then git -C " + rel + " add -A && git -C " + rel + " \"$@\" commit -q -m " + shQuote(message+commitTrailer) + " || { echo 'ERR 提交 worktree 里的改动失败'; exit 4; }; fi",
		"N=$(git rev-list --count HEAD.." + branch + ")",
		"[ \"$N\" -gt 0 ] || { echo @@SP-NOTHING; exit 0; }",
		"if git \"$@\" merge -q --no-ff --no-edit -m " + shQuote("合并 "+tree.Branch+commitTrailer) + " " + branch + " >/dev/null 2>&1; then echo \"@@SP-MERGED $(git rev-parse --short HEAD) $N\"; exit 0; fi",
		"U=$(git diff --name-only --diff-filter=U)",
		"if [ -n \"$U\" ]; then echo @@SP-CONFLICT; echo \"$U\" | head -50; git merge --abort; exit 6; fi",
		"echo 'ERR 合并没有进行：工作区里有会被覆盖的未提交改动，先提交或撤销它们'; exit 5",
	}, "\n")
	result, err := d.runWorkspaceCommand(ctx, parent, parent.ws.Root, command, 180)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"worktree": tree.ID, "branch": tree.Branch, "workspaceId": parent.ws.ID, "exitCode": result.exitCode}
	switch {
	case strings.Contains(result.output, "@@SP-CONFLICT"):
		_, rest, _ := strings.Cut(result.output, "@@SP-CONFLICT")
		files := []string{}
		for _, line := range strings.Split(strings.TrimSpace(rest), "\n") {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "__") {
				files = append(files, line)
			}
		}
		out["conflicts"] = files
		out["note"] = "有冲突，合并已放弃，工作区没有变化。可以在 worktree 里先合并工作区的分支（run_command：git merge <分支>）解决冲突，再合并一次。"
		return out, nil
	case strings.Contains(result.output, "@@SP-NOTHING"):
		out["merged"] = false
		out["note"] = "worktree 里没有新的改动"
	case strings.Contains(result.output, "@@SP-MERGED "):
		_, rest, _ := strings.Cut(result.output, "@@SP-MERGED ")
		fields := strings.Fields(rest)
		out["merged"] = true
		if len(fields) >= 2 {
			out["commit"] = fields[0]
			out["commits"], _ = strconv.Atoi(fields[1])
		}
	default:
		return nil, fmt.Errorf("合并失败：%s", commandProblem(result.output))
	}
	if !keep {
		if err := d.removeWorktree(ctx, parent, tree, false); err != nil {
			out["note"] = "已合并，但删除 worktree 失败：" + err.Error()
		} else {
			out["removed"] = true
		}
	}
	return out, nil
}

// removeWorktree deletes a worktree's folder and branch and forgets it.
// force also deletes a branch that was never merged.
func (d *Deps) removeWorktree(ctx context.Context, parent workspaceCall, tree ai.Workspace, force bool) error {
	rel := shQuote(worktreeRel(tree))
	deleteFlag := "-d"
	if force {
		deleteFlag = "-D"
	}
	command := "if [ -d " + rel + " ]; then git worktree remove --force " + rel + " || rm -rf -- " + rel + "; fi; git worktree prune; if git show-ref --verify --quiet " + shQuote("refs/heads/"+tree.Branch) + "; then git branch " + deleteFlag + " " + shQuote(tree.Branch) + " >/dev/null || exit 7; fi; echo REMOVED"
	result, err := d.runWorkspaceCommand(ctx, parent, parent.ws.Root, command, 120)
	if err != nil {
		return err
	}
	if !strings.Contains(result.output, "REMOVED") {
		return errors.New(commandProblem(result.output))
	}
	return d.AI.ForgetWorkspace(ctx, tree.UserID, tree.ID)
}

func (d *Deps) wsWorktreeDiscard(ctx context.Context, call ai.LocalCall) (any, error) {
	return d.discardWorktree(ctx, call)
}

// WorktreeDiscard throws a worktree away for the person.
func (d *Deps) WorktreeDiscard(ctx context.Context, userID, role, workspaceID string) (any, error) {
	return userFacing(d.discardWorktree(ctx, ai.LocalCall{UserID: userID, Role: role, Arguments: map[string]any{"workspaceId": workspaceID}}))
}

func (d *Deps) discardWorktree(ctx context.Context, call ai.LocalCall) (any, error) {
	tree, parent, err := d.worktreeOf(ctx, call)
	if err != nil {
		return nil, err
	}
	tree.UserID = call.UserID
	if err := d.removeWorktree(ctx, parent, tree, true); err != nil {
		return nil, fmt.Errorf("丢弃 worktree 失败：%s", err.Error())
	}
	return map[string]any{"discarded": true, "worktree": tree.ID, "branch": tree.Branch, "workspaceId": parent.ws.ID}, nil
}

// forgeFor opens the person's token for a repository's platform.
func (d *Deps) forgeFor(ctx context.Context, userID string, repo gitforge.Repo) (*gitforge.Client, error) {
	token, err := d.AI.GitToken(ctx, userID, repo.Platform)
	if err != nil {
		return nil, err
	}
	client, err := gitforge.New(repo.Platform, token)
	if err != nil {
		return nil, err
	}
	if d.gitForgeBase != "" {
		client.Base = d.gitForgeBase
	}
	return client, nil
}

// workspaceRemote reads a workspace's origin remote and current branch.
func (d *Deps) workspaceRemote(ctx context.Context, w workspaceCall) (gitforge.Repo, string, error) {
	result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, "echo \"REMOTE $(git remote get-url origin 2>/dev/null)\"; echo \"BRANCH $(git rev-parse --abbrev-ref HEAD 2>/dev/null)\"", 30)
	if err != nil {
		return gitforge.Repo{}, "", err
	}
	var remote, branch string
	for _, line := range strings.Split(result.output, "\n") {
		if value, ok := strings.CutPrefix(line, "REMOTE "); ok {
			remote = strings.TrimSpace(value)
		}
		if value, ok := strings.CutPrefix(line, "BRANCH "); ok {
			branch = strings.TrimSpace(value)
		}
	}
	if remote == "" {
		return gitforge.Repo{}, "", errors.New("工作区没有 origin 远端")
	}
	repo, err := gitforge.ParseRemote(remote)
	return repo, branch, err
}

func (d *Deps) gitPR(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(arg(call.Arguments, "title"))
	if title == "" || len([]rune(title)) > 200 {
		return nil, errors.New("需要 PR 标题（不超过 200 字）")
	}
	body := arg(call.Arguments, "body")
	if len(body) > 60_000 {
		return nil, errors.New("PR 说明太长")
	}
	repo, branch, err := d.workspaceRemote(ctx, w)
	if err != nil {
		return nil, err
	}
	if branch == "" || branch == "HEAD" {
		return nil, errors.New("工作区不在某个分支上（detached HEAD），先切到一个分支")
	}
	client, err := d.forgeFor(ctx, call.UserID, repo)
	if err != nil {
		return nil, err
	}
	base := arg(call.Arguments, "base")
	if base == "" {
		info, err := client.Repository(ctx, repo)
		if err != nil {
			return nil, err
		}
		base = info.DefaultBranch
	}
	if _, err := gitRev(base, ""); err != nil || base == "" {
		return nil, errors.New("base 分支名不合法")
	}
	if base == branch {
		return nil, fmt.Errorf("当前分支就是 %s，新建一个分支（git_branch 或 ws_worktree）再创建 PR", base)
	}
	out := map[string]any{"repo": repo.Web(), "platform": repo.Platform, "head": branch, "base": base}
	if push, ok := call.Arguments["push"].(bool); !ok || push {
		result, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, "git push -u origin "+shQuote(branch)+" 2>&1", 180)
		if err != nil {
			return nil, err
		}
		if result.exitCode != 0 {
			return nil, fmt.Errorf("推送分支失败（主机上的 git 凭据可能没有推送权限）：%s", truncate(strings.TrimSpace(result.output), 600))
		}
		out["pushed"] = true
	}
	draft, _ := call.Arguments["draft"].(bool)
	pr, err := client.CreatePR(ctx, repo, gitforge.NewPR{Title: title, Body: body, Head: branch, Base: base, Draft: draft})
	if err != nil {
		return nil, err
	}
	out["number"], out["url"], out["state"] = pr.Number, pr.URL, pr.State
	return out, nil
}

// prTarget is the repository and number a PR call names.
func (d *Deps) prTarget(ctx context.Context, call ai.LocalCall) (gitforge.Repo, int, error) {
	if address := arg(call.Arguments, "url"); address != "" {
		repo, number, ok := gitforge.ParsePRURL(address)
		if !ok {
			return gitforge.Repo{}, 0, errors.New("不是 GitHub 或 Gitee 的 PR 网址")
		}
		return repo, number, nil
	}
	number := intArg(call.Arguments, "number", 0, 0, 1<<30)
	if number <= 0 {
		return gitforge.Repo{}, 0, errors.New("给出 PR 的网址，或 workspaceId 加 number")
	}
	w, err := d.workspace(ctx, call)
	if err != nil {
		return gitforge.Repo{}, 0, err
	}
	repo, _, err := d.workspaceRemote(ctx, w)
	return repo, number, err
}

func (d *Deps) prReview(ctx context.Context, call ai.LocalCall) (any, error) {
	repo, number, err := d.prTarget(ctx, call)
	if err != nil {
		return nil, err
	}
	client, err := d.forgeFor(ctx, call.UserID, repo)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	pr, err := client.PullRequest(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	files, err := client.Files(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	used := 0
	omitted := 0
	for index := range files {
		patch := files[index].Patch
		if len(patch) > prPatchLimit {
			patch = patch[:prPatchLimit] + "\n…（这个文件的 diff 太长，只保留了开头）"
		}
		if used+len(patch) > prDiffLimit {
			patch = ""
			omitted++
		}
		used += len(patch)
		files[index].Patch = patch
	}
	comments, err := client.Comments(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	if len(comments) > 40 {
		comments = comments[len(comments)-40:]
	}
	out := map[string]any{"repo": repo.Web(), "pr": pr, "files": files, "comments": comments,
		"guide": "按清单审查：正确性（边界、空值、错误处理、并发）、安全（注入、权限、密钥外泄）、项目约定、测试覆盖。结论用 review_findings 列出；用户同意后再用 pr_comment 发评论。"}
	if omitted > 0 {
		out["note"] = fmt.Sprintf("还有 %d 个文件的 diff 没放进来（总量超过上限）：需要时把 PR 分支拉到工作区里用 git_show 看", omitted)
	}
	return out, nil
}

func (d *Deps) prComment(ctx context.Context, call ai.LocalCall) (any, error) {
	body := strings.TrimSpace(arg(call.Arguments, "body"))
	if body == "" || len(body) > 60_000 {
		return nil, errors.New("评论内容不能为空，也不能太长")
	}
	repo, number, err := d.prTarget(ctx, call)
	if err != nil {
		return nil, err
	}
	client, err := d.forgeFor(ctx, call.UserID, repo)
	if err != nil {
		return nil, err
	}
	address, err := client.AddComment(ctx, repo, number, body)
	if err != nil {
		return nil, err
	}
	return map[string]any{"posted": true, "url": address, "repo": repo.Web(), "number": number}, nil
}

// SaveGitToken checks a token with its platform and keeps it for the
// person.
func (d *Deps) SaveGitToken(ctx context.Context, userID, platform, token string) (ai.GitTokenView, error) {
	platform = strings.ToLower(strings.TrimSpace(platform))
	client, err := gitforge.New(platform, strings.TrimSpace(token))
	if err != nil {
		return ai.GitTokenView{}, ai.ErrGitPlatform
	}
	if d.gitForgeBase != "" {
		client.Base = d.gitForgeBase
	}
	checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	login, err := client.User(checkCtx)
	if err != nil {
		return ai.GitTokenView{}, UserFacingError{fmt.Errorf("令牌没有通过检查：%w", err)}
	}
	view, err := d.AI.SaveGitToken(ctx, userID, platform, token, login)
	if errors.Is(err, ai.ErrGitTokenBox) || errors.Is(err, ai.ErrInvalid) {
		return view, UserFacingError{err}
	}
	return view, err
}
