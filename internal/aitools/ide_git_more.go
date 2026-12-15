package aitools

import (
	"context"
	"errors"
	"strings"
)

// Pulls that do not fast-forward, conflicts and the stash in the code
// editor's source control. A pull first tries to fast-forward; when the
// branches have diverged the editor asks whether to merge or rebase. A merge,
// rebase or stash that stops on conflicts is a normal answer: the files are
// marked, the editor shows each conflict with buttons to keep one side or
// both, and the person marks a file resolved, then continues or aborts.

const (
	gitNoOperation = "echo '没有进行中的合并或变基'; exit 2"
	gitInMerge     = `[ -e "$(git rev-parse --git-path MERGE_HEAD)" ]`
	gitInRebase    = `{ [ -d "$(git rev-parse --git-path rebase-merge)" ] || [ -d "$(git rev-parse --git-path rebase-apply)" ]; }`
	gitInPick      = `[ -e "$(git rev-parse --git-path CHERRY_PICK_HEAD)" ]`
)

// gitPullCommand pulls: fast-forward only (mode ""), or merging or rebasing
// when the person chose so after the branches diverged.
func gitPullCommand(mode string) (string, error) {
	switch mode {
	case "":
		return gitNoPrompt + "out=$(git pull --ff-only 2>&1); c=$?; printf '%s\\n' \"$out\"; if [ $c -ne 0 ] && printf '%s' \"$out\" | grep -qiE 'not possible to fast-forward|diverg|cannot fast-forward'; then echo @@SP-DIVERGED; exit 0; fi; exit $c", nil
	case "merge":
		return gitNoPrompt + gitConflictExit("git pull --no-rebase --no-edit"), nil
	case "rebase":
		return gitNoPrompt + gitConflictExit("git pull --rebase --autostash"), nil
	}
	return "", UserFacingError{errors.New("不认识的拉取方式")}
}

// gitConflictCommand continues or aborts the merge, rebase or cherry-pick in
// progress ("abort", "continue"), marks files resolved ("resolve") or keeps
// one side of them ("take" with "mine" or "theirs"); quoted are the files.
func gitConflictCommand(op, side, quoted string) (string, error) {
	switch op {
	case "abort":
		return "if " + gitInMerge + "; then git merge --abort 2>&1; elif " + gitInRebase + "; then git rebase --abort 2>&1; elif " + gitInPick + "; then git cherry-pick --abort 2>&1; else " + gitNoOperation + "; fi", nil
	case "continue":
		return strings.Join([]string{
			"[ -z \"$(git diff --name-only --diff-filter=U)\" ] || { echo '还有冲突的文件没有标记为已解决'; exit 2; }",
			"{ git config user.name >/dev/null 2>&1 && git config user.email >/dev/null 2>&1; } || { echo '先在这台机器上设置 git 的用户名和邮箱'; exit 2; }",
			gitConflictExit("if " + gitInMerge + "; then git commit --no-edit; elif " + gitInRebase + "; then GIT_EDITOR=true git rebase --continue; elif " + gitInPick + "; then GIT_EDITOR=true git cherry-pick --continue; else " + gitNoOperation + "; fi"),
		}, "; "), nil
	case "resolve":
		return "left=$(grep -lE '^(<<<<<<<|>>>>>>>)( |$)' -- " + quoted + " 2>/dev/null); [ -z \"$left\" ] || { echo \"文件里还有冲突标记：$left\"; exit 2; }; git add -A -- " + quoted + " 2>&1", nil
	case "take":
		// "mine" is the branch being worked on. In a rebase git calls the
		// commits being replayed "theirs", so the sides swap.
		mine, other := "ours", "theirs"
		switch side {
		case "mine":
		case "theirs":
			mine, other = other, mine
		default:
			return "", UserFacingError{errors.New("要选保留哪一边")}
		}
		return "side=" + mine + "; if " + gitInRebase + "; then side=" + other + "; fi; git checkout --$side -- " + quoted + " 2>&1 && git add -A -- " + quoted + " 2>&1", nil
	}
	return "", UserFacingError{errors.New("不认识的 Git 操作")}
}

// gitStashCommand lists, saves, applies, pops or drops stashed changes.
func gitStashCommand(op, message, ref string) (string, error) {
	switch op {
	case "stash-list":
		return "git stash list --format='%gd%x09%cr%x09%s' 2>&1 | head -n 50", nil
	case "stash-save":
		message = strings.TrimSpace(message)
		if len(message) > 200 || strings.ContainsAny(message, "\n\r") {
			return "", UserFacingError{errors.New("暂存说明要在一行以内（不超过 200 字符）")}
		}
		push := "git stash push -u"
		if message != "" {
			push += " -m " + shQuote(message)
		}
		return gitExcludePanel + "; out=$(" + push + " 2>&1); c=$?; printf '%s\\n' \"$out\"; printf '%s' \"$out\" | grep -q 'No local changes to save' && { echo '没有可以暂存的改动'; exit 2; }; exit $c", nil
	}
	if !stashRef.MatchString(ref) {
		return "", UserFacingError{errors.New("要选一条暂存的改动")}
	}
	switch op {
	case "stash-drop":
		return "git stash drop " + shQuote(ref) + " 2>&1", nil
	case "stash-apply", "stash-pop":
		return gitConflictExit("git stash " + strings.TrimPrefix(op, "stash-") + " " + shQuote(ref)), nil
	}
	return "", UserFacingError{errors.New("不认识的 Git 操作")}
}

// gitMarked turns the markers a command printed into flags.
func gitMarked(out map[string]any) map[string]any {
	text, _ := out["output"].(string)
	for marker, flag := range map[string]string{"@@SP-DIVERGED": "diverged", "@@SP-CONFLICT": "conflict"} {
		if strings.Contains(text, marker) {
			out[flag] = true
			text = strings.ReplaceAll(text, marker, "")
		}
	}
	out["output"] = strings.TrimSpace(text)
	return out
}

func (d *Deps) gitEditorPull(ctx context.Context, w workspaceCall, mode string) (any, error) {
	command, err := gitPullCommand(mode)
	if err != nil {
		return nil, err
	}
	out, err := d.gitEditorRun(ctx, w, command, gitNetSeconds, "pull")
	if err != nil {
		return nil, err
	}
	return gitMarked(out), nil
}

func (d *Deps) gitEditorConflict(ctx context.Context, w workspaceCall, in EditorGitInput) (any, error) {
	quoted, paths := "", []string(nil)
	if in.Op == "resolve" || in.Op == "take" {
		var err error
		if paths, err = gitEditorPaths(w.ws.Root, in.Paths); err != nil {
			return nil, err
		}
		quoted = quoteAll(paths)
	}
	command, err := gitConflictCommand(in.Op, in.Ref, quoted)
	if err != nil {
		return nil, err
	}
	step := "merge"
	if paths != nil {
		step = "resolve"
	}
	out, err := d.gitEditorRun(ctx, w, command, gitLocalSeconds, step)
	if err != nil {
		return nil, err
	}
	if paths != nil {
		out["paths"] = paths
	}
	return gitMarked(out), nil
}

// GitStash is one stashed set of changes.
type GitStash struct {
	Ref     string `json:"ref"`
	When    string `json:"when"`
	Message string `json:"message"`
}

func parseGitStashes(text string) []GitStash {
	stashes := []GitStash{}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.SplitN(strings.TrimRight(line, "\r"), "\t", 3)
		if len(fields) == 3 && stashRef.MatchString(fields[0]) {
			stashes = append(stashes, GitStash{Ref: fields[0], When: fields[1], Message: fields[2]})
		}
	}
	return stashes
}

func (d *Deps) gitEditorStash(ctx context.Context, w workspaceCall, in EditorGitInput) (any, error) {
	command, err := gitStashCommand(in.Op, in.Message, in.Ref)
	if err != nil {
		return nil, err
	}
	out, err := d.gitEditorRun(ctx, w, command, gitLocalSeconds, "stash")
	if err != nil {
		return nil, err
	}
	if in.Op == "stash-list" {
		text, _ := out["output"].(string)
		return map[string]any{"stashes": parseGitStashes(text)}, nil
	}
	return gitMarked(out), nil
}
