//go:build linux

package softwarebroker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// RootTerminal is a broker-owned root shell whose PTY master now belongs to
// the Agent. Lifeline is the broker connection that reports the exit status.
type RootTerminal struct {
	PTY      *os.File
	Lifeline *net.UnixConn
}

// Wait blocks until the broker reports the shell's exit or the lifeline
// closes, and returns a non-nil error for a non-zero exit.
func (t *RootTerminal) Wait() error {
	reader := bufio.NewReader(t.Lifeline)
	line, err := reader.ReadString('\n')
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "exit ") {
		code, convErr := strconv.Atoi(strings.TrimPrefix(line, "exit "))
		if convErr == nil && code == 0 {
			return nil
		}
		return fmt.Errorf("root shell exited with status %s", strings.TrimPrefix(line, "exit "))
	}
	if err != nil {
		return nil
	}
	return errors.New("root shell ended unexpectedly")
}

// Close releases the PTY and the lifeline; the broker then hangs up the shell.
func (t *RootTerminal) Close() error {
	return errors.Join(t.PTY.Close(), t.Lifeline.Close())
}

// OpenRootTerminal asks the root broker for a login shell. handled=false
// means no broker (or an older broker without terminals) is available and the
// caller should fall back to an unprivileged shell.
func OpenRootTerminal(ctx context.Context, socket string, cols, rows int) (*RootTerminal, bool, error) {
	if info, err := os.Lstat(socket); err != nil || info.Mode()&os.ModeSocket == 0 {
		return nil, false, nil
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, false, nil
	}
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, false, nil
	}
	body, _ := json.Marshal(TerminalRequest{Cols: cols, Rows: rows})
	request := fmt.Sprintf("POST /v1/terminal HTTP/1.1\r\nHost: software-helper\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
	_ = unixConn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err = unixConn.Write([]byte(request)); err != nil {
		_ = unixConn.Close()
		return nil, false, nil
	}
	data := make([]byte, 512)
	oob := make([]byte, unix.CmsgSpace(4))
	n, oobn, _, _, err := unixConn.ReadMsgUnix(data, oob)
	if err != nil {
		_ = unixConn.Close()
		return nil, false, nil
	}
	if oobn == 0 {
		_ = unixConn.Close()
		text := strings.TrimSpace(string(data[:n]))
		if strings.HasPrefix(text, "error ") {
			return nil, true, errors.New(strings.TrimPrefix(text, "error "))
		}
		// An HTTP status line: an older broker without terminals, or a
		// rejected caller. Either way the unprivileged shell remains.
		return nil, false, nil
	}
	messages, err := unix.ParseSocketControlMessage(oob[:oobn])
	if err != nil || len(messages) != 1 {
		_ = unixConn.Close()
		return nil, true, errors.New("root terminal handoff is invalid")
	}
	fds, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(fds) != 1 {
		for _, fd := range fds {
			_ = unix.Close(fd)
		}
		_ = unixConn.Close()
		return nil, true, errors.New("root terminal handoff is invalid")
	}
	unix.CloseOnExec(fds[0])
	if n < 1 || data[0] != 1 {
		_ = unix.Close(fds[0])
		_ = unixConn.Close()
		return nil, true, errors.New("root terminal handoff is invalid")
	}
	_ = unixConn.SetDeadline(time.Time{})
	return &RootTerminal{PTY: os.NewFile(uintptr(fds[0]), "root-pty"), Lifeline: unixConn}, true, nil
}
