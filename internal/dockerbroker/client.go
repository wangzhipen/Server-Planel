package dockerbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerpolicy "github.com/dapenginfo/server-panel-v4/internal/docker"
)

const maxResponseBytes = 1 << 20

// Request returns handled=false only when the broker socket is absent. Once a
// socket exists, connection or protocol failures are terminal and are never
// retried through the Agent's unprivileged Docker CLI path.
func Request(ctx context.Context, socket string, request protocol.DockerRequest) (protocol.DockerResponse, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return protocol.DockerResponse{}, false
	}
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return protocol.DockerResponse{Error: "restricted Docker broker is unavailable"}, true
	}
	body, err := json.Marshal(request)
	if err != nil || len(body) > 64<<10 {
		return protocol.DockerResponse{Error: "Docker request is invalid"}, true
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", socket)
	}}
	timeout := 32 * time.Second
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action == "create" || (strings.HasPrefix(action, "compose_") || strings.HasPrefix(action, "project_")) {
		timeout = 122 * time.Second
	}
	if extended := dockerpolicy.RegistryActionTimeout(action); extended > 0 {
		timeout = extended + 2*time.Second
	}
	client := &http.Client{Transport: transport, Timeout: timeout}
	defer transport.CloseIdleConnections()
	requestCtx, cancel := context.WithTimeout(ctx, timeout-time.Second)
	defer cancel()
	httpRequest, err := http.NewRequestWithContext(requestCtx, http.MethodPost, "http://docker-broker/v1/action", bytes.NewReader(body))
	if err != nil {
		return protocol.DockerResponse{Error: "Docker request is invalid"}, true
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	response, err := client.Do(httpRequest)
	if err != nil {
		return protocol.DockerResponse{Error: "restricted Docker broker connection failed"}, true
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil || len(data) > maxResponseBytes {
		return protocol.DockerResponse{Error: "restricted Docker broker response is invalid"}, true
	}
	var result protocol.DockerResponse
	if json.Unmarshal(data, &result) != nil {
		return protocol.DockerResponse{Error: "restricted Docker broker rejected the request"}, true
	}
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusForbidden && safePolicyRejection(result.Error) {
			return result, true
		}
		return protocol.DockerResponse{Error: "restricted Docker broker rejected the request"}, true
	}
	return result, true
}

func safePolicyRejection(message string) bool {
	switch strings.TrimSpace(message) {
	case "Docker operation is not allowed by the restricted broker",
		"Path-based Compose is restricted to acceptance fixtures; use a managed Compose project request":
		return true
	default:
		return false
	}
}
