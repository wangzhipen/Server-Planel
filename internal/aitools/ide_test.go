package aitools

import (
	"context"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestIDEShellInput(t *testing.T) {
	got := ideShellInput([]ai.IDEEnv{{Name: "PORT", Value: "3000"}, {Name: "MSG", Value: "it's"}}, "  npm run dev ", "bash")
	if !strings.HasPrefix(got, "export PORT='3000'; export MSG=") || !strings.HasSuffix(got, "; clear\nnpm run dev") {
		t.Fatalf("input = %q", got)
	}
	if ideShellInput(nil, "", "") != "" {
		t.Fatal("empty input should type nothing")
	}
	if ideShellInput(nil, "ls", "") != "ls" {
		t.Fatal("command alone")
	}
	// A computer without Git Bash opens PowerShell.
	if got := ideShellInput([]ai.IDEEnv{{Name: "MSG", Value: "it's"}}, "npm run dev", "powershell"); got != "$env:MSG = 'it''s'; Clear-Host\nnpm run dev" {
		t.Fatalf("powershell input = %q", got)
	}
	if got := ideShellInput([]ai.IDEEnv{{Name: "PORT", Value: "3000"}}, "", "cmd"); got != `set "PORT=3000" & cls` {
		t.Fatalf("cmd input = %q", got)
	}
}

func TestSuggestedRuns(t *testing.T) {
	ws := ai.Workspace{Detected: map[string]any{
		"markers":     []any{"package.json", "pnpm-lock.yaml", "go.mod", "docker-compose.yml"},
		"scripts":     []any{"dev: vite", "build: vite build"},
		"makeTargets": []string{"test", ".PHONY"},
	}}
	names := []string{}
	for _, run := range suggestedRuns(ws) {
		names = append(names, run.Name+"="+run.Command)
	}
	joined := strings.Join(names, "|")
	for _, want := range []string{"dev=pnpm run dev", "build=pnpm run build", "make test=make test", "go test=go test ./...", "compose up=docker compose up -d"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}
	if strings.Contains(joined, ".PHONY") {
		t.Error("hidden make target suggested")
	}
}

func TestIDEContextBypassesAIAccessOnly(t *testing.T) {
	if inIDE(context.Background()) || !inIDE(WithIDE(context.Background())) {
		t.Fatal("ide flag")
	}
	if _, err := (&Deps{}).IDEFileOp(context.Background(), "u", "admin", "w", "chmod", "a", ""); err == nil {
		t.Fatal("unknown op accepted")
	}
}
