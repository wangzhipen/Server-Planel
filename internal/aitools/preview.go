package aitools

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Previews of a workspace (AG6, decision D4): built files are read from the
// host per request; a dev server runs on the host's loopback as the
// workspace owner and the panel proxies to it through the Agent tunnel
// (WebSocket included, for hot reload). Nothing is opened on the host's
// firewall. /ai-preview/{token}/ is the address; see internal/web/ai_preview.go.

var errPreviewDial = errors.New("预览需要通过 Agent 或 SSH 连接主机")

var viteCommand = regexp.MustCompile(`\bvite\b`)

func (d *Deps) previewTools() []ai.LocalTool {
	return []ai.LocalTool{
		{Name: "preview_start", Risk: "L2", ConfirmWhen: d.askForPreview, Description: "为工作区开一个预览，用户可在工作面板或新标签里打开。kind=static：直接读主机上构建好的文件（默认依次找 dist、build、out、public 里的 index.html，可用 dir 指定）；kind=dev：以目录属主身份在后台运行开发服务器（默认 package.json 的 dev 脚本，只监听 127.0.0.1），面板经 Agent 隧道代理，支持热更新。预览地址带 /ai-preview/<token>/ 前缀：Vite 会自动带上 --base；其他框架请让页面使用相对路径或读取 BASE_PATH 环境变量。静态构建建议用相对 base（如 vite build --base=./）。", Parameters: wsParams(map[string]any{
			"kind":    map[string]any{"type": "string", "enum": []string{"static", "dev"}, "description": "static 或 dev"},
			"dir":     str("static：相对工作区根的站点目录"),
			"command": str("dev：启动开发服务器的命令，默认 dev 脚本"),
			"port":    integer("dev：开发服务器端口，默认 Vite 5173，其他 3000"),
		}, "kind"), Summary: func(arguments map[string]any) string {
			if arg(arguments, "kind") == "dev" {
				return "在工作区启动开发服务器用于预览：" + firstNonEmpty(arg(arguments, "command"), "dev 脚本") + "\n确认后，同样的命令在这个工作区不再询问。"
			}
			return "预览工作区的静态文件"
		}, Run: d.previewStart},
		{Name: "preview_stop", Risk: "L1", NeedsConfirm: func(map[string]any) bool { return false }, Description: "结束工作区的预览：停止开发服务器，预览地址失效。", Parameters: wsParams(map[string]any{"token": str("可选：只结束这个预览")}), Run: d.previewStop},
	}
}

// askForPreview: a static preview only reads; a dev server is a command,
// asked once per workspace like run_command.
func (d *Deps) askForPreview(ctx context.Context, call ai.LocalCall) bool {
	if arg(call.Arguments, "kind") != "dev" {
		return false
	}
	w, err := d.hostWorkspace(ctx, call)
	if err != nil {
		return false
	}
	command, _, err := devCommand(w.ws, arg(call.Arguments, "command"))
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

// devCommand is the command that starts the workspace's dev server, and
// whether it is Vite (which takes the preview prefix as --base).
func devCommand(ws ai.Workspace, command string) (string, bool, error) {
	command = strings.TrimSpace(command)
	scripts := map[string]string{}
	for _, item := range anyStringList(ws.Detected["scripts"]) {
		name, body, _ := strings.Cut(item, ":")
		scripts[strings.TrimSpace(name)] = strings.TrimSpace(body)
	}
	stack, _ := ws.Detected["stack"].(map[string]any)
	manager, _ := stack["packageManager"].(string)
	if manager == "" {
		manager = "npm"
	}
	if command == "" {
		for _, name := range []string{"dev", "start", "serve"} {
			if body, ok := scripts[name]; ok {
				return manager + " run " + name, viteCommand.MatchString(body), nil
			}
		}
		return "", false, errors.New("没有 dev / start 脚本；用 command 指定启动开发服务器的命令")
	}
	if len(command) > 1000 || strings.ContainsAny(command, "\x00\r\n") {
		return "", false, errors.New("command 需要一行到 1000 字符")
	}
	vite := viteCommand.MatchString(command)
	for name, body := range scripts {
		if strings.HasSuffix(command, " run "+name) && viteCommand.MatchString(body) {
			vite = true
		}
	}
	return command, vite, nil
}

// withBase passes the preview prefix and loopback address to a Vite server.
func withBase(command, prefix string, port int, vite bool) string {
	env := "HOST=127.0.0.1 PORT=" + strconv.Itoa(port) + " BASE_PATH=" + shQuote(prefix) + " "
	if !vite {
		return "export " + env + "&& " + command
	}
	args := " --host 127.0.0.1 --port " + strconv.Itoa(port) + " --strictPort --base " + shQuote(prefix)
	if regexp.MustCompile(` run [A-Za-z0-9:_.-]+$`).MatchString(command) {
		args = " --" + args
	}
	return "export " + env + "&& " + command + args
}

func (d *Deps) previewStart(ctx context.Context, call ai.LocalCall) (any, error) {
	kind := arg(call.Arguments, "kind")
	if kind == "dev" {
		return d.previewDev(ctx, call)
	}
	if kind != "static" {
		return nil, errors.New("kind 需要是 static 或 dev")
	}
	w, err := d.hostWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	dir := arg(call.Arguments, "dir")
	if dir == "" {
		output, _, err := d.runInWorkspace(ctx, w, "for d in dist build out public .; do if [ -f "+shQuote(w.ws.Root)+"/$d/index.html ]; then echo \"FOUND $d\"; break; fi; done", 20*time.Second)
		if err != nil {
			return nil, err
		}
		found := strings.TrimSpace(strings.TrimPrefix(lastLine(output), "FOUND "))
		if !strings.HasPrefix(lastLine(output), "FOUND ") {
			return nil, errors.New("没有找到 index.html（找过 dist、build、out、public 和根目录）；先构建，或用 dir 指定站点目录")
		}
		dir = found
	}
	abs, err := w.targetPath(dir)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(abs, w.ws.Root+"/"+wsPanelDir) {
		return nil, errPanelArea
	}
	preview, err := d.AI.SavePreview(ctx, ai.Preview{UserID: call.UserID, Role: call.Role, WorkspaceID: w.ws.ID, HostID: w.ws.HostID, Kind: "static", Dir: abs})
	if err != nil {
		return nil, err
	}
	return map[string]any{"url": ai.PreviewPrefix(preview.Token), "token": preview.Token, "kind": "static", "dir": relPath(w.ws.Root, abs), "expiresAt": preview.ExpiresAt, "ready": true, "note": "预览已就绪，用户可在工作面板的「预览」里打开；修改文件后刷新即可看到。"}, nil
}

func (w workspaceCall) targetPath(value string) (string, error) {
	return workspacePath(w.ws.Root, value)
}

func (d *Deps) previewDev(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.hostChangeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	command, vite, err := devCommand(w.ws, arg(call.Arguments, "command"))
	if err != nil {
		return nil, err
	}
	defaultPort := 3000
	if vite {
		defaultPort = 5173
	}
	port := intArg(call.Arguments, "port", defaultPort, 1024, 65535)
	// One dev server per workspace: an earlier one stops first.
	d.stopWorkspacePreviews(ctx, w, "")
	token := ai.NewPreviewToken()
	prefix := ai.PreviewPrefix(token)
	job, err := d.startWorkspaceJob(ctx, w, w.ws.Root, withBase(command, prefix, port, vite))
	if err != nil {
		return nil, err
	}
	jobID := field(job, "jobId")
	preview, err := d.AI.SavePreview(ctx, ai.Preview{Token: token, UserID: call.UserID, Role: call.Role, WorkspaceID: w.ws.ID, HostID: w.ws.HostID, Kind: "dev", Port: port, JobID: jobID, KeepPrefix: vite, Command: command})
	if err != nil {
		return nil, err
	}
	_ = d.AI.TrustWorkspaceCommand(ctx, call.UserID, w.ws.ID, command)
	ready := d.waitForPort(ctx, call, w.ws.HostID, port, 60*time.Second)
	out := map[string]any{"url": prefix, "token": preview.Token, "kind": "dev", "port": port, "command": command, "hostId": w.ws.HostID, "jobId": jobID, "ready": ready, "expiresAt": preview.ExpiresAt}
	if ready {
		out["note"] = "开发服务器已在 127.0.0.1:" + strconv.Itoa(port) + " 运行，用户可在工作面板的「预览」里打开。"
	} else {
		out["note"] = "开发服务器还没在端口 " + strconv.Itoa(port) + " 上应答：用 host_job_status（hostId + jobId）看输出，确认端口和启动错误。"
	}
	return out, nil
}

// waitForPort waits until something answers on the host's loopback port.
func (d *Deps) waitForPort(ctx context.Context, call ai.LocalCall, hostID string, port int, limit time.Duration) bool {
	if d.PreviewDial == nil {
		return false
	}
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		attempt, cancel := context.WithTimeout(ctx, 8*time.Second)
		conn, err := d.PreviewDial(attempt, d.user(call), hostID, "127.0.0.1:"+strconv.Itoa(port))
		cancel()
		if err == nil {
			_ = conn.Close()
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(2 * time.Second):
		}
	}
	return false
}

func (d *Deps) previewStop(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.hostWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	stopped := d.stopWorkspacePreviews(ctx, w, arg(call.Arguments, "token"))
	return map[string]any{"stopped": stopped, "verified": true}, nil
}

// stopWorkspacePreviews ends the user's previews of a workspace (one when
// token is given), stopping their dev servers.
func (d *Deps) stopWorkspacePreviews(ctx context.Context, w workspaceCall, token string) int {
	items, err := d.AI.WorkspacePreviews(ctx, w.call.UserID, w.ws.ID)
	if err != nil {
		return 0
	}
	count := 0
	for _, item := range items {
		if token != "" && item.Token != token {
			continue
		}
		if item.JobID != "" {
			_, _, _ = d.runInWorkspace(ctx, w, jobStopScript(jobDir, item.JobID), 20*time.Second)
		}
		_ = d.AI.DeletePreview(ctx, w.call.UserID, item.Token)
		count++
	}
	return count
}

// StopPreview ends one preview for the person (the window's stop button).
func (d *Deps) StopPreview(ctx context.Context, userID, role, workspaceID, token string) error {
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, false)
	if err != nil {
		return err
	}
	if d.stopWorkspacePreviews(ctx, w, token) == 0 {
		return ai.ErrPreviewNotFound
	}
	return nil
}

// ResolvePreview is a live preview with its owner's access checked again.
func (d *Deps) ResolvePreview(ctx context.Context, token string) (ai.Preview, error) {
	if d.AI == nil {
		return ai.Preview{}, ai.ErrPreviewNotFound
	}
	preview, err := d.AI.PreviewByToken(ctx, token)
	if err != nil {
		return preview, err
	}
	if _, err := d.personWorkspace(ctx, preview.UserID, preview.Role, preview.WorkspaceID, false); err != nil {
		return ai.Preview{}, ai.ErrPreviewNotFound
	}
	return preview, nil
}

// PreviewFile reads one file of a static preview; a path without a file
// (a client-side route) gets the site's index.html.
func (d *Deps) PreviewFile(ctx context.Context, preview ai.Preview, rel string) ([]byte, string, error) {
	w, err := d.personWorkspace(ctx, preview.UserID, preview.Role, preview.WorkspaceID, false)
	if err != nil {
		return nil, "", err
	}
	clean := path.Clean("/" + rel)
	abs := path.Clean(preview.Dir + clean)
	if abs != preview.Dir && !strings.HasPrefix(abs, preview.Dir+"/") {
		return nil, "", ai.ErrPreviewNotFound
	}
	candidates := []string{abs}
	if strings.HasSuffix(rel, "/") || rel == "" {
		candidates = []string{abs + "/index.html"}
	} else if path.Ext(clean) == "" {
		candidates = append(candidates, abs+"/index.html", preview.Dir+"/index.html")
	}
	for _, candidate := range candidates {
		state, err := d.readWorkspaceFile(ctx, w, candidate)
		if err != nil {
			if errors.Is(err, errPanelArea) {
				return nil, "", ai.ErrPreviewNotFound
			}
			return nil, "", err
		}
		if state.exists && !state.isDir {
			return state.data, candidate, nil
		}
	}
	return nil, "", ai.ErrPreviewNotFound
}

// DialPreview connects to a dev preview's port on the host.
func (d *Deps) DialPreview(ctx context.Context, preview ai.Preview) (net.Conn, error) {
	if d.PreviewDial == nil {
		return nil, errPreviewDial
	}
	if preview.Kind != "dev" || preview.Port <= 0 {
		return nil, fmt.Errorf("not a dev preview")
	}
	return d.PreviewDial(ctx, hosts.User{ID: preview.UserID, Role: preview.Role}, preview.HostID, "127.0.0.1:"+strconv.Itoa(preview.Port))
}
