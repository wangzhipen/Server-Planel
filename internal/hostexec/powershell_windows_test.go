package hostexec

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runFramed feeds a framed command to a real non-interactive PowerShell the
// way the Windows Agent's "powershell" session does, then parses it.
func runFramed(t *testing.T, command string) (string, int) {
	t.Helper()
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	marker := newMarker()
	cmd := exec.Command(shell, "-NoLogo", "-NoProfile", "-NonInteractive", "-NoExit", "-Command", "-")
	cmd.Stdin = strings.NewReader(wrapPowerShell(command, marker) + "\r\nexit\r\n")
	raw, _ := cmd.CombinedOutput()
	output, code, ok := parse(stripPrompt(stripTerminalControl(string(raw)), marker), marker)
	if !ok {
		t.Fatalf("no end marker in %q", raw)
	}
	return strings.TrimSpace(output), code
}

func TestPowerShellFramingReportsOutputAndStatus(t *testing.T) {
	if output, code := runFramed(t, "Write-Output 'disk ok'; Write-Output '磁盘正常'"); code != 0 || !strings.Contains(output, "disk ok") || !strings.Contains(output, "磁盘正常") {
		t.Fatalf("plain: code=%d output=%q", code, output)
	}
	if output, code := runFramed(t, "cmd /c exit 3"); code != 3 {
		t.Fatalf("native exit: code=%d output=%q", code, output)
	}
	if output, code := runFramed(t, "Get-Item 'C:\\definitely-missing-path'"); code != 1 || !strings.Contains(output, "definitely-missing-path") {
		t.Fatalf("cmdlet error: code=%d output=%q", code, output)
	}
	multi := "$items = @(1, 2, 3)\nforeach ($i in $items) {\n  Write-Output \"item $i\"\n}"
	if output, code := runFramed(t, multi); code != 0 || !strings.Contains(output, "item 3") || strings.Contains(output, "AIB") {
		t.Fatalf("multi-line: code=%d output=%q", code, output)
	}
}

func TestStripTerminalControl(t *testing.T) {
	raw := "\x1b[2J\x1b[m\x1b[H\x1b]0;Admin: powershell\x07\x1b[?25hPS C:\\> \x1b[93mGet-Date\x1b[m"
	if got := stripTerminalControl(raw); got != "PS C:\\> Get-Date" {
		t.Fatalf("got %q", got)
	}
}
