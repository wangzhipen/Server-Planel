package hostexec

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Linux Agents run a command as one "exec/root" operation: a single request
// and reply through the root broker, with no terminal to start, no prompt to
// wait for and no echo to strip. Agents and brokers older than the operation
// refuse it; those hosts use the interactive shell, which is the same root
// broker's terminal, and are not asked again for a while.

const fastRetry = 10 * time.Minute

var errNoFast = errors.New("agent has no exec operation")

// operationRefused is how an Agent answers an operation it does not know.
const operationRefused = "operation is not allowed"

var noFast = struct {
	sync.Mutex
	until map[string]time.Time
}{until: map[string]time.Time{}}

func fastAllowed(hostID string) bool {
	noFast.Lock()
	defer noFast.Unlock()
	until, ok := noFast.until[hostID]
	if ok && time.Now().After(until) {
		delete(noFast.until, hostID)
		return true
	}
	return !ok
}

func markNoFast(hostID string) {
	noFast.Lock()
	noFast.until[hostID] = time.Now().Add(fastRetry)
	noFast.Unlock()
}

// runAgentFast returns errNoFast when the Agent does not know the operation;
// the caller then uses the interactive shell.
func (e *Executor) runAgentFast(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (Result, error) {
	return e.runAgentFastWithEnv(ctx, user, hostID, command, nil, timeout)
}

func (e *Executor) runAgentFastWithEnv(ctx context.Context, user hosts.User, hostID, command string, env map[string]string, timeout time.Duration) (Result, error) {
	result := Result{Transport: "agent-exec", ExitCode: -1}
	session, err := e.Sessions.Open(ctx, user, hostID, agentsession.Operations)
	if err != nil {
		return result, err
	}
	defer e.Sessions.Close(session.ID)
	seconds := max(1, int((timeout+time.Second-1)/time.Second))
	// The Agent enforces the deadline and reports it; the extra time here
	// only covers a lost reply.
	runCtx, cancel := context.WithTimeout(ctx, timeout+15*time.Second)
	defer cancel()
	channel, err := e.Tunnel.OpenContext(runCtx, session)
	if err != nil {
		return result, err
	}
	defer e.Tunnel.Close(session.ID)
	payload, _ := json.Marshal(protocol.OperationRequest{Area: "exec", Action: "root", Command: command, Env: env, TimeoutSeconds: seconds, Confirm: true})
	if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(agentsession.Operations), Payload: payload}); err != nil {
		return result, err
	}
	for {
		frame, receiveErr := channel.Receive(runCtx)
		if receiveErr != nil {
			if runCtx.Err() != nil && ctx.Err() == nil {
				result.TimedOut = true
				return result, nil
			}
			return result, receiveErr
		}
		if frame.Type == "error" {
			return result, errors.New(frame.Error)
		}
		if frame.Type != "data" {
			continue
		}
		var response protocol.OperationResponse
		if err := json.Unmarshal(frame.Payload, &response); err != nil {
			return result, ErrUnavailable
		}
		if !response.Success && response.Area == "" && response.Error == operationRefused {
			return result, errNoFast
		}
		output := strings.TrimRight(response.Output, "\r\n")
		if len(output) > maxOutputBytes {
			output, result.Truncated = cutUTF8(output, maxOutputBytes), true
		}
		result.Output, result.ExitCode, result.Identity = output, response.ExitCode, response.Identity
		if !response.Success {
			if strings.Contains(response.Error, "timed out") {
				result.TimedOut, result.ExitCode = true, -1
				return result, nil
			}
			return result, errors.New(response.Error)
		}
		return result, nil
	}
}
