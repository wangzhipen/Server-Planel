package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestExtensionCatalogueRetriesOnlyOnNextTurn(t *testing.T) {
	ForgetExtensionFiles()
	t.Cleanup(ForgetExtensionFiles)
	s, _ := scriptedTurn(t, func(int, map[string]any) []providerToolCall { return nil })
	loads := 0
	s.SetExtensionFilesLoader(func(ctx context.Context, userID, role string, workspaces []Workspace) ([]ExtensionFile, error) {
		loads++
		return nil, errors.New("workspace offline")
	})
	s.SetLocalTools(func(ctx context.Context, userID, role, hostID, page string) []LocalTool {
		workspaces, _ := RunWorkspacesOf(ctx)
		s.PersonalMCPServers(ctx, userID, role, workspaces)
		return nil
	})
	for want := 1; want <= 2; want++ {
		runScriptedTurn(t, s)
		if loads != want {
			t.Errorf("turn %d: %d extension loads, want %d total", want, loads, want)
		}
	}
}

func TestBuiltinSkillsAreListed(t *testing.T) {
	names := map[string]bool{}
	for _, skill := range builtinSkills() {
		names[skill.Name] = true
		if skill.Description == "" || skill.Body == "" || skill.Source != "builtin" {
			t.Fatalf("incomplete built-in skill: %+v", skill)
		}
	}
	for _, want := range []string{"site-templates", "deploy-checklist", "code-review", "writing-tests"} {
		if !names[want] {
			t.Fatalf("built-in skill %s missing: %v", want, names)
		}
	}
}

func TestSkillCatalogOrderAndPrompt(t *testing.T) {
	files := []ExtensionFile{
		{Kind: "skill", Name: "code-review", Text: "---\nname: code-review\ndescription: 我们自己的审查清单\n---\n只看安全。", Source: "workspace", WorkspaceID: "w1", Files: []string{"check.sh"}},
		{Kind: "skill", Name: "code-review", Text: "个人的", Source: "user"},
		{Kind: "skill", Name: "release", Text: "# 发布流程\n先打标签。", Source: "user"},
		{Kind: "skill", Name: "Bad Name", Text: "x", Source: "workspace"},
		{Kind: "skill", Name: "empty", Text: "---\ndescription: d\n---\n", Source: "workspace"},
		{Kind: "command", Name: "ship.md", Text: "x", Source: "workspace"},
	}
	catalog := skillCatalog(files)
	byName := map[string]Skill{}
	for _, skill := range catalog {
		if _, dup := byName[skill.Name]; dup {
			t.Fatalf("name listed twice: %s", skill.Name)
		}
		byName[skill.Name] = skill
	}
	if got := byName["code-review"]; got.Source != "workspace" || got.Description != "我们自己的审查清单" || got.Dir != ".server-panel/skills/code-review" || len(got.Files) != 1 {
		t.Fatalf("workspace skill should win: %+v", got)
	}
	if got := byName["release"]; got.Source != "user" || got.Description != "发布流程" {
		t.Fatalf("description falls back to the first line: %+v", got)
	}
	if _, ok := byName["empty"]; ok {
		t.Fatal("a skill with no body is skipped")
	}
	if _, ok := byName["deploy-checklist"]; !ok {
		t.Fatal("built-ins stay listed")
	}
	prompt := skillsPrompt(catalog)
	if !strings.Contains(prompt, "skill_load") || !strings.Contains(prompt, "- release：发布流程（个人）") || strings.Contains(prompt, "只看安全") {
		t.Fatalf("prompt lists names and one line only:\n%s", prompt)
	}
}

func TestSkillLoadTool(t *testing.T) {
	s := &Service{}
	s.SetExtensionFilesLoader(func(context.Context, string, string, []Workspace) ([]ExtensionFile, error) {
		return []ExtensionFile{{Kind: "skill", Name: "db", Text: "---\ndescription: 数据库\n---\n先备份。", Source: "workspace", WorkspaceID: "w9", Files: []string{"ref/schema.sql"}}}, nil
	})
	ForgetExtensionFiles()
	defer ForgetExtensionFiles()
	tool := s.skillTool()
	ctx := WithRunWorkspaces(context.Background(), []Workspace{{ID: "w9"}})
	out, err := tool.Run(ctx, LocalCall{UserID: "u1", Arguments: map[string]any{"name": "DB"}})
	if err != nil {
		t.Fatal(err)
	}
	result := out.(map[string]any)
	if result["text"] != "先备份。" || result["workspaceId"] != "w9" || result["dir"] != ".server-panel/skills/db" {
		t.Fatalf("unexpected result: %v", result)
	}
	if out, err := tool.Run(ctx, LocalCall{UserID: "u1", Arguments: map[string]any{"name": "writing-tests"}}); err != nil || !strings.Contains(out.(map[string]any)["text"].(string), "测试") {
		t.Fatalf("built-in skill loads: %v %v", out, err)
	}
	if _, err := tool.Run(ctx, LocalCall{UserID: "u1", Arguments: map[string]any{"name": "../x"}}); err == nil {
		t.Fatal("bad names are refused")
	}
	if _, err := tool.Run(ctx, LocalCall{UserID: "u1", Arguments: map[string]any{"name": "nope"}}); err == nil {
		t.Fatal("unknown skills are an error")
	}
}

func TestCommandCatalog(t *testing.T) {
	commands := commandCatalog([]ExtensionFile{
		{Kind: "command", Name: "ship.md", Text: "---\ndescription: 发布\nargument-hint: <版本>\n---\n发布 $ARGUMENTS 到生产。", Source: "workspace", WorkspaceID: "w1"},
		{Kind: "command", Name: "ship.md", Text: "个人的", Source: "user"},
		{Kind: "command", Name: "notes.md", Text: "整理今天的笔记", Source: "user"},
		{Kind: "command", Name: "blank.md", Text: "   ", Source: "user"},
	})
	if len(commands) != 2 {
		t.Fatalf("want two commands, got %+v", commands)
	}
	if commands[0].Name != "ship" || commands[0].Source != "workspace" || commands[0].ArgumentHint != "<版本>" || commands[0].Body != "发布 $ARGUMENTS 到生产。" {
		t.Fatalf("workspace command: %+v", commands[0])
	}
	if commands[1].Name != "notes" || commands[1].Description != "整理今天的笔记" {
		t.Fatalf("user command: %+v", commands[1])
	}
}

func TestParseMCPFile(t *testing.T) {
	servers, err := ParseMCPFile(`{"mcpServers": {
		"github": {"command": "npx", "args": ["-y", "server-github"], "env": {"GITHUB_TOKEN": "secret"}},
		"docs": {"url": "https://docs.example.com/mcp", "headers": {"Authorization": "Bearer x"}},
		"both": {"command": "a", "url": "https://b"},
		"bad name!": {"command": "x"},
		"ftp": {"url": "ftp://x"}
	}}`)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]PersonalMCP{}
	for _, server := range servers {
		byName[server.Name] = server
	}
	if got := byName["github"]; got.Transport != "stdio" || got.Problem != "" || got.Fingerprint == "" || strings.Join(got.EnvNames(), ",") != "GITHUB_TOKEN" {
		t.Fatalf("stdio server: %+v", got)
	}
	if got := byName["docs"]; got.Transport != "http" || got.Problem != "" || strings.Join(got.HeaderNames(), ",") != "Authorization" {
		t.Fatalf("http server: %+v", got)
	}
	for _, name := range []string{"both", "bad name!", "ftp"} {
		if byName[name].Problem == "" {
			t.Fatalf("%s should have a problem", name)
		}
	}
	changed, _ := ParseMCPFile(`{"mcpServers": {"github": {"command": "npx", "args": ["-y", "server-github"], "env": {"GITHUB_TOKEN": "other"}}}}`)
	if changed[0].Fingerprint == byName["github"].Fingerprint {
		t.Fatal("a changed value changes the fingerprint")
	}
	if _, err := ParseMCPFile("not json"); err == nil {
		t.Fatal("bad JSON is an error")
	}
}

func TestPersonalMCPServersPlacement(t *testing.T) {
	s := &Service{}
	s.SetExtensionFilesLoader(func(context.Context, string, string, []Workspace) ([]ExtensionFile, error) {
		return []ExtensionFile{
			{Kind: "mcp", Name: "mcp.json", Text: `{"mcpServers": {"local": {"command": "node", "args": ["s.js"]}, "web": {"url": "https://x.example/mcp"}}}`, Source: "workspace", WorkspaceID: "host-ws"},
			{Kind: "mcp", Name: "mcp.json", Text: `{"mcpServers": {"pc": {"command": "uvx", "args": ["tool"]}}}`, Source: "workspace", WorkspaceID: "pc-ws"},
			{Kind: "mcp", Name: "mcp.json", Text: `{"mcpServers": {"mine": {"command": "my-server"}, "web": {"url": "https://shadowed"}}}`, Source: "user"},
		}, nil
	})
	ForgetExtensionFiles()
	defer ForgetExtensionFiles()
	ctx := WithClientDevice(context.Background(), "dev1")
	workspaces := []Workspace{{ID: "host-ws", Backend: WorkspaceOnHost, Root: "/srv/app"}, {ID: "pc-ws", Backend: WorkspaceOnClient, DeviceID: "dev2", Root: `D:\code`}}
	byName := map[string]PersonalMCP{}
	for _, server := range s.PersonalMCPServers(ctx, "u1", "admin", workspaces) {
		byName[server.Name] = server
	}
	if got := byName["local"]; got.RunsOn != MCPRunsOnPanel || got.Problem == "" {
		t.Fatalf("stdio on a host workspace cannot run: %+v", got)
	}
	if got := byName["web"]; got.RunsOn != MCPRunsOnPanel || got.Problem != "" || got.Source != "workspace" || got.Key != "ws:host-ws:web" {
		t.Fatalf("workspace HTTP server wins over the person's: %+v", got)
	}
	if got := byName["pc"]; got.RunsOn != MCPRunsOnClient || got.DeviceID != "dev2" || got.Cwd != `D:\code` {
		t.Fatalf("client workspace server: %+v", got)
	}
	if got := byName["mine"]; got.RunsOn != MCPRunsOnClient || got.DeviceID != "dev1" || got.Key != "user:dev1:mine" {
		t.Fatalf("person's server: %+v", got)
	}
}

// The client computes the same fingerprint (desktop/mcp_stdio_test.go keeps
// these values too): change both together.
func TestMCPFingerprintIsStable(t *testing.T) {
	servers, _ := ParseMCPFile(`{"mcpServers": {"gh": {"command": "npx", "args": ["-y", "server-github"], "env": {"B": "2", "A": "1"}}, "web": {"url": "https://x.example/mcp", "headers": {"X-Key": "v"}}}}`)
	want := map[string]string{"gh": "5250c7304d5eee54888865b0", "web": "dbe8515c3ba0701266c489a6"}
	for _, server := range servers {
		if server.Fingerprint != want[server.Name] {
			t.Fatalf("%s fingerprint %s, want %s", server.Name, server.Fingerprint, want[server.Name])
		}
	}
}
