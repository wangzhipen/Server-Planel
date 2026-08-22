//go:build !linux

package agentclient

import "github.com/dapenginfo/server-panel-v4/internal/agent/protocol"

func validateAgentDatabaseRequest(protocol.DatabaseRequest) error { return errOperationInvalid }
func runDatabaseRequest(protocol.DatabaseRequest) protocol.DatabaseResponse {
	return protocol.DatabaseResponse{Error: "database management is unavailable on this Agent platform"}
}
