package aitools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Extensions (DA9): a workspace's .server-panel/skills/<name>/SKILL.md,
// .server-panel/commands/*.md and .server-panel/mcp.json, and the same
// layout under the person's home on the computer the run came from (read by
// the client's extensions.list). Links that lead outside the workspace are
// not followed.

const (
	extensionMarker    = "@@SP-EXT "
	extensionSkillsMax = 40
	extensionSkillMax  = 24 << 10
	extensionFilesMax  = 30
	extensionCmdsMax   = 60
	extensionCmdMax    = 8 << 10
	extensionMCPMax    = 32 << 10
	extensionWorkspace = 3
)

func newExtensionMarker() string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return "@@SP-EXT-" + hex.EncodeToString(buf[:]) + " "
}

// extensionScript prints each file after a random marker line: kind, name, size
// and, for a skill, the other files of its folder joined by "|".
func extensionScript(marker string) string {
	inside := "  Q=$(realpath -m -- \"$f\" 2>/dev/null || readlink -f -- \"$f\" 2>/dev/null) || continue\n" +
		"  case \"$Q\" in \"$R\"/*) ;; *) continue;; esac\n"
	return "D=\"$R/.server-panel\"\n" +
		"n=0\n" +
		"for d in \"$D\"/skills/*/; do\n" +
		"  f=\"${d}SKILL.md\"\n" +
		"  [ -f \"$f\" ] || continue\n" +
		inside +
		"  b=${d%/}; b=${b##*/}\n" +
		"  case \"$b\" in *\" \"*|*\"|\"*) continue;; esac\n" +
		"  n=$((n+1)); [ \"$n\" -le " + strconv.Itoa(extensionSkillsMax) + " ] || break\n" +
		"  s=$(wc -c < \"$Q\" | tr -d ' ')\n" +
		"  l=$(cd \"$d\" 2>/dev/null && find . -type f ! -name SKILL.md 2>/dev/null | head -n " + strconv.Itoa(extensionFilesMax) + " | sed 's|^\\./||' | tr '\\n' '|')\n" +
		"  printf '\\n" + marker + "skill %s %s %s\\n' \"$b\" \"$s\" \"$l\"\n" +
		"  head -c " + strconv.Itoa(extensionSkillMax) + " -- \"$Q\"\n" +
		"done\n" +
		"n=0\n" +
		"for f in \"$D\"/commands/*.md; do\n" +
		"  [ -f \"$f\" ] || continue\n" +
		inside +
		"  b=${f##*/}\n" +
		"  case \"$b\" in *\" \"*) continue;; esac\n" +
		"  n=$((n+1)); [ \"$n\" -le " + strconv.Itoa(extensionCmdsMax) + " ] || break\n" +
		"  s=$(wc -c < \"$Q\" | tr -d ' ')\n" +
		"  printf '\\n" + marker + "command %s %s\\n' \"$b\" \"$s\"\n" +
		"  head -c " + strconv.Itoa(extensionCmdMax) + " -- \"$Q\"\n" +
		"done\n" +
		"f=\"$D/mcp.json\"\n" +
		"if [ -f \"$f\" ]; then\n" +
		"  Q=$(realpath -m -- \"$f\" 2>/dev/null || readlink -f -- \"$f\" 2>/dev/null || true)\n" +
		"  case \"$Q\" in \"$R\"/*)\n" +
		"    s=$(wc -c < \"$Q\" | tr -d ' ')\n" +
		"    printf '\\n" + marker + "mcp mcp.json %s\\n' \"$s\"\n" +
		"    head -c " + strconv.Itoa(extensionMCPMax) + " -- \"$Q\";;\n" +
		"  esac\n" +
		"fi\n"
}

// parseExtensions reads extensionScript's output.
func parseExtensions(output, marker, source, workspaceID string) []ai.ExtensionFile {
	var files []ai.ExtensionFile
	parts := strings.Split(output, "\n"+marker)
	if strings.HasPrefix(output, marker) {
		parts[0] = strings.TrimPrefix(parts[0], marker)
	} else {
		parts = parts[1:]
	}
	for _, part := range parts {
		header, text, _ := strings.Cut(part, "\n")
		fields := strings.SplitN(strings.TrimRight(header, "\r"), " ", 4)
		if len(fields) < 3 {
			continue
		}
		size, _ := strconv.Atoi(fields[2])
		file := ai.ExtensionFile{Kind: fields[0], Name: fields[1], Text: strings.ToValidUTF8(text, ""), Source: source, WorkspaceID: workspaceID, Truncated: size > len(text)}
		if file.Kind != "skill" && file.Kind != "command" && file.Kind != "mcp" {
			continue
		}
		if len(fields) == 4 {
			for _, name := range strings.Split(fields[3], "|") {
				if name = strings.TrimSpace(name); name != "" && !strings.Contains(name, "..") {
					file.Files = append(file.Files, path.Clean(name))
				}
			}
		}
		files = append(files, file)
	}
	return files
}

// LoadExtensionFiles reads the extension files for a run.
func (d *Deps) LoadExtensionFiles(ctx context.Context, userID, role string, workspaces []ai.Workspace) ([]ai.ExtensionFile, error) {
	var files []ai.ExtensionFile
	attempted, failed := 0, 0
	for index, ws := range workspaces {
		if index >= extensionWorkspace {
			break
		}
		w := newWorkspaceCall(ws, ai.LocalCall{UserID: userID, Role: role})
		if backendOf(ws).authorize(ctx, d, w.call, ws) != nil {
			continue
		}
		attempted++
		marker := newExtensionMarker()
		output, _, err := d.runInWorkspace(ctx, w, extensionScript(marker), 15*time.Second)
		if err != nil {
			failed++
			continue
		}
		files = append(files, parseExtensions(output, marker, "workspace", ws.ID)...)
	}
	if device := ai.ClientDeviceOf(ctx); device != "" {
		attempted++
		var out struct {
			Skills []struct {
				Name  string   `json:"name"`
				Text  string   `json:"text"`
				Files []string `json:"files"`
			} `json:"skills"`
			Commands []struct {
				Name string `json:"name"`
				Text string `json:"text"`
			} `json:"commands"`
			MCP string `json:"mcp"`
		}
		opCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := d.clientOp(opCtx, userID, device, "extensions.list", map[string]any{}, &out)
		cancel()
		if err != nil {
			failed++
		} else {
			for index, skill := range out.Skills {
				if index >= extensionSkillsMax {
					break
				}
				files = append(files, ai.ExtensionFile{Kind: "skill", Name: skill.Name, Text: strings.ToValidUTF8(skill.Text, ""), Files: skill.Files, Source: "user"})
			}
			for index, command := range out.Commands {
				if index >= extensionCmdsMax {
					break
				}
				files = append(files, ai.ExtensionFile{Kind: "command", Name: command.Name, Text: strings.ToValidUTF8(command.Text, ""), Source: "user"})
			}
			if strings.TrimSpace(out.MCP) != "" {
				files = append(files, ai.ExtensionFile{Kind: "mcp", Name: "mcp.json", Text: strings.ToValidUTF8(out.MCP, ""), Source: "user"})
			}
		}
	}
	if attempted > 0 && failed == attempted {
		return nil, errors.New("all extension sources failed")
	}
	return files, nil
}

// isExtensionFile: a skill, command or MCP file in a workspace, so a change
// to it is read again.
func isExtensionFile(rel string) bool {
	rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
	return strings.HasPrefix(rel, ".server-panel/skills/") || strings.HasPrefix(rel, ".server-panel/commands/") || rel == ".server-panel/mcp.json"
}
