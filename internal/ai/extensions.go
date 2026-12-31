package ai

import (
	"context"
	"strings"
	"sync"
	"time"
)

// Extensions (DA9): skills, slash commands and MCP servers defined in files.
// A workspace keeps them under .server-panel/ (skills/<name>/SKILL.md,
// commands/<name>.md, mcp.json); the person keeps the same layout under
// %USERPROFILE%\.server-panel on the computer the run came from, read by
// the client. Nothing in these files grants a permission: skills and
// commands are text, and an MCP server runs only once the user approved its
// exact configuration.

// ExtensionFile is one file as read: Name is the skill folder, the command
// name or "mcp.json"; Files are the other files of a skill's folder.
type ExtensionFile struct {
	Kind        string // skill, command or mcp
	Name        string
	Text        string
	Files       []string
	Source      string // workspace or user
	WorkspaceID string
	Truncated   bool
}

// ExtensionFilesLoader reads the extension files for a run: those of the
// workspaces, and the person's own on the computer the run came from.
type ExtensionFilesLoader func(ctx context.Context, userID, role string, workspaces []Workspace) ([]ExtensionFile, error)

// SetExtensionFilesLoader wires the reader of skills, commands and MCP files.
func (s *Service) SetExtensionFilesLoader(loader ExtensionFilesLoader) { s.extensionFiles = loader }

const extensionFilesTTL = 2 * time.Minute

var extensionCache = struct {
	sync.Mutex
	items map[string]extensionEntry
}{items: map[string]extensionEntry{}}

type extensionEntry struct {
	files []ExtensionFile
	at    time.Time
}

func extensionScope(ctx context.Context, userID, role string, workspaces []Workspace) string {
	ids := make([]string, 0, len(workspaces))
	for _, ws := range workspaces {
		ids = append(ids, ws.ID)
	}
	return userID + "|" + role + "|" + ClientDeviceOf(ctx) + "|" + strings.Join(ids, ",")
}

type catalogueFilesKey struct{}
type catalogueFiles struct {
	scope string
	files []ExtensionFile
}

// The personal MCP list and skills prompt are built together. Share this
// one read even on an offline source, but do not pass the snapshot on to
// a tool invocation, approval, or the next turn.
func (s *Service) catalogueContext(ctx context.Context, userID, role string, workspaces []Workspace) context.Context {
	if s.extensionFiles == nil {
		return ctx
	}
	snapshot := catalogueFiles{scope: extensionScope(ctx, userID, role, workspaces), files: s.ExtensionFiles(ctx, userID, role, workspaces)}
	return context.WithValue(ctx, catalogueFilesKey{}, snapshot)
}

// ExtensionFiles are the files this run can use, read again at most every
// two minutes.
func (s *Service) ExtensionFiles(ctx context.Context, userID, role string, workspaces []Workspace) []ExtensionFile {
	if s == nil || s.extensionFiles == nil {
		return nil
	}
	key := extensionScope(ctx, userID, role, workspaces)
	if snapshot, ok := ctx.Value(catalogueFilesKey{}).(catalogueFiles); ok && snapshot.scope == key {
		return snapshot.files
	}
	extensionCache.Lock()
	entry, ok := extensionCache.items[key]
	extensionCache.Unlock()
	if ok && time.Since(entry.at) < extensionFilesTTL {
		return entry.files
	}
	readCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	files, err := s.extensionFiles(readCtx, userID, role, workspaces)
	if err != nil {
		if ok {
			return entry.files
		}
		return nil
	}
	extensionCache.Lock()
	if len(extensionCache.items) > 500 {
		extensionCache.items = map[string]extensionEntry{}
	}
	extensionCache.items[key] = extensionEntry{files: files, at: time.Now()}
	extensionCache.Unlock()
	return files
}

// ForgetExtensionFiles drops the cached files (one of them changed).
func ForgetExtensionFiles() {
	extensionCache.Lock()
	extensionCache.items = map[string]extensionEntry{}
	extensionCache.Unlock()
}

// ForgetExtensionFilesForUser drops cached extension files for one user only.
func ForgetExtensionFilesForUser(userID string) {
	prefix := userID + "|"
	extensionCache.Lock()
	for k := range extensionCache.items {
		if strings.HasPrefix(k, prefix) {
			delete(extensionCache.items, k)
		}
	}
	extensionCache.Unlock()
}

// frontMatter splits optional "---" front matter (key: value lines) from
// the body.
func frontMatter(text string) (map[string]string, string) {
	fields := map[string]string{}
	body := strings.ReplaceAll(text, "\r\n", "\n")
	body = strings.TrimPrefix(body, string(rune(0xfeff)))
	if !strings.HasPrefix(body, "---\n") {
		return fields, body
	}
	head, rest, ok := strings.Cut(body[4:], "\n---")
	if !ok {
		return fields, body
	}
	if index := strings.IndexByte(rest, '\n'); index >= 0 {
		rest = rest[index+1:]
	} else {
		rest = ""
	}
	for _, line := range strings.Split(head, "\n") {
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		fields[strings.ToLower(strings.TrimSpace(key))] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
	return fields, rest
}

// firstLine is the first line of text that is not a heading mark alone.
func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
		if line != "" {
			return line
		}
	}
	return ""
}

// Command is one slash command from a commands/*.md file: the body is the
// message it sends, with $ARGUMENTS replaced by what follows the command.
type Command struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ArgumentHint string `json:"argumentHint,omitempty"`
	Body         string `json:"body"`
	Source       string `json:"source"` // user or workspace
	WorkspaceID  string `json:"workspaceId,omitempty"`
}

const commandsMax = 60

// CommandCatalog are the workspaces' commands and the person's own, a name
// used once (the workspace's wins).
func (s *Service) CommandCatalog(ctx context.Context, userID, role string, workspaces []Workspace) []Command {
	return commandCatalog(s.ExtensionFiles(ctx, userID, role, workspaces))
}

func commandCatalog(files []ExtensionFile) []Command {
	seen := map[string]bool{}
	out := []Command{}
	for _, source := range []string{"workspace", "user"} {
		for _, file := range files {
			if file.Kind != "command" || file.Source != source || len(out) >= commandsMax {
				continue
			}
			name := strings.ToLower(strings.TrimSuffix(file.Name, ".md"))
			fields, body := frontMatter(file.Text)
			body = strings.TrimSpace(body)
			if !skillNamePattern.MatchString(name) || body == "" || seen[name] {
				continue
			}
			seen[name] = true
			description := clipRunes(strings.TrimSpace(fields["description"]), 200)
			if description == "" {
				description = clipRunes(firstLine(body), 100)
			}
			out = append(out, Command{Name: name, Description: description, ArgumentHint: clipRunes(fields["argument-hint"], 80), Body: body, Source: source, WorkspaceID: file.WorkspaceID})
		}
	}
	return out
}
