//go:build !windows

package agentclient

import (
	"errors"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// startAgentUpgradeWorker: Linux Agents are upgraded over the host execution
// channel instead.
func startAgentUpgradeWorker(protocol.OperationRequest) error {
	return errors.New("self-upgrade is only available on Windows")
}
