package aitools

import (
	"context"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Custom sub-agents (DA5): .server-panel/agents/*.md in a workspace, and the
// same folder under the person's home on the computer the run came from (read
// by the client's agents.list). Links that lead outside the workspace are
// not followed.

const (
	agentFilesDir   = ".server-panel/agents"
	agentFilesMax   = 20
	agentFileLimit  = 8 << 10
	agentWorkspaces = 3
)

// agentFilesScript prints each agent file in the workspace after a marker
// line with its name and size.
func agentFilesScript() string {
	return "n=0\n" +
		"for p in \"$R\"/" + agentFilesDir + "/*.md; do\n" +
		"  [ -f \"$p\" ] || continue\n" +
		"  Q=$(realpath -m -- \"$p\" 2>/dev/null || readlink -f -- \"$p\" 2>/dev/null || echo \"$p\")\n" +
		"  case \"$Q\" in \"$R\"/*) ;; *) continue;; esac\n" +
		"  n=$((n+1)); [ \"$n\" -le " + strconv.Itoa(agentFilesMax) + " ] || break\n" +
		"  s=$(wc -c < \"$Q\" | tr -d ' ')\n" +
		"  printf '\\n" + instructionMarker + "%s %s\\n' \"${p##*/}\" \"$s\"\n" +
		"  head -c " + strconv.Itoa(agentFileLimit) + " -- \"$Q\"\n" +
		"done\n"
}

// LoadAgentFiles reads the custom agent files for a run.
func (d *Deps) LoadAgentFiles(ctx context.Context, userID, role string, workspaces []ai.Workspace) ([]ai.AgentFile, error) {
	var files []ai.AgentFile
	for index, ws := range workspaces {
		if index >= agentWorkspaces {
			break
		}
		w := newWorkspaceCall(ws, ai.LocalCall{UserID: userID, Role: role})
		if backendOf(ws).authorize(ctx, d, w.call, ws) != nil {
			continue
		}
		output, _, err := d.runInWorkspace(ctx, w, agentFilesScript(), 15*time.Second)
		if err != nil {
			continue
		}
		for _, file := range parseInstructions(output, agentFilesMax*agentFileLimit) {
			files = append(files, ai.AgentFile{Path: file.Path, Text: file.Text, Source: "workspace"})
		}
	}
	if device := ai.ClientDeviceOf(ctx); device != "" {
		var out struct {
			Files []struct {
				Name string `json:"name"`
				Text string `json:"text"`
			} `json:"files"`
		}
		opCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := d.clientOp(opCtx, userID, device, "agents.list", map[string]any{}, &out)
		cancel()
		if err == nil {
			for index, file := range out.Files {
				if index >= agentFilesMax {
					break
				}
				files = append(files, ai.AgentFile{Path: file.Name, Text: strings.ToValidUTF8(file.Text, ""), Source: "user"})
			}
		}
	}
	return files, nil
}

// isAgentFile: a custom agent definition in a workspace.
func isAgentFile(rel string) bool {
	rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
	return path.Dir(rel) == agentFilesDir && strings.HasSuffix(rel, ".md")
}
