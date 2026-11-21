package aitools

import (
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
		"run_command":  command,
		"run_build":    {verify: exitCodeVerified, noUndo: "构建只产生构建产物，不需要撤销"},
		"run_test":     {verify: exitCodeVerified, noUndo: "运行测试不需要撤销"},
		"run_lint":     {verify: exitCodeVerified, noUndo: "代码检查不需要撤销"},
		"deps_install": {verify: exitCodeVerified, noUndo: "依赖安装无法自动撤销；需要时删除 node_modules、.venv 等目录后重新安装"},
		"git_commit": {verify: exitCodeVerified,
			noUndo: "提交不自动撤销；需要时运行 git reset --soft HEAD~1（改动会保留）"},
		"git_branch":    {verify: exitCodeVerified, noUndo: "需要时用 git branch -d 删除分支"},
		"git_push":      {verify: exitCodeVerified, noUndo: "推送到远端后无法由面板撤销"},
		"git_pull":      {verify: exitCodeVerified, noUndo: "需要时用 git reset 回到拉取前的版本（见 git reflog）"},
		"preview_start": {verify: fieldVerified("token", "预览地址已生成；开发服务器是否应答见结果里的 ready"), undo: undoPreviewStart},
		"preview_stop":  {verify: resultVerified, noUndo: "需要时再用 preview_start 开启预览"},
	}
}

func undoPreviewStart(call ai.LocalCall, result any) ai.UndoPlan {
	token := field(asMap(result), "token")
	if token == "" {
		return ai.UndoPlan{Reason: "没有开启预览，无需撤销"}
	}
	return ai.UndoPlan{Tool: "preview_stop", Arguments: map[string]any{"workspaceId": arg(call.Arguments, "workspaceId"), "token": token}, Summary: "结束这个预览"}
}
