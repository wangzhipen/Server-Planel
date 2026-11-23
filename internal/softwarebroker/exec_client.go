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
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// MaxExecCommandBytes bounds one root command; MaxExecOutputBytes bounds its
// reply, which has to fit in one tunnel frame after JSON encoding.
const (
	MaxExecCommandBytes = 256 << 10
	MaxExecOutputBytes  = 256 << 10
	MaxExecSeconds      = 600
	MaxExecEnvEntries   = 8
	MaxExecEnvValueLen  = 4096
)

var (
	// ErrNoBroker means this host has no root broker running.
	ErrNoBroker = errors.New("root broker is not running")
	// ErrBrokerTooOld means the broker predates the exec endpoint.
	ErrBrokerTooOld = errors.New("root broker has no exec endpoint")
)

// AllowedSecretEnvKey reports whether name is permitted in exec Env injection.
// Only credential variables needed by managed CLI tools are accepted so callers
// cannot override loader/shell variables like LD_PRELOAD, PATH, or BASH_ENV.
func AllowedSecretEnvKey(name string) bool {
	switch name {
	case "REDISCLI_AUTH", "MYSQL_PWD", "PGPASSWORD":
		return true
	default:
		return false
	}
}

// ValidateExecEnv verifies that every entry in env is an allowlisted secret key
// with a bounded, NUL-free value.
func ValidateExecEnv(env map[string]string) bool {
	if len(env) > MaxExecEnvEntries {
		return false
	}
	for key, value := range env {
		if !AllowedSecretEnvKey(key) || len(value) > MaxExecEnvValueLen || strings.ContainsRune(value, 0) {
			return false
		}
	}
	return true
}

// RequestExec runs one /bin/sh command as root through the broker. Cancelling
// ctx closes the connection, and the broker then kills the command's process
// group.
func RequestExec(ctx context.Context, socket, command string, timeoutSeconds int) (protocol.OperationResponse, error) {
	return RequestExecWithEnv(ctx, socket, command, nil, timeoutSeconds)
}

// RequestExecWithEnv runs one /bin/sh command as root through the broker with
// allowlisted secret environment variables injected directly into the child
// process environment (never interpolated into the command string).
func RequestExecWithEnv(ctx context.Context, socket, command string, env map[string]string, timeoutSeconds int) (protocol.OperationResponse, error) {
	if !ValidateExecEnv(env) {
		return protocol.OperationResponse{}, errors.New("root helper rejected environment variables")
	}
	if info, err := os.Lstat(socket); errors.Is(err, os.ErrNotExist) {
		return protocol.OperationResponse{}, ErrNoBroker
	} else if err != nil || info.Mode()&os.ModeSocket == 0 {
		return protocol.OperationResponse{}, errors.New("root helper is unavailable")
	}
	body, err := json.Marshal(protocol.OperationRequest{Area: "exec", Action: "root", Command: command, Env: env, TimeoutSeconds: timeoutSeconds, Confirm: true})
	if err != nil {
		return protocol.OperationResponse{}, err
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	requestCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second+15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, "http://software-helper/v1/exec", bytes.NewReader(body))
	if err != nil {
		return protocol.OperationResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return protocol.OperationResponse{}, errors.New("root helper is unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return protocol.OperationResponse{}, ErrBrokerTooOld
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	var result protocol.OperationResponse
	if err != nil || response.StatusCode != http.StatusOK || json.Unmarshal(data, &result) != nil {
		return protocol.OperationResponse{}, errors.New("root helper rejected the command")
	}
	return result, nil
}
