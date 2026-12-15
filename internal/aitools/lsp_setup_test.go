package aitools

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The install button ran prose such as "安装 clangd（apt install …）" in
// the terminal (r535): every command must be one runnable line.
func TestLanguageServerSetupCommands(t *testing.T) {
	for _, spec := range lspSpecs {
		posix, windows := lspSetup(spec.Lang, false), lspSetup(spec.Lang, true)
		if spec.Lang == "java" {
			if posix != "" || windows != "" {
				t.Fatalf("java has no one-step install: %q %q", posix, windows)
			}
			continue
		}
		if posix == "" || windows == "" {
			t.Fatalf("%s: no install command", spec.Lang)
		}
		if strings.ContainsAny(posix+windows, "\t\n") {
			t.Fatalf("%s: tabs or line breaks would upset the terminal", spec.Lang)
		}
		if strings.ContainsAny(windows, "&|;$()") {
			t.Fatalf("%s: the computer's command must run in PowerShell too: %q", spec.Lang, windows)
		}
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	for _, spec := range lspSpecs {
		script := lspSetup(spec.Lang, false)
		if script == "" {
			continue
		}
		if out, err := exec.Command("sh", "-n", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", spec.Lang, err, out)
		}
	}
	// With no installer on PATH the step says what is missing and the shell
	// carries on (a failing step must not close the terminal).
	empty := t.TempDir()
	for _, lang := range []string{"typescript", "go", "rust"} {
		cmd := exec.Command("sh", "-c", lspSetup(lang, false)+"; echo STILL-HERE")
		cmd.Env = append(os.Environ(), "PATH="+empty, "HOME="+empty)
		out, _ := cmd.CombinedOutput()
		if !strings.Contains(string(out), "没有找到") || !strings.Contains(string(out), "STILL-HERE") || strings.Contains(string(out), "✓") {
			t.Fatalf("%s with nothing installed:\n%s", lang, out)
		}
	}
}
