package aitools

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Every file of a workspace, for quick open (next-phase batch 3, C3): the
// tree call stops at 1,500 entries and 32,000 characters, a few hundred
// files in a big project. This lists up to ideFilesMax file paths, gzipped
// and base64-encoded on the host so they fit the 256 KB a host command may
// answer (a plain list when gzip is missing). Skipped folders are the
// workspace's usual ones (node_modules, vendor, dist…).

const ideFilesMax = 20000

// ideFilesScript lists the files under the workspace root.
func ideFilesScript(root string) string {
	rg := []string{"rg", "--files", "--hidden", "-g", "'!.git'"}
	for _, name := range workspaceSkipDirs {
		rg = append(rg, "-g", shQuote("!"+name+"/"))
	}
	list := fmt.Sprintf("{ if command -v rg >/dev/null 2>&1; then %s 2>/dev/null; else find . %s -o -type f -printf '%%P\n' 2>/dev/null; fi; } | head -n %d",
		strings.Join(rg, " "), findPruneOf(workspaceSkipDirs, true), ideFilesMax+1)
	return fmt.Sprintf("inside %s\ncd -- \"$P\" 2>/dev/null || { echo 'ERR not a directory'; exit 3; }\n"+
		"if command -v gzip >/dev/null 2>&1 && command -v base64 >/dev/null 2>&1; then echo GZ; %s | gzip -c | base64 | tr -d '\n'; echo; else echo PLAIN; %s; fi",
		shQuote(root), list, list)
}

// parseIDEFiles reads the script's answer.
func parseIDEFiles(output string) ([]string, bool, error) {
	mode, body, _ := strings.Cut(strings.TrimLeft(output, "\r\n"), "\n")
	text := body
	if strings.TrimSpace(mode) == "GZ" {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
		if err != nil {
			return nil, false, err
		}
		zip, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, false, err
		}
		plain, err := io.ReadAll(io.LimitReader(zip, 16<<20))
		if err != nil {
			return nil, false, err
		}
		text = string(plain)
	}
	files := []string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimPrefix(strings.TrimRight(line, "\r"), "./")
		if line != "" {
			files = append(files, line)
		}
	}
	truncated := len(files) > ideFilesMax
	if truncated {
		files = files[:ideFilesMax]
	}
	return files, truncated, nil
}

// WorkspaceFiles lists every file of a workspace for quick open.
func (d *Deps) WorkspaceFiles(ctx context.Context, userID, role, workspaceID string) (any, error) {
	call := ai.LocalCall{UserID: userID, Role: role, Arguments: map[string]any{"workspaceId": workspaceID}}
	w, err := d.workspace(ctx, call)
	if err != nil {
		return nil, forPersonErr(err)
	}
	if d.nativeFS(w) {
		// A folder on the person's own Windows PC: the deep tree is all the
		// client lists.
		return d.WorkspaceTree(ctx, userID, role, workspaceID, ".", 8)
	}
	output, result, err := d.runInWorkspace(ctx, w, ideFilesScript(w.ws.Root), 60*time.Second)
	if err != nil {
		return nil, forPersonErr(err)
	}
	files, truncated, err := parseIDEFiles(output)
	if err != nil {
		return nil, forPersonErr(err)
	}
	return map[string]any{"files": files, "truncated": truncated || result.Truncated || result.TimedOut}, nil
}
