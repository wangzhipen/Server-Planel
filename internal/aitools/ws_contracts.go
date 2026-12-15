package aitools

import (
	"context"
	"fmt"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Change contracts for the workspace tools (AG4). A file change is checked
// by the hash the write confirmed and undone from its snapshot; commands and
// git operations are checked by their exit code and cannot be undone by the
// panel.

func undoWorkspaceChange(call ai.LocalCall, result any) ai.UndoPlan {
	if result == nil {
		return ai.UndoPlan{}
	}
	value := asMap(result)
	id := field(value, "changeId")
	if id == "" {
		return ai.UndoPlan{Reason: "没有记录到改动，无需撤销"}
	}
	return ai.UndoPlan{
		Tool:      "ws_revert",
		Arguments: map[string]any{"workspaceId": arg(call.Arguments, "workspaceId"), "changeIds": []any{id}},
		Summary:   "把 " + field(value, "path") + " 恢复到本次运行修改之前",
	}
}

func workspaceChangeContracts() map[string]changeContract {
	file := changeContract{verify: fieldVerified("changeId", "写入后已核对文件哈希"), undo: undoWorkspaceChange}
	command := changeContract{verify: exitCodeVerified, noUndo: "命令的效果无法自动撤销；文件改动可用 ws_revert 恢复"}
	return map[string]changeContract{
		"code_edit":       file,
		"code_multi_edit": file,
		"code_write":      file,
		"code_move":       file,
		"code_delete":     file,
		"ws_revert": {verify: resultVerified,
			noUndo: "恢复前的内容已移到工作区的 .server-panel/trash/ 里，需要时可手动取回"},
		"lsp_rename":   {verify: renameVerified, undo: undoLSPRename},
		"run_command":  command,
		"term_send":    {noVerify: "终端输入的效果看返回的新输出判断", noUndo: "在终端里输入的命令无法自动撤销；文件改动可用 ws_revert 恢复"},
		"run_build":    {verify: exitCodeVerified, noUndo: "构建只产生构建产物，不需要撤销"},
		"run_test":     {verify: exitCodeVerified, noUndo: "运行测试不需要撤销"},
		"run_lint":     {verify: exitCodeVerified, noUndo: "代码检查不需要撤销"},
		"deps_install": {verify: exitCodeVerified, noUndo: "依赖安装无法自动撤销；需要时删除 node_modules、.venv 等目录后重新安装"},
		"git_commit": {verify: exitCodeVerified,
			noUndo: "提交不自动撤销；需要时运行 git reset --soft HEAD~1（改动会保留）"},
		"git_branch": {verify: exitCodeVerified, noUndo: "需要时用 git branch -d 删除分支"},
		"git_push":   {verify: exitCodeVerified, noUndo: "推送到远端后无法由面板撤销"},
		"git_pull":   {verify: exitCodeVerified, noUndo: "需要时用 git reset 回到拉取前的版本（见 git reflog）"},
		"ws_worktree": {verify: fieldVerified("workspaceId", "worktree 和分支已建好"),
			noUndo: "不需要时用 ws_worktree_discard 丢弃"},
		"ws_worktree_merge": {verify: worktreeMergeVerified,
			noUndo: "合并不自动撤销；需要时在工作区运行 git revert -m 1 <合并提交>"},
		"ws_worktree_discard": {verify: fieldVerified("worktree", "worktree 和分支已删除"), noUndo: "丢弃的 worktree 和分支无法由面板恢复"},
		"git_pr":              {verify: fieldVerified("url", "PR 已创建"), noUndo: "PR 创建后可以在平台上关闭"},
		"pr_comment":          {verify: fieldVerified("url", "评论已发表"), noUndo: "评论发表后可以在平台上删除"},
		"preview_start":       {verify: fieldVerified("token", "预览地址已生成；开发服务器是否应答见结果里的 ready"), undo: undoPreviewStart},
		"preview_stop":        {verify: resultVerified, noUndo: "需要时再用 preview_start 开启预览"},
		"service_setup":       {verify: resultVerified, undo: undoServiceSetup},
		"service_remove":      {verify: resultVerified, noUndo: "需要时再用 service_setup 建回这个服务"},
		"site_proxy":          {verify: resultVerified, undo: undoProjectDeploy},
		"ws_deploy":           {verify: resultVerified, undo: undoWsDeploy},
		"ws_create":           {verify: resultVerified, noUndo: "新建的目录不会自动删除；不需要时手动删除"},
		"project_to_workspace": {verify: resultVerified,
			noUndo: "复制到主机的文件不会自动删除；不需要时手动删除这个目录"},
	}
}

// worktreeMergeVerified: the branch was merged, there was nothing to merge,
// or a conflict stopped it with the workspace unchanged.
func worktreeMergeVerified(_ context.Context, _ ai.LocalCall, result any) ai.Verification {
	value := asMap(result)
	conflicts := 0
	switch list := value["conflicts"].(type) {
	case []string:
		conflicts = len(list)
	case []any:
		conflicts = len(list)
	}
	if conflicts > 0 {
		return ai.Verification{OK: false, Detail: fmt.Sprintf("有 %d 个文件冲突，合并已放弃，工作区没有变化", conflicts)}
	}
	if merged, _ := boolField(value, "merged"); merged {
		return ai.Verification{OK: true, Detail: "已合并，提交 " + field(value, "commit")}
	}
	return ai.Verification{OK: true, Detail: "worktree 里没有新的改动"}
}

// renameVerified: every file of an lsp_rename was written (each write
// checks the file's hash) or staged.
func renameVerified(_ context.Context, _ ai.LocalCall, result any) ai.Verification {
	value := asMap(result)
	if failed := field(value, "failedAt"); failed != "" {
		return ai.Verification{OK: false, Detail: "改到 " + failed + " 时失败：" + field(value, "error")}
	}
	if staged, _ := boolField(value, "staged"); staged {
		return ai.Verification{OK: true, Detail: "改动已放进待审区"}
	}
	files, _ := value["files"].([]any)
	return ai.Verification{OK: len(files) > 0, Detail: fmt.Sprintf("%d 个文件已写入并核对哈希", len(files))}
}

// undoLSPRename reverts every file the rename changed.
func undoLSPRename(call ai.LocalCall, result any) ai.UndoPlan {
	files, _ := asMap(result)["files"].([]any)
	ids := []any{}
	for _, file := range files {
		if id := field(asMap(file), "changeId"); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ai.UndoPlan{Reason: "没有记录到改动，无需撤销"}
	}
	return ai.UndoPlan{Tool: "ws_revert", Arguments: map[string]any{"workspaceId": arg(call.Arguments, "workspaceId"), "changeIds": ids}, Summary: fmt.Sprintf("把这次重命名改过的 %d 个文件恢复原样", len(ids))}
}

func undoPreviewStart(call ai.LocalCall, result any) ai.UndoPlan {
	token := field(asMap(result), "token")
	if token == "" {
		return ai.UndoPlan{Reason: "没有开启预览，无需撤销"}
	}
	return ai.UndoPlan{Tool: "preview_stop", Arguments: map[string]any{"workspaceId": arg(call.Arguments, "workspaceId"), "token": token}, Summary: "结束这个预览"}
}

func undoServiceSetup(call ai.LocalCall, result any) ai.UndoPlan {
	name := field(asMap(result), "name")
	if name == "" {
		return ai.UndoPlan{Reason: "没有建立服务，无需撤销"}
	}
	return ai.UndoPlan{Tool: "service_remove", Arguments: map[string]any{"workspaceId": firstNonEmpty(field(asMap(result), "workspaceId"), arg(call.Arguments, "workspaceId")), "name": name}, Summary: "停止并删除服务 " + unitName(name)}
}

// undoWsDeploy: a static release goes back to the one it replaced; a
// service or compose deployment is undone by reverting the code and
// deploying again.
func undoWsDeploy(call ai.LocalCall, result any) ai.UndoPlan {
	value := asMap(result)
	if field(value, "mode") != "static" || field(value, "target") == "" {
		return ai.UndoPlan{Reason: "服务和 compose 发布不能自动撤销：用 ws_revert 退回代码后再发布一次"}
	}
	if rolled, _ := boolField(value, "rolledBack"); rolled {
		return ai.UndoPlan{Reason: "已经回到之前的版本"}
	}
	if field(value, "replaced") == "" {
		return ai.UndoPlan{Reason: "这是第一个版本，没有可以回到的版本"}
	}
	return ai.UndoPlan{Tool: "ws_deploy", Arguments: map[string]any{"workspaceId": firstNonEmpty(field(value, "workspaceId"), arg(call.Arguments, "workspaceId")), "mode": "static", "target": field(value, "target"), "rollback": true}, Summary: "回到上一个版本：" + field(value, "target")}
}
