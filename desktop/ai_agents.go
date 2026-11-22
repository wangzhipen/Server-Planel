//go:build windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// The person's own sub-agents (DA5): Markdown files in
// %USERPROFILE%\.server-panel\agents that the panel offers to the assistant
// in every conversation started from this computer. Only that folder is
// read: at most 20 files, 8 KB each.

const (
	aiAgentFilesMax  = 20
	aiAgentFileLimit = 8 << 10
)

func init() {
	clientOps["agents.list"] = opAgentsList
}

// aiAgentsDir is the folder the person's agents live in.
func aiAgentsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".server-panel", "agents")
}

type aiAgentFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

func readAIAgentFiles(dir string) []aiAgentFile {
	files := []aiAgentFile{}
	if dir == "" {
		return files
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return files
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if len(files) >= aiAgentFilesMax {
			break
		}
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.EqualFold(filepath.Ext(name), ".md") {
			continue
		}
		data, err := readHead(filepath.Join(dir, name), aiAgentFileLimit)
		if err != nil || len(data) == 0 || !utf8.Valid(data) {
			continue
		}
		files = append(files, aiAgentFile{Name: name, Text: string(data)})
	}
	return files
}

func readHead(file string, limit int) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buffer := make([]byte, limit)
	n, err := f.Read(buffer)
	if n == 0 && err != nil {
		return nil, err
	}
	data := buffer[:n]
	// A cut in the middle of a character is dropped; anything else that is
	// not UTF-8 is left for the caller to refuse.
	for cut := 0; cut < utf8.UTFMax-1 && len(data) > 0 && !utf8.Valid(data); cut++ {
		data = data[:len(data)-1]
	}
	return data, nil
}

func opAgentsList(_ context.Context, _ *Gateway, _ json.RawMessage) (any, error) {
	return map[string]any{"files": readAIAgentFiles(aiAgentsDir()), "dir": aiAgentsDir()}, nil
}

// aiAgentNames are the person's own sub-agent files, for the settings.
func aiAgentNames() []string {
	names := []string{}
	for _, file := range readAIAgentFiles(aiAgentsDir()) {
		names = append(names, file.Name)
	}
	return names
}

// openAIAgentsDir opens the folder of the person's own sub-agents in
// Explorer, making it on first use.
func openAIAgentsDir() {
	if dir := aiAgentsDir(); dir != "" && os.MkdirAll(dir, 0o700) == nil {
		shellOpen(dir)
	}
}
