//go:build !linux

package agentclient

import (
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func runDockerRequest(protocol.DockerRequest) protocol.DockerResponse {
	return protocol.DockerResponse{Error: "Docker management is unavailable on this Agent platform"}
}
