// Package softwarebroker implements the structured privilege boundary for a
// non-root Agent. The caller supplies catalog identifiers, never commands.
package softwarebroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

const SocketPath = "/run/server-panel-software-broker/broker.sock"
const MaxOutputBytes = 512 << 10
const OperationTimeout = 30 * time.Minute

// OperationRequestTimeout bounds one privileged host operation.
const OperationRequestTimeout = 90 * time.Second

// Request never falls back after discovering a configured broker. Permission,
// protocol, and connection failures must remain failures of the same operation.
func Request(ctx context.Context, socket string, request protocol.SoftwareRequest) (protocol.SoftwareResponse, bool) {
	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return protocol.SoftwareResponse{}, false
	}
	failure := protocol.SoftwareResponse{Operation: request.Operation, Software: request.Software, Error: "restricted software helper is unavailable"}
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return failure, true
	}
	body, err := json.Marshal(request)
	if err != nil || len(body) > 4096 {
		return failure, true
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	timeout := OperationTimeout + 5*time.Second
	if request.Operation == "preflight" {
		timeout = 20 * time.Second
	}
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, "http://software-helper/v1/software", bytes.NewReader(body))
	if err != nil {
		return failure, true
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Transport: transport, Timeout: timeout}).Do(req)
	if err != nil {
		return failure, true
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, MaxOutputBytes+8193))
	var result protocol.SoftwareResponse
	if err != nil || len(data) > MaxOutputBytes+8192 || json.Unmarshal(data, &result) != nil || result.Operation != request.Operation || result.Software != request.Software || response.StatusCode != http.StatusOK {
		return failure, true
	}
	return result, true
}

// RequestOperation runs a closed-vocabulary host operation through the
// broker. handled=false means no broker socket exists on this host.
func RequestOperation(ctx context.Context, socket string, request protocol.OperationRequest) (protocol.OperationResponse, bool) {
	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return protocol.OperationResponse{}, false
	}
	failure := protocol.OperationResponse{Area: request.Area, Action: request.Action, Error: "restricted operation helper is unavailable"}
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return failure, true
	}
	body, err := json.Marshal(request)
	if err != nil || len(body) > 16<<10 {
		return failure, true
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	timeout := OperationRequestTimeout + 5*time.Second
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, "http://software-helper/v1/operation", bytes.NewReader(body))
	if err != nil {
		return failure, true
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Transport: transport, Timeout: timeout}).Do(req)
	if err != nil {
		return failure, true
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		// An older broker without the operation endpoint.
		return protocol.OperationResponse{}, false
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, MaxOutputBytes+8193))
	var result protocol.OperationResponse
	if err != nil || response.StatusCode != http.StatusOK || json.Unmarshal(data, &result) != nil {
		failure.Error = "restricted operation helper rejected the request"
		return failure, true
	}
	return result, true
}
