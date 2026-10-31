package operations

import (
	"context"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// The "exec" area runs a panel-built PowerShell script on a Windows Agent
// (action "powershell"), or one /bin/sh command on a Linux Agent (action
// "root" through the root broker, or "shell" as the Agent account: the fast
// path of the host execution channel, see hostexec). It is an administrator
// mutation, recorded in the audit log; administrators already hold a root or
// PowerShell terminal on the host.

const maxExecScript = 256 << 10

func validateExecRequest(request protocol.OperationRequest) error {
	if action := strings.ToLower(strings.TrimSpace(request.Action)); action != "powershell" && action != "shell" && action != "root" {
		return ErrInvalidRequest
	}
	if strings.TrimSpace(request.Command) == "" || len(request.Command) > maxExecScript || strings.ContainsRune(request.Command, 0) {
		return ErrInvalidRequest
	}
	if request.Name != "" || request.Secret != "" || request.TimeoutSeconds < 0 || request.TimeoutSeconds > 600 {
		return ErrInvalidRequest
	}
	return nil
}

// ExecResult is the outcome of one PowerShell script.
type ExecResult struct {
	Output   string
	ExitCode int
}

// PowerShell runs script on a Windows Agent host.
func (s *Service) PowerShell(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (ExecResult, error) {
	seconds := int(timeout / time.Second)
	if seconds <= 0 {
		seconds = 60
	}
	seconds = min(seconds, 600)
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(seconds+15)*time.Second)
	defer cancel()
	result, err := s.Run(runCtx, user, hostID, protocol.OperationRequest{Area: "exec", Action: "powershell", Command: script, TimeoutSeconds: seconds, Confirm: true})
	return ExecResult{Output: result.Output, ExitCode: result.ExitCode}, err
}
