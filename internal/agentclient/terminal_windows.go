//go:build windows

package agentclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsTerminal struct {
	input       *windowsPipe
	output      *windowsPipe
	initial     []byte
	readErr     error
	console     windows.Handle
	process     windows.Handle
	consoleOnce sync.Once
	closeOnce   sync.Once
	cleanupOnce sync.Once
}

type windowsPipe struct {
	handle windows.Handle
}

func (p *windowsPipe) Read(value []byte) (int, error) {
	var read uint32
	err := windows.ReadFile(p.handle, value, &read, nil)
	return int(read), err
}

func (p *windowsPipe) Write(value []byte) (int, error) {
	var written uint32
	err := windows.WriteFile(p.handle, value, &written, nil)
	return int(written), err
}

func (p *windowsPipe) Close() error { return windows.CloseHandle(p.handle) }

func startTerminal(ctx context.Context, command string, args []string, cols, rows int) (terminalProcess, error) {
	// PowerShell must remain interactive when attached to a ConPTY.  The
	// `-Command -` form requires a redirected standard input handle and exits
	// immediately under a pseudo-console.  Run the UTF-8 setup as the startup
	// command instead, and keep `-NoExit` so subsequent PTY input is consumed.
	if strings.EqualFold(filepath.Base(command), "powershell.exe") {
		const utf8Setup = `$utf8=[Text.UTF8Encoding]::new($false);[Console]::InputEncoding=$utf8;[Console]::OutputEncoding=$utf8;$OutputEncoding=$utf8;$global:serverPanelPromptReady=$false;function global:prompt { if (-not $global:serverPanelPromptReady) { [Console]::Write('__SERVER_PANEL_TERMINAL_READY_51D6C2A8__'); $global:serverPanelPromptReady=$true }; "PS $($executionContext.SessionState.Path.CurrentLocation)> " }`
		args = []string{"-NoLogo", "-NoProfile", "-ExecutionPolicy", "Bypass", "-NoExit", "-Command", utf8Setup}
	}
	var ptyInput, commandInput windows.Handle
	if err := windows.CreatePipe(&ptyInput, &commandInput, nil, 0); err != nil {
		return nil, err
	}
	var commandOutput, ptyOutput windows.Handle
	if err := windows.CreatePipe(&commandOutput, &ptyOutput, nil, 0); err != nil {
		_ = windows.CloseHandle(ptyInput)
		_ = windows.CloseHandle(commandInput)
		return nil, err
	}
	cleanupPipes := func() {
		_ = windows.CloseHandle(ptyInput)
		_ = windows.CloseHandle(commandInput)
		_ = windows.CloseHandle(commandOutput)
		_ = windows.CloseHandle(ptyOutput)
	}

	var console windows.Handle
	if err := windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, ptyInput, ptyOutput, 0, &console); err != nil {
		cleanupPipes()
		return nil, err
	}
	attributes, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		windows.ClosePseudoConsole(console)
		cleanupPipes()
		return nil, err
	}
	defer attributes.Delete()
	// PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE expects the HPCON value itself as
	// lpValue (unlike handle-list attributes, which expect an array address).
	if err = attributes.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, pseudoConsoleValue(console), unsafe.Sizeof(console)); err != nil {
		windows.ClosePseudoConsole(console)
		cleanupPipes()
		return nil, err
	}
	startup := windows.StartupInfoEx{
		StartupInfo: windows.StartupInfo{
			Cb:    uint32(unsafe.Sizeof(windows.StartupInfoEx{})),
			Flags: windows.STARTF_USESTDHANDLES,
		},
		ProcThreadAttributeList: attributes.List(),
	}
	commandLine, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{command}, args...)))
	if err != nil {
		windows.ClosePseudoConsole(console)
		cleanupPipes()
		return nil, err
	}
	var process windows.ProcessInformation
	if err = windows.CreateProcess(nil, commandLine, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT, nil, nil, &startup.StartupInfo, &process); err != nil {
		windows.ClosePseudoConsole(console)
		cleanupPipes()
		return nil, err
	}
	_ = windows.CloseHandle(process.Thread)
	// CreatePseudoConsole retains the PTY endpoints. Closing our copies lets
	// the command-side output pipe reach EOF after the attached process exits.
	_ = windows.CloseHandle(ptyInput)
	_ = windows.CloseHandle(ptyOutput)
	terminal := &windowsTerminal{
		input:   &windowsPipe{handle: commandInput},
		output:  &windowsPipe{handle: commandOutput},
		console: console,
		process: process.Process,
	}
	if strings.EqualFold(filepath.Base(command), "powershell.exe") {
		// A loaded host (antivirus scans, many sessions, a saturated CPU) can
		// take well over 30s to start PowerShell; failing early only shows users
		// a broken terminal. The browser waits longer than this bound.
		readyContext, cancel := context.WithTimeout(ctx, terminalReadyTimeout)
		defer cancel()
		if err := terminal.waitReady(readyContext); err != nil {
			_ = terminal.Close()
			return nil, fmt.Errorf("PowerShell pseudo console did not reach its input prompt: %w", err)
		}
	}
	go func() {
		<-ctx.Done()
		_ = terminal.Close()
	}()
	return terminal, nil
}

// pseudoConsoleValue preserves the HPCON bit pattern as the PVOID value
// required by PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE. It is not the address of a
// Go variable containing the handle.
func pseudoConsoleValue(console windows.Handle) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&console))
}

const terminalReadyMarker = "__SERVER_PANEL_TERMINAL_READY_51D6C2A8__"

func (t *windowsTerminal) waitReady(ctx context.Context) error {
	result := make(chan error, 1)
	go func() { result <- t.readUntilReady() }()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		_ = t.Close()
		return ctx.Err()
	}
}

func (t *windowsTerminal) readUntilReady() error {
	marker := []byte(terminalReadyMarker)
	collected := make([]byte, 0, 4096)
	chunk := make([]byte, 4096)
	for {
		n, err := t.output.Read(chunk)
		if n > 0 {
			collected = append(collected, chunk[:n]...)
			if index := bytes.Index(collected, marker); index >= 0 {
				t.initial = make([]byte, 0, len(collected)-len(marker))
				t.initial = append(t.initial, collected[:index]...)
				t.initial = append(t.initial, collected[index+len(marker):]...)
				return nil
			}
			if len(collected) > 64*1024 {
				return errors.New("PowerShell startup output exceeded the readiness bound")
			}
		}
		if err != nil {
			return err
		}
	}
}

func (t *windowsTerminal) Read(value []byte) (int, error) {
	if len(value) == 0 {
		return 0, nil
	}
	marker := []byte(terminalReadyMarker)
	for {
		if index := bytes.Index(t.initial, marker); index >= 0 {
			if index == 0 {
				t.initial = t.initial[len(marker):]
				continue
			}
			length := index
			if length > len(value) {
				length = len(value)
			}
			n := copy(value, t.initial[:length])
			t.initial = t.initial[n:]
			return n, nil
		}
		hold := 0
		maxHold := len(marker) - 1
		if maxHold > len(t.initial) {
			maxHold = len(t.initial)
		}
		for size := maxHold; size > 0; size-- {
			if bytes.Equal(t.initial[len(t.initial)-size:], marker[:size]) {
				hold = size
				break
			}
		}
		ready := len(t.initial) - hold
		if ready > 0 {
			if ready > len(value) {
				ready = len(value)
			}
			n := copy(value, t.initial[:ready])
			t.initial = t.initial[n:]
			return n, nil
		}
		if t.readErr != nil {
			return 0, t.readErr
		}
		chunk := make([]byte, 4096)
		n, err := t.output.Read(chunk)
		if n > 0 {
			t.initial = append(t.initial, chunk[:n]...)
		}
		if err != nil {
			t.readErr = err
		}
		if n == 0 && err == nil {
			continue
		}
	}
}

func (t *windowsTerminal) Write(value []byte) (int, error) { return t.input.Write(value) }
func (t *windowsTerminal) Resize(cols, rows int) error {
	if err := windows.ResizePseudoConsole(t.console, windows.Coord{X: int16(cols), Y: int16(rows)}); err != nil {
		return err
	}
	// ConPTY delivers the resize as an asynchronous console event. Waiting a
	// bounded interval before the next input keeps PowerShell's RawUI
	// dimensions consistent for callers that resize and immediately submit a
	// command. A very short delay races the console event on loaded Windows
	// agents, so keep this at a small but observable quarter second.
	time.Sleep(250 * time.Millisecond)
	return nil
}
func (t *windowsTerminal) Wait() error {
	result, err := windows.WaitForSingleObject(t.process, windows.INFINITE)
	if err != nil {
		return err
	}
	if result != windows.WAIT_OBJECT_0 {
		return errors.New("PowerShell pseudo console wait failed")
	}
	t.cleanup()
	return nil
}

func (t *windowsTerminal) closeConsole() {
	t.consoleOnce.Do(func() { windows.ClosePseudoConsole(t.console) })
}

func (t *windowsTerminal) Close() error {
	t.closeOnce.Do(func() {
		// ClosePseudoConsole waits for attached clients to exit. Terminate the
		// child and cancel pipe I/O first, then perform the bounded cleanup in a
		// separate goroutine. This keeps an explicit close from racing Wait's
		// console teardown and blocking the tunnel handler indefinitely.
		_ = windows.TerminateProcess(t.process, 1)
		_ = windows.CancelIoEx(t.input.handle, nil)
		_ = windows.CancelIoEx(t.output.handle, nil)
		_ = t.input.Close()
		_ = t.output.Close()
		go t.cleanup()
	})
	return nil
}

func (t *windowsTerminal) cleanup() {
	t.cleanupOnce.Do(func() {
		// A process may still be unwinding after TerminateProcess. Never wait
		// forever in a request or tunnel goroutine; if it does not terminate in
		// time, skip ClosePseudoConsole (which is itself an unbounded wait) and
		// let the OS reclaim the handle with the process.
		result, _ := windows.WaitForSingleObject(t.process, 5_000)
		if result == windows.WAIT_OBJECT_0 {
			t.closeConsole()
		}
		_ = windows.CloseHandle(t.process)
	})
}
