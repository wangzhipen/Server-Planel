//go:build !windows

package agentclient

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// The crontab emulation is Windows-only; Linux uses crontab and cron.d.
func windowsCronOperation(protocol.OperationRequest) (string, error) { return "", errOperationInvalid }

func StartWindowsCron(context.Context) {}
