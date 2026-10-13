//go:build !linux

package agentclient

import "context"

// openRootTerminal: only Linux Agents run beside a root broker.
func openRootTerminal(context.Context, int, int) (terminalProcess, bool, error) {
	return nil, false, nil
}
