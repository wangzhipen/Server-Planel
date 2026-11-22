package ai

import (
	"context"
	"strings"
	"time"
)

// Which workspaces a conversation works in (AG7): every run notes the
// workspaces its tools used, so the prompt can add its workspace section and
// the side panel can open a workspace before anything in it changed.

var runWorkspaceTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_run_workspaces (run_id TEXT NOT NULL, user_id TEXT NOT NULL, workspace_id TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY (run_id, workspace_id))`,
	`CREATE INDEX IF NOT EXISTS ai_run_workspaces_ws ON ai_run_workspaces (user_id, workspace_id)`,
}

func init() { extensionTables = append(extensionTables, runWorkspaceTables...) }

// NoteRunWorkspace records that the run (the request in ctx) used a
// workspace. Best effort: a run outside a stored conversation has nothing to
// note.
func (s *Service) NoteRunWorkspace(ctx context.Context, userID, workspaceID string) {
	runID := strings.TrimSpace(requestID(ctx))
	if !s.extensions() || runID == "" || strings.TrimSpace(workspaceID) == "" {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var found int
	if err := s.db.QueryRowContext(writeCtx, `SELECT COUNT(*) FROM ai_run_workspaces WHERE run_id=? AND workspace_id=?`, runID, workspaceID).Scan(&found); err != nil || found > 0 {
		return
	}
	_, _ = s.db.ExecContext(writeCtx, `INSERT INTO ai_run_workspaces (run_id, user_id, workspace_id, created_at) VALUES (?,?,?,?)`, runID, userID, workspaceID, formatTime(time.Now()))
}

// ConversationWorkspaces are the workspaces the conversation's runs used,
// most recently used first.
func (s *Service) ConversationWorkspaces(ctx context.Context, userID, conversationID string) ([]Workspace, error) {
	out := []Workspace{}
	conversationID = strings.TrimSpace(conversationID)
	if !s.extensions() || conversationID == "" {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT w.workspace_id, MAX(w.created_at) AS used FROM ai_run_workspaces w JOIN ai_runs r ON r.id = w.run_id WHERE w.user_id=? AND r.user_id=? AND r.conversation_id=? GROUP BY w.workspace_id ORDER BY used DESC LIMIT 10`, userID, userID, conversationID)
	if err != nil {
		return out, err
	}
	ids := []string{}
	for rows.Next() {
		var id, used string
		if err := rows.Scan(&id, &used); err != nil {
			rows.Close()
			return out, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	for _, id := range ids {
		if ws, err := s.Workspace(ctx, userID, id); err == nil {
			out = append(out, ws)
		}
	}
	return out, nil
}

// workspacePrompt is the system prompt's section for a conversation that
// works in workspaces (design §8). Ordinary questions never carry it.
// clientBashRoot is a Windows folder as Git Bash names it.
func clientBashRoot(root string) string {
	value := strings.ReplaceAll(root, "\\", "/")
	if len(value) >= 2 && value[1] == ':' {
		value = "/" + strings.ToLower(value[:1]) + value[2:]
	}
	return strings.TrimRight(value, "/")
}

func workspacePrompt(workspaces []Workspace) string {
	if len(workspaces) == 0 {
		return ""
	}
	lines := make([]string, 0, len(workspaces))
	for _, ws := range workspaces {
		line := "- " + ws.ID + "：主机 " + ws.HostID + " 的 " + ws.Root
		if ws.Backend == WorkspaceOnClient {
			line = "- " + ws.ID + "：用户自己电脑（Windows）上的 " + ws.Root + "；工具在这台电脑上用 Git Bash 运行，路径写成 " + clientBashRoot(ws.Root) + "，命令用 sh 语法（npm、go、python 等用 Windows 上安装的版本）；不能用 service_setup / site_proxy / ws_deploy / preview_start，要上线就把项目推到 git 或传到主机工作区；检查页面就用 run_command background=true 启动开发服务器，再用 browser_open 打开 http://localhost:端口"
		}
		if ws.Git {
			line += "（git）"
		}
		if !ws.Writable {
			line += "（第一次改动需要用户确认）"
		}
		lines = append(lines, line)
	}
	return "\n\n## 工作区模式（这次对话在主机上的项目目录里工作）\n" + strings.Join(lines, "\n") + "\n" + WorkspaceModeGuide
}

// WorkspaceModeGuide is also given with ws_open, for the run that opens the
// first workspace (its prompt was built before).
const WorkspaceModeGuide = `1. 先读懂：ws_summary → server_inspect（端口、已有站点、运行时）→ 需要时 code_tree / code_grep / code_outline / code_read。已经弄清楚的架构、端口、命令用 context_note 记下。找定义、查谁在用、看类型时优先用语言服务器：lsp_definition / lsp_references / lsp_hover / lsp_symbols（给文件、行号和这一行里的名字，比 grep 准）；没装语言服务器时它们会自动改用 grep。
2. 先写计划：todo_update 列出全部步骤；会用到的新端口、新服务、新域名写进计划。
3. 小步改、马上验证：用 code_edit / code_write 改（语言服务器在运行时，结果里的 diagnostics 会列出这次修改带来的新错误，先修好；改名用 lsp_rename，所有引用一起改），每改完一块就 run_build / run_test；失败先读 firstError 再改。同一个错误连续 3 次没修好就停下，在对话里说明原因并给出选项。
4. 预览：前端改完用 preview_start（静态站先构建；需要后端时 kind=dev），用户在右侧面板直接打开。
   亲自检查页面（在客户端里对话时有 AI 浏览器）：browser_open 打开预览地址（/ai-preview/...）或本机开发服务器（如 http://localhost:5173/）→ browser_console 看脚本错误和失败的请求 → browser_snapshot 读页面、browser_click / browser_type 走一遍主要操作 → browser_screenshot 看布局，需要时 browser_resize 看手机和深色模式。有报错或显示不对就改完再看一遍，确认没问题再告诉用户。网页版里没有 AI 浏览器，用 run_command 运行 curl 检查。
   需要长时间运行或要交互的命令（开发服务器、watch、REPL、会提问的脚手架如 npm create、ssh、数据库命令行）用终端：term_open 开一个 → term_send 输入命令或按键（waitFor 等到出现的文字）→ term_read 看新输出 → 用完 term_close。终端保持目录和环境变量；用户能在右侧工作面板看到并输入。终端在等密码时不要代填，请用户在面板里自己输入；一次性的命令仍用 run_command。
5. 上线链路：deps_install → 后端用 service_setup 建成 systemd 服务 → site_proxy 建 nginx 站点（反代到服务端口，或指向静态目录）→ 以后每次发布用 ws_deploy（静态站按版本目录发布，失败自动回滚；服务构建后重启并做健康检查）。ws_deploy 和 site_proxy 都会从主机内验证；最后提醒用户外网访问要放行安全组 / 防火墙并配好 DNS。
6. 收尾：git 仓库就 git_commit；用几句话说明改了哪些文件、访问地址、怎么回滚（ws_revert、ws_deploy rollback=true）。
新建项目时按需要选模板直接写出完整代码：静态站；Vite + React（vite.config 里 base: './'）；Node Express API；Go net/http API；Python FastAPI；前后端一体（前端构建产物由后端或 nginx 托管，API 走 /api）。后端只监听 127.0.0.1，端口从环境变量 PORT 读取。`

// conversationWorkspaces is ConversationWorkspaces for the prompt: a lookup
// that fails leaves the section out rather than the answer.
func (s *Service) conversationWorkspaces(ctx context.Context, userID, conversationID string) []Workspace {
	list, err := s.ConversationWorkspaces(ctx, userID, conversationID)
	if err != nil {
		return nil
	}
	return list
}
