package aitools

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// Workspace backends (DA0, docs/ai-desktop-agent-design-2026-11.md §2): a
// workspace lives on a Linux host (scripts through its Agent, the AG3–AG7
// tools) or in a folder on the user's own computer (native operations
// through the Windows client's channel). Tools reach either through the
// backend; one that has no client form yet refuses a client workspace with a
// clear message instead of sending a shell script to Windows.

var (
	errClientWorkspaceTool = errors.New("这个工作区在你的电脑上，这个工具还不能在本机工作区使用")
	errHostWorkspaceOp     = errors.New("this operation runs only in a workspace on your computer")
)

type workspaceBackend interface {
	kind() string
	// authorize checks the caller may work in the workspace.
	authorize(ctx context.Context, d *Deps, call ai.LocalCall, ws ai.Workspace) error
	// script runs a POSIX script in the root (resolveScript prepended).
	script(ctx context.Context, d *Deps, w workspaceCall, body string, timeout time.Duration) (hostexec.Result, error)
	// put writes a whole file (an absolute path already checked).
	put(ctx context.Context, d *Deps, w workspaceCall, file string, data []byte) error
	// op runs a native operation and decodes its result into out.
	op(ctx context.Context, d *Deps, w workspaceCall, name string, args, out any) error
}

func backendOf(ws ai.Workspace) workspaceBackend {
	if ws.Backend == ai.WorkspaceOnClient {
		return clientBackend{}
	}
	return hostBackend{}
}

// hostBackend: a Linux host, as AG3–AG7 built it.
type hostBackend struct{}

func (hostBackend) kind() string { return ai.WorkspaceOnHost }

func (hostBackend) authorize(ctx context.Context, d *Deps, call ai.LocalCall, ws ai.Workspace) error {
	return d.linuxHostForAI(ctx, call, ws.HostID)
}

func (hostBackend) script(ctx context.Context, d *Deps, w workspaceCall, body string, timeout time.Duration) (hostexec.Result, error) {
	script := resolveScript(w.ws.Root) + body
	switch {
	case d.workspaceRun != nil:
		return d.workspaceRun(ctx, w.ws.HostID, script)
	case d.Exec == nil:
		return hostexec.Result{}, errors.New("host execution is unavailable")
	default:
		return d.Exec.Run(ctx, d.user(w.call), w.ws.HostID, script, timeout)
	}
}

func (hostBackend) put(ctx context.Context, d *Deps, w workspaceCall, file string, data []byte) error {
	if d.workspaceWrite != nil {
		return d.workspaceWrite(file, data)
	}
	if d.Exec == nil {
		return errors.New("host execution is unavailable")
	}
	return d.Exec.WriteFile(ctx, d.user(w.call), w.ws.HostID, file, data)
}

func (hostBackend) op(context.Context, *Deps, workspaceCall, string, any, any) error {
	return errHostWorkspaceOp
}

// clientBackend: a folder on the user's computer, through the Windows
// client. The client checks every path against the folders the person
// granted; the panel never sends it a shell script.
type clientBackend struct{}

func (clientBackend) kind() string { return ai.WorkspaceOnClient }

func (clientBackend) authorize(_ context.Context, d *Deps, call ai.LocalCall, ws ai.Workspace) error {
	// The workspace row is the caller's (looked up by user); the channel
	// reaches only that user's devices. Read-only accounts get no local
	// workspace: it can change the computer.
	if strings.EqualFold(call.Role, "readonly") {
		return errors.New("read-only accounts cannot use a workspace on their computer")
	}
	if ws.DeviceID == "" {
		return ai.ErrWorkspaceNotFound
	}
	return nil
}

// script runs the same script a host would, with Git Bash in the folder
// (DA1): ws.Root is the folder as Git Bash names it, winRoot as Windows does.
func (clientBackend) script(ctx context.Context, d *Deps, w workspaceCall, body string, timeout time.Duration) (hostexec.Result, error) {
	if w.winRoot == "" {
		return hostexec.Result{}, errClientWorkspaceTool
	}
	seconds := int(timeout / time.Second)
	if seconds <= 0 {
		seconds = 120
	}
	started := time.Now()
	var out struct {
		Output   string `json:"output"`
		ExitCode int    `json:"exitCode"`
		TimedOut bool   `json:"timedOut"`
	}
	if err := d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "ws.sh", map[string]any{"root": w.winRoot, "script": resolveScript(w.ws.Root) + body, "seconds": seconds}, &out); err != nil {
		return hostexec.Result{}, err
	}
	return hostexec.Result{HostID: w.ws.HostID, Output: out.Output, ExitCode: out.ExitCode, TimedOut: out.TimedOut, Transport: "client", DurationMS: time.Since(started).Milliseconds()}, nil
}

// put writes a whole file natively on the computer.
func (clientBackend) put(ctx context.Context, d *Deps, w workspaceCall, file string, data []byte) error {
	if w.winRoot == "" {
		return errClientWorkspaceTool
	}
	return d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, "ws.put", map[string]any{"root": w.winRoot, "file": file, "data": base64.StdEncoding.EncodeToString(data)}, nil)
}

func (clientBackend) op(ctx context.Context, d *Deps, w workspaceCall, name string, args, out any) error {
	return d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, name, args, out)
}

// clientOp runs an operation on one of the user's computers.
func (d *Deps) clientOp(ctx context.Context, userID, deviceID, name string, args, out any) error {
	if d.clientExec != nil {
		return d.clientExec(ctx, userID, deviceID, name, args, out)
	}
	if d.AI == nil {
		return ai.ErrClientOffline
	}
	return d.AI.Clients().Exec(ctx, userID, deviceID, name, args, out)
}
