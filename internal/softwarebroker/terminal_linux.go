//go:build linux

package softwarebroker

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/rootterm"
	"golang.org/x/sys/unix"
)

// TerminalRequest sizes the root terminal the broker opens for the Agent.
type TerminalRequest struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// spawnTerminal is replaced in tests.
var spawnTerminal = defaultSpawnTerminal

func defaultSpawnTerminal(cols, rows int) (*os.File, *exec.Cmd, error) {
	return rootterm.Spawn(cols, rows)
}

// serveTerminal opens a root login shell and hands the PTY master to the
// already-authenticated Agent over this connection (SCM_RIGHTS). The
// connection then stays open as the session's lifeline: the broker writes the
// shell's exit status and closes it, and if the Agent goes away first the
// broker hangs up the shell.
func (h *handler) serveTerminal(w http.ResponseWriter, r *http.Request) {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	var request TerminalRequest
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "terminal request is not allowed", http.StatusBadRequest)
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "terminal is unavailable", http.StatusInternalServerError)
		return
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		return
	}
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return
	}
	_ = unixConn.SetDeadline(time.Time{})
	master, cmd, err := spawnTerminal(request.Cols, request.Rows)
	if err != nil {
		_, _ = unixConn.Write([]byte("error " + err.Error() + "\n"))
		_ = unixConn.Close()
		return
	}
	_, _, sendErr := unixConn.WriteMsgUnix([]byte{1}, unix.UnixRights(int(master.Fd())), nil)
	_ = master.Close()
	if sendErr != nil {
		rootterm.Hangup(cmd)
		go reapTerminal(cmd, nil)
		_ = unixConn.Close()
		return
	}
	superviseTerminal(cmd, unixConn)
}

func superviseTerminal(cmd *exec.Cmd, conn *net.UnixConn) {
	exited := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(exited) }) }
	go reapTerminal(cmd, func(code int) {
		finish()
		_, _ = conn.Write([]byte(fmt.Sprintf("exit %d\n", code)))
		_ = conn.Close()
	})
	go func() {
		// The Agent never writes after the request; any read result means it
		// closed the session (or its process ended).
		buffer := make([]byte, 64)
		for {
			if _, err := conn.Read(buffer); err != nil {
				break
			}
		}
		select {
		case <-exited:
			return
		default:
		}
		rootterm.Hangup(cmd)
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
			rootterm.Kill(cmd)
		}
	}()
}

func reapTerminal(cmd *exec.Cmd, done func(int)) {
	err := cmd.Wait()
	code := 0
	if err != nil {
		code = 1
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		}
	}
	if done != nil {
		done(code)
	}
}
