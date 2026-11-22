//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/gorilla/websocket"
	"golang.org/x/sys/windows"
)

// A local terminal runs a shell on this computer inside a pseudo console and
// speaks the same frames as a panel terminal, so the terminal page needs no
// second implementation for it.

const localShellPrefix = "local:"

// localShellCommand is the program a local tab of the given kind starts.
func localShellCommand(kind string) (string, error) {
	switch kind {
	case "powershell":
		if path, err := exec.LookPath("pwsh.exe"); err == nil {
			return `"` + path + `" -NoLogo`, nil
		}
		return "powershell.exe -NoLogo", nil
	case "cmd":
		return "cmd.exe", nil
	case "wsl":
		path, err := exec.LookPath("wsl.exe")
		if err != nil {
			return "", errors.New("WSL is not installed on this computer")
		}
		return `"` + path + `" ~`, nil
	}
	return "", errors.New("unknown local shell")
}

// localShells lists the kinds available here, for the page's menu.
func localShells() []string {
	kinds := []string{"powershell", "cmd"}
	if _, err := exec.LookPath("wsl.exe"); err == nil {
		kinds = append(kinds, "wsl")
	}
	return kinds
}

type conPTY struct {
	console windows.Handle
	process windows.Handle
	thread  windows.Handle
	input   *os.File
	output  *os.File
	once    sync.Once
}

func startConPTY(commandLine string, cols, rows int) (*conPTY, error) {
	home, _ := os.UserHomeDir()
	return startConPTYIn(commandLine, home, nil, cols, rows)
}

// startConPTYIn starts the program in dir; env, when given, is added to
// this process's environment (a name given again replaces it).
func startConPTYIn(commandLine, dir string, env []string, cols, rows int) (*conPTY, error) {
	var inRead, inWrite, outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, err
	}
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		windows.CloseHandle(inRead)
		windows.CloseHandle(inWrite)
		return nil, err
	}
	var console windows.Handle
	err := windows.CreatePseudoConsole(consoleSize(cols, rows), inRead, outWrite, 0, &console)
	// The pseudo console holds its own copies of these ends.
	windows.CloseHandle(inRead)
	windows.CloseHandle(outWrite)
	if err != nil {
		windows.CloseHandle(inWrite)
		windows.CloseHandle(outRead)
		return nil, err
	}
	pty := &conPTY{console: console, input: os.NewFile(uintptr(inWrite), "conpty-in"), output: os.NewFile(uintptr(outRead), "conpty-out")}
	attributes, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		pty.Close()
		return nil, err
	}
	defer attributes.Delete()
	// The attribute's value is the console handle itself, not its address.
	if err := attributes.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&console)), unsafe.Sizeof(console)); err != nil {
		pty.Close()
		return nil, err
	}
	startup := windows.StartupInfoEx{ProcThreadAttributeList: attributes.List()}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	// No inherited standard handles: the shell's console is the pseudo console.
	startup.Flags = windows.STARTF_USESTDHANDLES
	command, err := windows.UTF16PtrFromString(commandLine)
	if err != nil {
		pty.Close()
		return nil, err
	}
	var directory *uint16
	if dir != "" {
		directory, _ = windows.UTF16PtrFromString(dir)
	}
	var block *uint16
	if len(env) > 0 {
		block = environmentBlock(env)
	}
	var info windows.ProcessInformation
	if err := windows.CreateProcess(nil, command, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT, block, directory, &startup.StartupInfo, &info); err != nil {
		pty.Close()
		return nil, err
	}
	pty.process, pty.thread = info.Process, info.Thread
	return pty, nil
}

// environmentBlock is this process's environment with extra added, in the
// form CreateProcess takes.
func environmentBlock(extra []string) *uint16 {
	values := map[string]string{}
	order := []string{}
	for _, entry := range append(os.Environ(), extra...) {
		name, _, found := strings.Cut(entry, "=")
		if !found || name == "" {
			continue
		}
		key := strings.ToUpper(name)
		if _, seen := values[key]; !seen {
			order = append(order, key)
		}
		values[key] = entry
	}
	sort.Strings(order)
	var block []uint16
	for _, key := range order {
		encoded, err := windows.UTF16FromString(values[key])
		if err != nil {
			continue
		}
		block = append(block, encoded...)
	}
	block = append(block, 0)
	return &block[0]
}

func consoleSize(cols, rows int) windows.Coord {
	clamp := func(value, low, high int) int16 {
		if value < low {
			return int16(low)
		}
		if value > high {
			return int16(high)
		}
		return int16(value)
	}
	return windows.Coord{X: clamp(cols, 2, 1000), Y: clamp(rows, 1, 500)}
}

func (p *conPTY) Resize(cols, rows int) error {
	return windows.ResizePseudoConsole(p.console, consoleSize(cols, rows))
}

// Wait returns the shell's exit code once it ends.
func (p *conPTY) Wait() int {
	if _, err := windows.WaitForSingleObject(p.process, windows.INFINITE); err != nil {
		return -1
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.process, &code); err != nil {
		return -1
	}
	return int(code)
}

// Close ends the shell and everything holding the console.
func (p *conPTY) Close() {
	p.once.Do(func() {
		if p.process != 0 {
			var code uint32
			if windows.GetExitCodeProcess(p.process, &code) == nil && code == 259 { // STILL_ACTIVE
				_ = windows.TerminateProcess(p.process, 1)
			}
		}
		_ = p.input.Close()
		// Closing the console ends the output stream, which lets the reader finish.
		windows.ClosePseudoConsole(p.console)
		_ = p.output.Close()
		if p.thread != 0 {
			windows.CloseHandle(p.thread)
		}
		if p.process != 0 {
			windows.CloseHandle(p.process)
		}
	})
}

// utf8Split keeps a character cut across two reads for the next one.
func utf8Split(data []byte) (complete, rest []byte) {
	cut := len(data)
	for back := 1; back <= 3 && back <= len(data); back++ {
		start := data[len(data)-back]
		if start&0xC0 == 0x80 {
			continue
		}
		if start >= 0xC0 && !utf8.FullRune(data[len(data)-back:]) {
			cut = len(data) - back
		}
		break
	}
	return data[:cut], data[cut:]
}

func (g *Gateway) serveLocalShell(writer http.ResponseWriter, request *http.Request) {
	kind := strings.TrimPrefix(request.URL.Query().Get("hostId"), localShellPrefix)
	page, err := relayUpgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer page.Close()
	commandLine, err := localShellCommand(kind)
	relayConPTY(page, commandLine, err, "Local")
}

// pageSender writes terminal frames to a page, one at a time.
func pageSender(page *websocket.Conn) func(value any) error {
	var sendMu sync.Mutex
	return func(value any) error {
		data, _ := json.Marshal(value)
		sendMu.Lock()
		defer sendMu.Unlock()
		_ = page.SetWriteDeadline(time.Now().Add(relayWriteLimit))
		return page.WriteMessage(websocket.TextMessage, data)
	}
}

// relayConPTY runs commandLine in a pseudo console and joins it to the page,
// in the panel terminal's frames.
func relayConPTY(page *websocket.Conn, commandLine string, commandErr error, transport string) {
	send := pageSender(page)
	if commandErr != nil {
		_ = send(map[string]any{"type": "error", "error": commandErr.Error()})
		return
	}
	pty, err := startConPTY(commandLine, 120, 30)
	if err != nil {
		_ = send(map[string]any{"type": "error", "error": "could not start the shell: " + err.Error()})
		return
	}
	defer pty.Close()
	_ = send(map[string]any{"type": "opened", "transport": transport})

	output := make(chan struct{})
	go func() {
		defer close(output)
		buffer := make([]byte, 32*1024)
		var pending []byte
		for {
			count, err := pty.output.Read(buffer)
			if count > 0 {
				data, rest := utf8Split(append(pending, buffer[:count]...))
				pending = append([]byte(nil), rest...)
				if len(data) > 0 && send(map[string]any{"type": "output", "data": string(data)}) != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		code := pty.Wait()
		// Let the last of the output reach the page first.
		select {
		case <-output:
		case <-time.After(500 * time.Millisecond):
		}
		_ = send(map[string]any{"type": "exit", "exitCode": code})
		_ = page.Close()
	}()
	for {
		_, data, err := page.ReadMessage()
		if err != nil {
			return
		}
		var frame struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}
		if json.Unmarshal(data, &frame) != nil {
			continue
		}
		switch frame.Type {
		case "input":
			if _, err := pty.input.Write([]byte(frame.Data)); err != nil {
				return
			}
		case "resize":
			if frame.Cols > 0 && frame.Rows > 0 {
				_ = pty.Resize(frame.Cols, frame.Rows)
			}
		case "ping":
			_ = send(map[string]any{"type": "pong"})
		case "close", "relay-close":
			return
		}
	}
}

func (g *Gateway) serveLocalShells(writer http.ResponseWriter) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(writer).Encode(map[string]any{"shells": localShells()})
}
