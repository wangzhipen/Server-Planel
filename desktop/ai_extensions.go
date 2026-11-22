//go:build windows

package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// The person's own skills, slash commands and MCP servers (DA9), in
// %USERPROFILE%\.server-panel: skills\<name>\SKILL.md (with any scripts or
// references beside it), commands\<name>.md and mcp.json. The panel offers
// them in every conversation started from this computer. Only these places
// are read, with the same limits as a workspace's.

const (
	aiSkillsMax     = 40
	aiSkillLimit    = 24 << 10
	aiSkillFilesMax = 30
	aiMCPFileLimit  = 32 << 10
)

func init() {
	clientOps["extensions.list"] = opExtensionsList
}

// aiPanelHome is %USERPROFILE%\.server-panel.
func aiPanelHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".server-panel")
}

type aiSkillFile struct {
	Name  string   `json:"name"`
	Text  string   `json:"text"`
	Files []string `json:"files"`
}

func readAISkills(dir string) []aiSkillFile {
	skills := []aiSkillFile{}
	if dir == "" {
		return skills
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return skills
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if len(skills) >= aiSkillsMax {
			break
		}
		if !entry.IsDir() || strings.ContainsAny(entry.Name(), " |") {
			continue
		}
		folder := filepath.Join(dir, entry.Name())
		data, err := readHead(filepath.Join(folder, "SKILL.md"), aiSkillLimit)
		if err != nil || len(data) == 0 || !utf8.Valid(data) {
			continue
		}
		files := []string{}
		_ = filepath.WalkDir(folder, func(file string, item fs.DirEntry, err error) error {
			if err != nil || len(files) >= aiSkillFilesMax {
				return filepath.SkipDir
			}
			if item.Type().IsRegular() && !strings.EqualFold(file, filepath.Join(folder, "SKILL.md")) {
				if rel, err := filepath.Rel(folder, file); err == nil {
					files = append(files, filepath.ToSlash(rel))
				}
			}
			return nil
		})
		skills = append(skills, aiSkillFile{Name: entry.Name(), Text: string(data), Files: files})
	}
	return skills
}

func opExtensionsList(_ context.Context, _ *Gateway, _ json.RawMessage) (any, error) {
	home := aiPanelHome()
	out := map[string]any{"skills": []aiSkillFile{}, "commands": []aiAgentFile{}, "mcp": "", "dir": home}
	if home == "" {
		return out, nil
	}
	out["skills"] = readAISkills(filepath.Join(home, "skills"))
	// The same reader as the person's agents: 20 files, 8 KB each.
	out["commands"] = readAIAgentFiles(filepath.Join(home, "commands"))
	if data, err := readHead(filepath.Join(home, "mcp.json"), aiMCPFileLimit); err == nil && utf8.Valid(data) {
		out["mcp"] = string(data)
	}
	return out, nil
}

// openAIExtensionsDir opens %USERPROFILE%\.server-panel in Explorer, with
// its skills and commands folders made on first use.
func openAIExtensionsDir() {
	home := aiPanelHome()
	if home == "" {
		return
	}
	for _, sub := range []string{"skills", "commands"} {
		_ = os.MkdirAll(filepath.Join(home, sub), 0o700)
	}
	shellOpen(home)
}
