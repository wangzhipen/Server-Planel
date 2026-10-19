package agentclient

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// TestHostExecRunsInTheAgentWindowsConsole drives the Agent's real ConPTY
// PowerShell exactly as the panel's AI does and requires a framed, parsed
// answer within seconds (it previously timed out after 90 seconds).
func TestHostExecRunsInTheAgentWindowsConsole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	run := func(command string) (string, int, time.Duration) {
		terminal, err := startTerminal(ctx, powershellExecutable(), nil, 80, 24)
		if err != nil {
			t.Fatal(err)
		}
		defer terminal.Close()
		session := hostexec.NewWindowsConsoleSession(command)
		var mu sync.Mutex
		var raw strings.Builder
		go func() {
			buffer := make([]byte, 8192)
			for {
				n, readErr := terminal.Read(buffer)
				mu.Lock()
				raw.Write(buffer[:n])
				mu.Unlock()
				if readErr != nil {
					return
				}
			}
		}()
		started := time.Now()
		// A whole-suite run starts many PowerShells at once; allow for that.
		for time.Since(started) < 90*time.Second {
			mu.Lock()
			text := raw.String()
			mu.Unlock()
			if input := session.Next(text); input != "" {
				if _, err := terminal.Write([]byte(input)); err != nil {
					t.Fatal(err)
				}
			}
			if output, code, done := session.Parse(text); done {
				return output, code, time.Since(started)
			}
			time.Sleep(50 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		text := raw.String()
		t.Fatalf("no answer (%d bytes); console tail %q", len(text), text[max(0, len(text)-2500):])
		return "", 0, 0
	}

	// A long, multi-line script (the size of the Windows check-up) with
	// non-ASCII output and a failing native command at the end.
	var script strings.Builder
	for i := 0; i < 40; i++ {
		script.WriteString("Write-Output 'section padding to make the encoded script several kilobytes long'\n")
	}
	script.WriteString("Get-CimInstance Win32_LogicalDisk -Filter \"DriveType=3\" | Select-Object DeviceID,@{n='FreeGB';e={[math]::Round($_.FreeSpace/1GB,1)}} | Format-Table -AutoSize\n")
	script.WriteString("Write-Output '磁盘检查完成'\ncmd /c exit 4\n")
	output, code, took := run(script.String())
	if code != 4 || !strings.Contains(output, "C:") || !strings.Contains(output, "磁盘检查完成") || strings.Contains(output, "$__sp") {
		t.Fatalf("code=%d took=%s output=%q", code, took, output)
	}
	if took > 45*time.Second {
		t.Fatalf("took %s", took)
	}
	t.Logf("long script answered in %s", took)

	if output, code, _ := run("Get-Item 'C:\\definitely-missing-path'"); code != 1 || !strings.Contains(output, "definitely-missing-path") {
		t.Fatalf("cmdlet error: code=%d output=%q", code, output)
	}
}
