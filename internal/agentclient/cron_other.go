//go:build !windows

package agentclient

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// The crontab emulation is Windows-only; Linux uses crontab and cron.d.
func windowsCronOperation(protocol.OperationRequest) (string, error) { return "", errOperationInvalid }

func StartWindowsCron(context.Context) {}

// Websites on Windows run on the Agent-managed nginx for Windows.
func windowsWebsiteOperation(protocol.OperationRequest) (string, error) {
	return "", errOperationInvalid
}

func StartWindowsNginx(context.Context) {}

func windowsDatabaseOperation(protocol.OperationRequest) (string, error) {
	return "", errOperationInvalid
}
