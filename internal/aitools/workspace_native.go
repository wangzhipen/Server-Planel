package aitools

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// Native file operations for folders on a computer (r519): clients that
// offer "ws.fs" browse, read, save, create, move, delete, restore and search
// files themselves, so the code editor works on a Windows computer without
// Git for Windows. Older clients, and the tools that need a POSIX shell (git,
// run commands, the assistant's outline and history tools), still go
// through Git Bash. The client answers with the same facts the host scripts
// print, so the rest of the panel treats both alike.

const (
	nativeFSOp = "ws.fs"
	// nativeReadPiece keeps each answer well under the channel's 4 MB a
	// message (base64 adds a third).
	nativeReadPiece = 1 << 20
)

// nativeFS says whether a workspace's computer does the file operations
// natively.
func (d *Deps) nativeFS(w workspaceCall) bool {
	if !w.onClient() || w.winRoot == "" {
		return false
	}
	if d.clientNative != nil {
		return d.clientNative(nativeFSOp)
	}
	if d.clientExec != nil || d.AI == nil {
		return false
	}
	device, ok := d.AI.Clients().Device(w.call.UserID, w.ws.DeviceID)
	return ok && slices.Contains(device.Ops, nativeFSOp)
}

// clientFS runs one native file action in the workspace's folder.
func (d *Deps) clientFS(ctx context.Context, w workspaceCall, action string, args map[string]any, out any) error {
	args["action"], args["root"] = action, w.winRoot
	return d.clientOp(ctx, w.call.UserID, w.ws.DeviceID, nativeFSOp, args, out)
}

// nativeEntry is what the client says about one path.
type nativeEntry struct {
	Kind     string `json:"kind"`
	Size     int    `json:"size"`
	Digest   string `json:"digest"`
	Lines    int    `json:"lines"`
	Real     string `json:"real"`
	TooLarge bool   `json:"tooLarge"`
	Data     string `json:"data"`
}

func (d *Deps) nativeStat(ctx context.Context, w workspaceCall, abs string, withData bool, offset int) (nativeEntry, error) {
	var entry nativeEntry
	args := map[string]any{"path": relPath(w.ws.Root, abs), "max": maxWorkspaceEdit}
	if withData {
		args["withData"], args["offset"], args["length"] = true, offset, nativeReadPiece
	}
	err := d.clientFS(ctx, w, "read", args, &entry)
	return entry, err
}

// nativeReadFile is readWorkspaceFileAt on a computer.
func (d *Deps) nativeReadFile(ctx context.Context, w workspaceCall, abs string, allowPanel bool) (fileState, error) {
	state := fileState{rel: relPath(w.ws.Root, abs), digest: absentDigest}
	first, err := d.nativeStat(ctx, w, abs, true, 0)
	if err != nil {
		return state, err
	}
	state.resolve = w.ws.Root
	if real := strings.Trim(first.Real, "/"); real != "" && real != "." {
		state.resolve = w.ws.Root + "/" + real
	}
	if !allowPanel && strings.HasPrefix(state.resolve, w.ws.Root+"/"+wsPanelDir) {
		return state, errPanelArea
	}
	switch first.Kind {
	case "missing":
		return state, nil
	case "dir":
		state.exists, state.isDir = true, true
		return state, nil
	case "file":
	default:
		return state, errors.New("不是普通文件")
	}
	if first.TooLarge || first.Size > maxWorkspaceEdit {
		return state, errFileTooLarge
	}
	var data bytes.Buffer
	piece := first
	for {
		decoded, err := base64.StdEncoding.DecodeString(piece.Data)
		if err != nil {
			return state, fmt.Errorf("could not decode %s", state.rel)
		}
		data.Write(decoded)
		if data.Len() >= first.Size || len(decoded) == 0 {
			break
		}
		if piece, err = d.nativeStat(ctx, w, abs, true, data.Len()); err != nil {
			return state, err
		}
		if piece.Digest != first.Digest {
			return state, errFileChanged
		}
	}
	state.exists, state.data, state.digest = true, data.Bytes(), hostexec.Digest(data.Bytes())
	if state.digest != first.Digest {
		return state, errFileChanged
	}
	state.lines = len(splitLines(string(state.data)))
	return state, nil
}

// nativeWrite is writeWorkspaceFile on a computer.
func (d *Deps) nativeWrite(ctx context.Context, w workspaceCall, abs string, data []byte, expected string) error {
	var out struct {
		Written bool `json:"written"`
		Changed bool `json:"changed"`
	}
	if err := d.clientFS(ctx, w, "write", map[string]any{"path": relPath(w.ws.Root, abs), "data": base64.StdEncoding.EncodeToString(data), "expected": expected}, &out); err != nil {
		return err
	}
	if out.Changed {
		return errFileChanged
	}
	if !out.Written {
		return errors.New("write failed")
	}
	return nil
}

// nativeState runs an action that answers with a state word (snapshot,
// restore).
func (d *Deps) nativeState(ctx context.Context, w workspaceCall, action string, args map[string]any) (string, error) {
	var out struct {
		State string `json:"state"`
	}
	err := d.clientFS(ctx, w, action, args, &out)
	return out.State, err
}

// nativeOutput runs an action that answers with text in the host scripts'
// format (probe, tree, grep).
func (d *Deps) nativeOutput(ctx context.Context, w workspaceCall, action string, args map[string]any) (string, bool, error) {
	var out struct {
		Output    string `json:"output"`
		Truncated bool   `json:"truncated"`
		TimedOut  bool   `json:"timedOut"`
	}
	err := d.clientFS(ctx, w, action, args, &out)
	return out.Output, out.Truncated || out.TimedOut, err
}
