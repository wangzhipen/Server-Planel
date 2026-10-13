//go:build linux

package agentclient

import (
	"context"
	"sync"

	"github.com/dapenginfo/server-panel-v4/internal/softwarebroker"
	"golang.org/x/sys/unix"
)

// brokerTerminal is a root login shell owned by the root broker. The Agent
// holds only the PTY master, so it reads, writes and resizes as usual.
type brokerTerminal struct {
	root  *softwarebroker.RootTerminal
	close sync.Once
}

// openRootTerminal returns handled=false when no broker can provide a root
// shell, so the caller keeps the unprivileged fallback.
func openRootTerminal(ctx context.Context, cols, rows int) (terminalProcess, bool, error) {
	root, handled, err := softwarebroker.OpenRootTerminal(ctx, softwarebroker.SocketPath, cols, rows)
	if !handled || err != nil {
		return nil, handled, err
	}
	terminal := &brokerTerminal{root: root}
	go func() {
		<-ctx.Done()
		_ = terminal.Close()
	}()
	return terminal, true, nil
}

func (t *brokerTerminal) Read(value []byte) (int, error)  { return t.root.PTY.Read(value) }
func (t *brokerTerminal) Write(value []byte) (int, error) { return t.root.PTY.Write(value) }
func (t *brokerTerminal) Wait() error                     { return t.root.Wait() }
func (t *brokerTerminal) Close() error {
	var err error
	t.close.Do(func() { err = t.root.Close() })
	return err
}
func (t *brokerTerminal) Resize(cols, rows int) error {
	return unix.IoctlSetWinsize(int(t.root.PTY.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
}
