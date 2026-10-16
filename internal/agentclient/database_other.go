//go:build !linux && !windows

package agentclient

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func validateAgentDatabaseRequest(protocol.DatabaseRequest) error { return errOperationInvalid }
func runDatabaseRequest(context.Context, protocol.DatabaseRequest) protocol.DatabaseResponse {
	return protocol.DatabaseResponse{Error: "database management is unavailable on this Agent platform"}
}
