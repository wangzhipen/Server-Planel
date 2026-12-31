package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// The person's and the workspaces' MCP servers (DA9). The servers come from
// mcp.json files (ai.PersonalMCPServers); one runs only while the user's
// approval matches its configuration. Servers on the person's computer are
// listed and called through the client (mcp.tools, mcp.call), which reads
// the file itself and checks the fingerprint again; HTTP servers of a
// workspace on a Linux host are called from the panel. Their tools are L2
// (a confirmation for every call) unless the server marks one destructive
// (L3); the permission rules can allow them, e.g. ext_github__*.

const (
	personalFresh    = 5 * time.Minute
	personalKeep     = time.Hour
	personalFirstRun = 3 * time.Second
)

type personalEntry struct {
	server ai.PersonalMCP
	seen   time.Time
}

type personalState struct {
	mu       sync.Mutex
	byUser   map[string]map[string]personalEntry
	listings map[string]listing
	running  map[string]chan struct{}
}

var personal = personalState{byUser: map[string]map[string]personalEntry{}, listings: map[string]listing{}, running: map[string]chan struct{}{}}

// PersonalStatus is a server as the settings show it.
type PersonalStatus struct {
	ai.PersonalMCP
	EnvNames    []string `json:"envNames"`
	HeaderNames []string `json:"headerNames"`
	Approved    bool     `json:"approved"`
	// Changed: approved once, but the file changed since.
	Changed    bool     `json:"changed"`
	ServerName string   `json:"serverName,omitempty"`
	ToolNames  []string `json:"toolNames,omitempty"`
	LastError  string   `json:"lastError,omitempty"`
}

// PersonalServers are the servers of these workspaces and of the person's
// computer (the client device in ctx), with whether each is approved.
func (c *Client) PersonalServers(ctx context.Context, userID, role string, workspaces []ai.Workspace) []PersonalStatus {
	if c == nil || c.AI == nil {
		return nil
	}
	approvals := c.AI.PersonalMCPApprovals(ctx, userID)
	out := []PersonalStatus{}
	for _, server := range c.AI.PersonalMCPServers(ctx, userID, role, workspaces) {
		status := PersonalStatus{PersonalMCP: server, EnvNames: server.EnvNames(), HeaderNames: server.HeaderNames()}
		approved, found := approvals[server.Key]
		status.Approved = found && approved == server.Fingerprint
		status.Changed = found && !status.Approved
		personal.mu.Lock()
		if current, ok := personal.listings[personalListingID(server, userID, role)]; ok {
			status.ServerName = current.serverName
			if current.err != nil {
				status.LastError = truncate(current.err.Error(), 300)
			}
			for _, tool := range current.tools {
				status.ToolNames = append(status.ToolNames, tool.Name)
			}
		}
		personal.mu.Unlock()
		out = append(out, status)
	}
	return out
}

// ForgetPersonal drops a server's listing, so it is asked again.
func (c *Client) ForgetPersonal(key string) {
	personal.mu.Lock()
	for id := range personal.listings {
		if strings.HasPrefix(id, key+"|") {
			delete(personal.listings, id)
		}
	}
	for id := range personal.running {
		if strings.HasPrefix(id, key+"|") {
			delete(personal.running, id)
		}
	}
	personal.mu.Unlock()
	c.mu.Lock()
	for id := range c.sessions {
		if strings.HasPrefix(id, "personal:"+key+"|") {
			delete(c.sessions, id)
		}
	}
	c.mu.Unlock()
}

// StopPersonal stops a server running on the person's computer.
func (c *Client) StopPersonal(ctx context.Context, userID string, server ai.PersonalMCP) {
	c.ForgetPersonal(server.Key)
	if server.RunsOn == ai.MCPRunsOnClient && server.DeviceID != "" && c.AI != nil {
		_ = c.AI.Clients().Exec(ctx, userID, server.DeviceID, "mcp.stop", clientArgs(server), nil)
	}
}

func clientArgs(server ai.PersonalMCP) map[string]any {
	return map[string]any{"source": server.Source, "root": server.Cwd, "name": server.Name, "fingerprint": server.Fingerprint}
}

func personalListingID(server ai.PersonalMCP, userID, role string) string {
	return server.Key + "|" + server.Fingerprint + "|" + userID + "|" + role
}

func (c *Client) personalExternal(server ai.PersonalMCP, userID, role string) External {
	return External{ID: "personal:" + personalListingID(server, userID, role), Name: server.Name, URL: server.URL, Enabled: true, Headers: server.Headers, plain: true, publicOnly: !strings.EqualFold(role, "admin")}
}

// listPersonal asks a server for its tools.
func (c *Client) listPersonal(ctx context.Context, userID, role string, server ai.PersonalMCP) listing {
	result := listing{at: time.Now()}
	listCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if server.RunsOn == ai.MCPRunsOnClient {
		var out struct {
			ServerName string       `json:"serverName"`
			Tools      []remoteTool `json:"tools"`
		}
		result.err = c.AI.Clients().Exec(listCtx, userID, server.DeviceID, "mcp.tools", clientArgs(server), &out)
		result.serverName, result.tools = out.ServerName, out.Tools
		return result
	}
	// Personal listings have their own approval-scoped cache. Do not also
	// cache them as admin servers or write their status into panel settings.
	return c.fetchTools(listCtx, c.personalExternal(server, userID, role))
}

// personalTools are a server's tools, from a listing at most five minutes
// old; a server not listed yet is waited for briefly, then left to the next
// turn.
func (c *Client) personalListing(ctx context.Context, userID, role string, server ai.PersonalMCP) (listing, bool) {
	id := personalListingID(server, userID, role)
	personal.mu.Lock()
	cached, ok := personal.listings[id]
	if ok && time.Since(cached.at) < personalFresh {
		personal.mu.Unlock()
		return cached, true
	}
	finished, running := personal.running[id]
	if !running {
		finished = make(chan struct{})
		personal.running[id] = finished
		go func() {
			current := c.withListingSlot(func() listing {
				personal.mu.Lock()
				active := personal.running[id] == finished
				personal.mu.Unlock()
				if !active {
					return listing{}
				}
				return c.listPersonal(context.WithoutCancel(ctx), userID, role, server)
			})
			personal.mu.Lock()
			if personal.running[id] != finished {
				personal.mu.Unlock()
				close(finished)
				return
			}
			if len(personal.listings) > 500 {
				for k, v := range personal.listings {
					if time.Since(v.at) > personalKeep {
						delete(personal.listings, k)
					}
				}
				if len(personal.listings) > 500 {
					personal.listings = map[string]listing{}
				}
			}
			personal.listings[id] = current
			delete(personal.running, id)
			personal.mu.Unlock()
			close(finished)
		}()
	}
	personal.mu.Unlock()
	if ok {
		return cached, true
	}
	select {
	case <-finished:
	case <-time.After(personalFirstRun):
		return listing{}, false
	case <-ctx.Done():
		return listing{}, false
	}
	personal.mu.Lock()
	defer personal.mu.Unlock()
	current, found := personal.listings[id]
	return current, found
}

// PersonalTools are the approved servers' tools. In a run (the run's
// workspaces in ctx) they are those of its workspaces and of the computer
// it came from; elsewhere (an approval, the undo button) they are every
// server the person used in the last hour, so a confirmed call finds its
// tool again.
func (c *Client) PersonalTools(ctx context.Context, userID, role string) []ai.LocalTool {
	if c == nil || c.AI == nil || userID == "" || strings.EqualFold(role, "readonly") {
		return nil
	}
	var servers []ai.PersonalMCP
	if workspaces, inRun := ai.RunWorkspacesOf(ctx); inRun {
		approvals := c.AI.PersonalMCPApprovals(ctx, userID)
		personal.mu.Lock()
		known := personal.byUser[userID]
		if known == nil {
			known = map[string]personalEntry{}
			personal.byUser[userID] = known
		}
		personal.mu.Unlock()
		for _, server := range c.AI.PersonalMCPServers(ctx, userID, role, workspaces) {
			if server.Problem != "" || approvals[server.Key] != server.Fingerprint || server.RunsOn == ai.MCPRunsOnClient && server.DeviceID == "" {
				continue
			}
			servers = append(servers, server)
			personal.mu.Lock()
			known[server.Key] = personalEntry{server: server, seen: time.Now()}
			personal.mu.Unlock()
		}
	} else {
		personal.mu.Lock()
		for key, entry := range personal.byUser[userID] {
			if time.Since(entry.seen) > personalKeep {
				delete(personal.byUser[userID], key)
				continue
			}
			servers = append(servers, entry.server)
		}
		personal.mu.Unlock()
		sort.Slice(servers, func(i, j int) bool { return servers[i].Key < servers[j].Key })
	}
	out := []ai.LocalTool{}
	used := map[string]bool{}
	listings := initialListings(ctx, len(servers), personalFirstRun, func(ctx context.Context, i int) listing {
		current, _ := c.personalListing(ctx, userID, role, servers[i])
		return current
	})
	for i, server := range servers {
		current := listings[i]
		if current.err != nil {
			continue
		}
		prefix := ai.ExternalToolPrefix + strings.ToLower(sanitize(truncateBytes(server.Name, 20))) + "__"
		for _, tool := range current.tools {
			name := prefix + truncateBytes(sanitize(tool.Name), 34)
			if used[name] || tool.Name == "" {
				continue
			}
			used[name] = true
			risk := "L2"
			if tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint {
				risk = "L3"
			}
			schema := tool.InputSchema
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			server, toolName := server, tool.Name
			where := "个人"
			if server.Source == "workspace" {
				where = "工作区"
			}
			out = append(out, ai.LocalTool{
				Name:        name,
				Description: "[" + where + " MCP：" + server.Name + "] " + truncate(tool.Description, 600),
				Parameters:  schema,
				Risk:        risk,
				Summary: func(arguments map[string]any) string {
					encoded, _ := json.Marshal(arguments)
					return "调用" + where + " MCP 工具：" + server.Name + " / " + toolName + "\n参数：" + truncate(string(encoded), 500)
				},
				NoVerify: "MCP 工具由外部服务器实现，面板无法检查它的结果",
				NoUndo:   "MCP 工具由外部服务器实现，面板无法撤销它做的事",
				Run: func(ctx context.Context, call ai.LocalCall) (any, error) {
					return c.callPersonal(ctx, call.UserID, call.Role, server, toolName, call.Arguments)
				},
			})
		}
	}
	return out
}

func truncateBytes(value string, limit int) string {
	if len(value) > limit {
		return value[:limit]
	}
	return value
}

// callPersonal runs one tool after checking the approval again.
func (c *Client) callPersonal(ctx context.Context, userID, role string, server ai.PersonalMCP, name string, arguments map[string]any) (any, error) {
	if c.AI.PersonalMCPApprovals(ctx, userID)[server.Key] != server.Fingerprint {
		return nil, ai.ErrMCPChanged
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	if server.RunsOn == ai.MCPRunsOnClient {
		args := clientArgs(server)
		args["tool"] = name
		args["arguments"] = arguments
		var out struct {
			Result json.RawMessage `json:"result"`
		}
		callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := c.AI.Clients().Exec(callCtx, userID, server.DeviceID, "mcp.call", args, &out); err != nil {
			return nil, err
		}
		if len(out.Result) == 0 {
			return nil, errors.New("MCP tool returned an invalid result")
		}
		return externalResult(server.Name, name, out.Result)
	}
	return c.Call(ctx, c.personalExternal(server, userID, role), name, arguments)
}
