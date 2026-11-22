//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtensionsList(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	base := filepath.Join(home, ".server-panel")
	write := func(rel, text string) {
		t.Helper()
		file := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("skills/release/SKILL.md", "---\ndescription: 发布\n---\n打标签")
	write("skills/release/scripts/tag.sh", "git tag")
	write("skills/no-skill-file/readme.md", "x")
	write("commands/notes.md", "整理笔记")
	write("mcp.json", `{"mcpServers": {"b": {"command": "x"}, "a": {"url": "http://localhost:1"}}}`)
	out, err := opExtensionsList(context.Background(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := out.(map[string]any)
	skills := result["skills"].([]aiSkillFile)
	if len(skills) != 1 || skills[0].Name != "release" || !strings.Contains(skills[0].Text, "打标签") || strings.Join(skills[0].Files, ",") != "scripts/tag.sh" {
		t.Fatalf("skills: %+v", skills)
	}
	if commands := result["commands"].([]aiAgentFile); len(commands) != 1 || commands[0].Name != "notes.md" {
		t.Fatalf("commands: %+v", commands)
	}
	if !strings.Contains(result["mcp"].(string), "mcpServers") {
		t.Fatalf("mcp: %v", result["mcp"])
	}
	if names := aiMCPServerNames(); strings.Join(names, ",") != "a,b" {
		t.Fatalf("server names: %v", names)
	}
	if names := aiSkillNames(); strings.Join(names, ",") != "release" {
		t.Fatalf("skill names: %v", names)
	}
}
