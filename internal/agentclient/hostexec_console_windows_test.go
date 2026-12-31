package agentclient

import (
	"context"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// A disconnected client or a readiness timeout can close the console
// before Operations.open installs its waiter and output reader.
func TestConsoleCloseWithoutWaiter(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	terminal, err := startTerminal(ctx, powershellExecutable(), nil, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	console := terminal.(*windowsTerminal)
	cancel()
	select {
	case <-console.closed:
		if console.process != 0 || console.input.Fd() != ^uintptr(0) || console.output.Fd() != ^uintptr(0) {
			t.Fatal("process or pipes still open after cleanup")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("cancel did not finish cleanup without an external waiter")
	}
	if err := terminal.Wait(); err != nil {
		t.Fatal(err)
	}
}

// Host checks can close a session immediately after parsing the last frame,
// while the terminal reader is already waiting for another one.
func TestConsoleCloseReleasesIdleReader(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	terminal, err := startTerminal(ctx, powershellExecutable(), nil, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		_, _ = io.Copy(io.Discard, terminal)
	}()
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		_ = terminal.Close()
		_ = terminal.Close()
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("close blocked behind the output read")
	}
	waited := make(chan error, 1)
	go func() { waited <- terminal.Wait() }()
	select {
	case err := <-waited:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		stacks := make([]byte, 64<<10)
		n := runtime.Stack(stacks, true)
		t.Fatalf("console cleanup blocked\n%s", stacks[:n])
	}
	select {
	case <-readDone:
	case <-time.After(5 * time.Second):
		t.Fatal("output read is still running after close")
	}
}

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
