package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The person's and the workspaces' MCP servers (DA9), from mcp.json:
//
//	{"mcpServers": {"github": {"command": "npx", "args": ["-y", "..."], "env": {"TOKEN": "..."}},
//	                "docs":   {"url": "https://example.com/mcp", "headers": {"Authorization": "..."}}}}
//
// A stdio server (command) runs only on the person's own computer, started
// by the client: from their own mcp.json, or from a workspace on that
// computer. A workspace on a Linux host may name HTTP servers only, which
// the panel calls. Nothing runs before the user approved the server's exact
// configuration (its fingerprint); a changed file needs a new approval.

var mcpApprovalTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_mcp_approvals (user_id TEXT NOT NULL, server_key TEXT NOT NULL, fingerprint TEXT NOT NULL, approved_at TEXT NOT NULL, PRIMARY KEY (user_id, server_key))`,
}

func init() { extensionTables = append(extensionTables, mcpApprovalTables...) }

const (
	MCPRunsOnClient = "client"
	MCPRunsOnPanel  = "panel"
	mcpServersMax   = 20
)

var (
	mcpServerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,39}$`)
	mcpEnvName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	mcpHeaderName = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

	ErrMCPServerNotFound = errors.New("MCP server not found")
	ErrMCPChanged        = errors.New("MCP 服务器的配置已经变了，请重新确认")
)

// PersonalMCP is one server from an mcp.json file.
type PersonalMCP struct {
	Key         string            `json:"key"`
	Name        string            `json:"name"`
	Source      string            `json:"source"` // user or workspace
	WorkspaceID string            `json:"workspaceId,omitempty"`
	DeviceID    string            `json:"deviceId,omitempty"`
	Transport   string            `json:"transport"` // stdio or http
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"-"`
	Cwd         string            `json:"cwd,omitempty"`
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"-"`
	RunsOn      string            `json:"runsOn"`
	Fingerprint string            `json:"fingerprint"`
	// Problem says why the server cannot run here ("" when it can).
	Problem string `json:"problem,omitempty"`
}

// EnvNames and HeaderNames are what the browser sees of the values.
func (m PersonalMCP) EnvNames() []string    { return sortedKeys(m.Env) }
func (m PersonalMCP) HeaderNames() []string { return sortedKeys(m.Headers) }

func sortedKeys(values map[string]string) []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

type mcpFileEntry struct {
	Type    string            `json:"type"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

// ParseMCPFile reads one mcp.json. Bad entries come back with Problem set
// so the settings can show them; a file that is not JSON is an error.
func ParseMCPFile(text string) ([]PersonalMCP, error) {
	var file struct {
		MCPServers map[string]mcpFileEntry `json:"mcpServers"`
		Servers    map[string]mcpFileEntry `json:"servers"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(text, string(rune(0xfeff)))), &file); err != nil {
		return nil, errors.New("mcp.json 不是有效的 JSON")
	}
	entries := file.MCPServers
	if len(entries) == 0 {
		entries = file.Servers
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	out := []PersonalMCP{}
	for _, name := range names {
		if len(out) >= mcpServersMax {
			break
		}
		entry := entries[name]
		server := PersonalMCP{Name: name, Command: strings.TrimSpace(entry.Command), Args: entry.Args, Env: entry.Env, URL: strings.TrimSpace(entry.URL), Headers: entry.Headers}
		switch {
		case server.Command != "" && server.URL == "":
			server.Transport = "stdio"
		case server.URL != "" && server.Command == "":
			server.Transport = "http"
		default:
			server.Transport = "stdio"
			server.Problem = "要写 command（本机进程）或 url（HTTP），只能写一个"
		}
		if !mcpServerName.MatchString(name) {
			server.Problem = "名字只能用字母、数字、点、下划线和短横线"
		}
		if len(server.Args) > 40 {
			server.Problem = "参数太多"
		}
		for key := range server.Env {
			if !mcpEnvName.MatchString(key) {
				server.Problem = "环境变量名无效：" + clipRunes(key, 40)
			}
		}
		for key := range server.Headers {
			if !mcpHeaderName.MatchString(key) {
				server.Problem = "请求头名无效：" + clipRunes(key, 40)
			}
		}
		if server.Transport == "http" && !strings.HasPrefix(server.URL, "http://") && !strings.HasPrefix(server.URL, "https://") {
			server.Problem = "url 要以 http:// 或 https:// 开头"
		}
		server.Fingerprint = mcpFingerprint(server)
		out = append(out, server)
	}
	return out, nil
}

// mcpFingerprint covers everything that decides what runs and where.
func mcpFingerprint(server PersonalMCP) string {
	encoded, _ := json.Marshal(map[string]any{"transport": server.Transport, "command": server.Command, "args": server.Args, "env": server.Env, "url": server.URL, "headers": server.Headers})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:12])
}

// PersonalMCPServers are the MCP servers this run can use, approved or not.
func (s *Service) PersonalMCPServers(ctx context.Context, userID, role string, workspaces []Workspace) []PersonalMCP {
	byID := map[string]Workspace{}
	for _, ws := range workspaces {
		byID[ws.ID] = ws
	}
	device := ClientDeviceOf(ctx)
	seen := map[string]bool{}
	out := []PersonalMCP{}
	for _, source := range []string{"workspace", "user"} {
		for _, file := range s.ExtensionFiles(ctx, userID, role, workspaces) {
			if file.Kind != "mcp" || file.Source != source {
				continue
			}
			servers, err := ParseMCPFile(file.Text)
			if err != nil {
				continue
			}
			for _, server := range servers {
				if seen[server.Name] {
					continue
				}
				seen[server.Name] = true
				server.Source = source
				if source == "user" {
					server.DeviceID = device
					server.RunsOn = MCPRunsOnClient
					server.Key = "user:" + device + ":" + server.Name
				} else {
					ws := byID[file.WorkspaceID]
					server.WorkspaceID = ws.ID
					server.Key = "ws:" + ws.ID + ":" + server.Name
					if ws.Backend == WorkspaceOnClient {
						server.DeviceID = ws.DeviceID
						server.RunsOn = MCPRunsOnClient
						server.Cwd = ws.Root
					} else {
						server.RunsOn = MCPRunsOnPanel
						if server.Transport == "stdio" && server.Problem == "" {
							server.Problem = "本机进程型（command）的 MCP 只能在本机工作区里运行"
						}
					}
				}
				out = append(out, server)
			}
		}
	}
	return out
}

// PersonalMCPApprovals are the fingerprints the user approved, by server key.
func (s *Service) PersonalMCPApprovals(ctx context.Context, userID string) map[string]string {
	out := map[string]string{}
	if !s.extensions() {
		return out
	}
	rows, err := s.db.QueryContext(ctx, `SELECT server_key, fingerprint FROM ai_mcp_approvals WHERE user_id=?`, userID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var key, fingerprint string
		if rows.Scan(&key, &fingerprint) == nil {
			out[key] = fingerprint
		}
	}
	return out
}

// ApproveMCP turns a server on for its exact configuration. The caller
// passes the fingerprint the user saw, so a file changed in between is
// refused.
func (s *Service) ApproveMCP(ctx context.Context, userID, role string, workspaces []Workspace, key, fingerprint string) (PersonalMCP, error) {
	if !s.extensions() {
		return PersonalMCP{}, ErrUnavailable
	}
	for _, server := range s.PersonalMCPServers(ctx, userID, role, workspaces) {
		if server.Key != key {
			continue
		}
		if server.Fingerprint != fingerprint {
			return PersonalMCP{}, ErrMCPChanged
		}
		if server.Problem != "" {
			return PersonalMCP{}, errors.New(server.Problem)
		}
		now := formatTime(time.Now())
		if _, err := s.db.ExecContext(ctx, `DELETE FROM ai_mcp_approvals WHERE user_id=? AND server_key=?`, userID, key); err != nil {
			return PersonalMCP{}, err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO ai_mcp_approvals (user_id, server_key, fingerprint, approved_at) VALUES (?,?,?,?)`, userID, key, fingerprint, now); err != nil {
			return PersonalMCP{}, err
		}
		return server, nil
	}
	return PersonalMCP{}, ErrMCPServerNotFound
}

// RevokeMCP turns a server off.
func (s *Service) RevokeMCP(ctx context.Context, userID, key string) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM ai_mcp_approvals WHERE user_id=? AND server_key=?`, userID, key)
	return err
}
