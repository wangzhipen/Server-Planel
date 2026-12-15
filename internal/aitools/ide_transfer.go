package aitools

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

// Moving files between the person's computer and the project: an upload
// writes a file through the normal save (so it can be undone like any
// edit), and a download hands back a file, or a server folder packed as
// .tar.gz, as base64. Both stay within the editor's 4 MiB limit.

var errPackTooLarge = errors.New("打包后超过 4 MB，请下载里面的文件，或在终端里打包")

// IDEFileTransfer uploads ("upload": content is base64; an existing file is
// only replaced with overwrite) or downloads ("download") one file or folder.
func (d *Deps) IDEFileTransfer(ctx context.Context, userID, role, workspaceID, op, file, content string, overwrite bool) (any, error) {
	ctx = ideContext(ctx)
	switch op {
	case "upload":
		data, err := base64.StdEncoding.DecodeString(content)
		if err != nil {
			return nil, UserFacingError{errors.New("上传的内容读不出来")}
		}
		expected := absentDigest
		if overwrite {
			expected = ""
		}
		result, err := d.WorkspaceSave(ctx, userID, role, workspaceID, file, string(data), expected)
		var conflict SaveConflict
		if errors.As(err, &conflict) {
			return map[string]any{"path": strings.Trim(file, "/"), "exists": true}, nil
		}
		return result, err
	case "download":
		return d.ideDownload(ctx, userID, role, workspaceID, file)
	}
	return nil, UserFacingError{errors.New("不认识的文件操作")}
}

func (d *Deps) ideDownload(ctx context.Context, userID, role, workspaceID, file string) (any, error) {
	w, err := d.personWorkspace(ctx, userID, role, workspaceID, false)
	if err != nil {
		return nil, err
	}
	abs, err := workspacePath(w.ws.Root, file)
	if err != nil {
		return nil, UserFacingError{err}
	}
	state, err := d.readWorkspaceFile(ctx, w, abs)
	if err != nil {
		return forPerson(nil, err)
	}
	if !state.exists {
		return nil, UserFacingError{errors.New("文件不存在")}
	}
	name := path.Base(abs)
	if abs == w.ws.Root {
		name = path.Base(w.ws.Root)
	}
	if !state.isDir {
		return map[string]any{"name": name, "size": len(state.data), "content": base64.StdEncoding.EncodeToString(state.data)}, nil
	}
	if d.nativeFS(w) {
		return nil, UserFacingError{errors.New("电脑上的文件夹不用下载，在资源管理器里就能打开")}
	}
	// Packed in the panel's own folder of the project, read, then removed.
	pack := w.ws.Root + "/" + wsPanelDir + "/tmp/download-" + randomHex(6) + ".tar.gz"
	body := fmt.Sprintf("inside %s\nmkdir -p -- %s && tar -czf %s -C \"$P\" %s . 2>&1 && echo PACKED", shQuote(abs), shQuote(path.Dir(pack)), shQuote(pack), packExcludes)
	output, _, err := d.runInWorkspace(ctx, w, body, 2*time.Minute)
	defer func() {
		_, _, _ = d.runInWorkspace(context.WithoutCancel(ctx), w, "rm -f -- "+shQuote(pack), 30*time.Second)
	}()
	if err != nil {
		return forPerson(nil, err)
	}
	if !strings.Contains(output, "PACKED") {
		return nil, UserFacingError{fmt.Errorf("打包失败：%s", strings.TrimSpace(lastLines(output, 3)))}
	}
	packed, err := d.readWorkspaceFileAt(ctx, w, pack, true)
	if errors.Is(err, errFileTooLarge) {
		return nil, UserFacingError{errPackTooLarge}
	}
	if err != nil {
		return forPerson(nil, err)
	}
	return map[string]any{"name": name + ".tar.gz", "size": len(packed.data), "content": base64.StdEncoding.EncodeToString(packed.data), "packed": true}, nil
}

// packExcludes leaves out what is rebuilt or fetched again, and the panel's
// own folder.
const packExcludes = "--exclude=./" + wsPanelDir + " --exclude=node_modules --exclude=.git --exclude=.venv --exclude=venv --exclude=__pycache__ --exclude=target --exclude=dist --exclude=build"

func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
