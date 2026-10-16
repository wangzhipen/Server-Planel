//go:build !linux && !windows

package agentclient

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
)

func validateAgentDockerRequest(request protocol.DockerRequest) error {
	return dockerservice.ValidateRequest(request)
}

func runDockerRequest(context.Context, protocol.DockerRequest) protocol.DockerResponse {
	return protocol.DockerResponse{Error: "Docker management is unavailable on this Agent platform"}
}
