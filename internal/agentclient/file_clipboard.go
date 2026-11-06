package agentclient

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func (o *Operations) fileClipboard(request protocol.FileRequest) ([]protocol.FileEntry, error) {
	if o.clipboardFiles == nil {
		return nil, errors.New("file clipboard unavailable")
	}
	if request.Action != "clipboard.read" && request.Action != "clipboard.write" {
		return nil, errors.New("invalid clipboard action")
	}
	write := request.Action == "clipboard.write"
	if request.Path != "" || request.Target != "" || len(request.Data) != 0 || len(request.Paths) > 64 || write && len(request.Paths) == 0 || !write && len(request.Paths) != 0 {
		return nil, errors.New("invalid file clipboard request")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	paths := request.Paths
	validate := func(paths []string) ([]protocol.FileEntry, error) {
		if len(paths) > 64 {
			return nil, errors.New("too many clipboard files")
		}
		total := 0
		entries := make([]protocol.FileEntry, 0, len(paths))
		for _, path := range paths {
			total += len(path)
			if len(path) > 4096 || total > 48<<10 || strings.HasPrefix(path, `\\`) {
				return nil, errors.New("clipboard file path is denied")
			}
			resolved, err := o.files.Resolve(path)
			if err != nil {
				return nil, errors.New("clipboard file path is denied")
			}
			info, err := os.Stat(resolved)
			if err != nil || !info.Mode().IsRegular() && !info.IsDir() {
				return nil, errors.New("clipboard file is unavailable")
			}
			entries = append(entries, protocol.FileEntry{Name: info.Name(), Path: resolved, Size: info.Size(), Directory: info.IsDir(), ModifiedAt: info.ModTime().UTC().Format(time.RFC3339Nano)})
		}
		return entries, nil
	}
	if write {
		entries, err := validate(paths)
		if err != nil {
			return nil, err
		}
		canonical := make([]string, len(entries))
		for i, entry := range entries {
			canonical[i] = entry.Path
		}
		if _, err = o.clipboardFiles(ctx, "write", canonical); err != nil {
			return nil, errors.New("Windows file clipboard unavailable")
		}
		return entries, nil
	}
	paths, err := o.clipboardFiles(ctx, "read", nil)
	if err != nil {
		return nil, errors.New("Windows file clipboard unavailable")
	}
	return validate(paths)
}
