package aitools

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Opening a folder on the user's own computer as a workspace (DA1). The
// folder must be one the person granted to the assistant in the client; the
// same probe a host gets runs there with Git Bash.

var (
	windowsRootPattern = regexp.MustCompile(`^[A-Za-z]:[\\/]`)
	errNoClientDevice  = errors.New("打开本机文件夹需要在 Server Panel 客户端里使用 AI 助手（网页里不能访问你的电脑）")
)

// windowsFromBash turns Git Bash's /d/code/shop back into D:\code\shop.
func windowsFromBash(value string) string {
	if len(value) >= 2 && value[0] == '/' && (len(value) == 2 || value[2] == '/') {
		letter := strings.ToUpper(value[1:2])
		rest := strings.ReplaceAll(value[2:], "/", `\`)
		if rest == "" {
			rest = `\`
		}
		return letter + ":" + rest
	}
	return value
}

func cleanWindowsRoot(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if !windowsRootPattern.MatchString(value) || len(value) > 1024 || strings.ContainsAny(value, "\x00\r\n\"*?<>|") {
		return "", errors.New("本机文件夹要写成完整路径，如 D:\\code\\shop")
	}
	value = strings.TrimRight(strings.ReplaceAll(value, "/", `\`), `\`)
	if len(value) <= 2 {
		return "", errWorkspaceRoot
	}
	return strings.ToUpper(value[:1]) + value[1:], nil
}

// wsOpenLocal opens a folder on the computer the run came from (or the
// device named).
func (d *Deps) wsOpenLocal(ctx context.Context, call ai.LocalCall, deviceID, raw string) (any, error) {
	if strings.EqualFold(call.Role, "readonly") {
		return nil, errors.New("read-only accounts cannot use a workspace on their computer")
	}
	root, err := cleanWindowsRoot(raw)
	if err != nil {
		return nil, err
	}
	if deviceID = strings.TrimSpace(deviceID); deviceID == "" {
		deviceID = ai.ClientDeviceOf(ctx)
	}
	if deviceID == "" {
		return nil, errNoClientDevice
	}
	probeWS := ai.Workspace{UserID: call.UserID, Backend: ai.WorkspaceOnClient, DeviceID: deviceID, HostID: ai.ClientWorkspaceHost(deviceID), Root: root}
	w := newWorkspaceCall(probeWS, call)
	var output string
	if d.nativeFS(w) {
		// The client looks at the folder itself: no Git Bash needed (r519).
		output, _, err = d.nativeOutput(ctx, w, "probe", map[string]any{})
	} else {
		output, _, err = d.runInWorkspace(ctx, w, probeScript, 60*time.Second)
	}
	if err != nil {
		return nil, err
	}
	probe := parseProbe(output)
	if resolved := windowsFromBash(probe.root); windowsRootPattern.MatchString(resolved) {
		root = resolved
	}
	probe.detected["computer"] = "windows"
	ws, err := d.AI.SaveWorkspace(ctx, ai.Workspace{UserID: call.UserID, Backend: ai.WorkspaceOnClient, DeviceID: deviceID, Root: root, Git: probe.git, Detected: probe.detected})
	if err != nil {
		return nil, err
	}
	d.AI.NoteRunWorkspace(ctx, call.UserID, ws.ID)
	return map[string]any{"workspace": ws, "next": "先用 ws_summary 读懂项目结构，再用 code_grep / code_read 看具体代码", "howToWork": ai.WorkspaceModeGuide}, nil
}

// WorkspaceOpenLocal opens a folder the person picked in the client (the
// working-folder picker on the AI page).
func (d *Deps) WorkspaceOpenLocal(ctx context.Context, userID, role, deviceID, path string) (any, error) {
	if d.AI == nil {
		return nil, errors.New("workspaces are unavailable")
	}
	if strings.TrimSpace(deviceID) == "" {
		return nil, errNoClientDevice
	}
	return d.wsOpenLocal(ctx, ai.LocalCall{UserID: userID, Role: role, Arguments: map[string]any{}}, deviceID, path)
}
