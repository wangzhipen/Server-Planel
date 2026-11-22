//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadAIAgentFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("b.md", "---\nname: b\n---\nB agent")
	write("a.MD", "A agent")
	write("notes.txt", "not an agent")
	write("bad.md", string([]byte{0xff, 0xfe, 0x00}))
	write("big.md", strings.Repeat("x", aiAgentFileLimit+500))
	if err := os.Mkdir(filepath.Join(dir, "sub.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	files := readAIAgentFiles(dir)
	names := []string{}
	for _, file := range files {
		names = append(names, file.Name)
	}
	if strings.Join(names, ",") != "a.MD,b.md,big.md" {
		t.Fatalf("files %v", names)
	}
	if len(files[2].Text) != aiAgentFileLimit {
		t.Fatalf("big file not cut: %d", len(files[2].Text))
	}
	if got := readAIAgentFiles(filepath.Join(dir, "missing")); len(got) != 0 {
		t.Fatalf("missing folder gave %v", got)
	}
	for i := 0; i < aiAgentFilesMax+3; i++ {
		write("z"+strings.Repeat("0", 3-len(itoa(i)))+itoa(i)+".md", "x")
	}
	if got := readAIAgentFiles(dir); len(got) != aiAgentFilesMax {
		t.Fatalf("read %d files", len(got))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	out := ""
	for n > 0 {
		out = string(rune('0'+n%10)) + out
		n /= 10
	}
	return out
}
