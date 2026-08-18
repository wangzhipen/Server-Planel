// Package operations exposes the closed Host Operations vocabulary through
// either an authorized Direct SSH connection or an authenticated Agent tunnel.
package operations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

var (
	ErrInvalidRequest = errors.New("operation request is invalid")
	ErrConfirmation   = errors.New("operation confirmation is required")
	ErrUnavailable    = errors.New("host operation is unavailable")
)

type Service struct {
	Hosts    *hosts.AccessResolver
	Direct   *remote.DirectResolver
	SSH      *remote.SSHClient
	HostKey  ssh.HostKeyCallback
	Sessions *agentsession.Manager
	Tunnel   *agenttunnel.Manager
}

type Result struct {
	Area, Action string
	Output       string
	Source       string
}

func (s *Service) Run(ctx context.Context, user hosts.User, hostID string, request protocol.OperationRequest) (Result, error) {
	if s == nil || s.Hosts == nil {
		return Result{}, ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Result{}, hosts.ErrDenied
	}
	if err := validate(request); err != nil {
		return Result{}, err
	}
	if host.ConnectionMode == "agent" {
		return s.runAgent(ctx, user, host, request)
	}
	return s.runDirect(ctx, user, host, request)
}

func validate(request protocol.OperationRequest) error {
	area, action := strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action))
	if area == "" || action == "" {
		return ErrInvalidRequest
	}
	if request.Name != "" && !safeName(request.Name) {
		return ErrInvalidRequest
	}
	if request.PID < 0 {
		return ErrInvalidRequest
	}
	mutating := area == "services" && (action == "start" || action == "stop" || action == "restart" || action == "reload") || area == "processes" && action == "terminate"
	if mutating && !request.Confirm {
		return ErrConfirmation
	}
	if area == "processes" && action == "terminate" && request.PID < 1 {
		return ErrInvalidRequest
	}
	return nil
}

func (s *Service) runDirect(ctx context.Context, user hosts.User, host hosts.Host, request protocol.OperationRequest) (Result, error) {
	if s.Direct == nil || s.SSH == nil || s.HostKey == nil {
		return Result{}, ErrUnavailable
	}
	connection, err := s.Direct.Resolve(ctx, user, host.ID)
	if err != nil {
		return Result{}, err
	}
	client, err := s.SSH.Connect(ctx, connection, s.HostKey)
	if err != nil {
		return Result{}, err
	}
	defer client.Close()
	command, err := commandFor(host.OS, request)
	if err != nil {
		return Result{}, err
	}
	output, err := client.Run(ctx, command)
	result := Result{Area: request.Area, Action: request.Action, Output: output, Source: "direct"}
	if err != nil {
		return result, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return result, nil
}

func (s *Service) runAgent(ctx context.Context, user hosts.User, host hosts.Host, request protocol.OperationRequest) (Result, error) {
	if s.Sessions == nil || s.Tunnel == nil {
		return Result{}, ErrUnavailable
	}
	session, err := s.Sessions.Open(ctx, user, host.ID, agentsession.Operations)
	if err != nil {
		return Result{}, err
	}
	defer s.Sessions.Close(session.ID)
	channel, err := s.Tunnel.Open(session)
	if err != nil {
		return Result{}, err
	}
	defer s.Tunnel.Close(session.ID)
	payload, _ := json.Marshal(request)
	if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(agentsession.Operations), Payload: payload}); err != nil {
		return Result{}, err
	}
	for {
		frame, receiveErr := channel.Receive(ctx)
		if receiveErr != nil {
			return Result{}, receiveErr
		}
		if frame.Type == "error" {
			return Result{}, errors.New(frame.Error)
		}
		if frame.Type != "data" {
			continue
		}
		var response protocol.OperationResponse
		if err := json.Unmarshal(frame.Payload, &response); err != nil {
			return Result{}, ErrUnavailable
		}
		if !response.Success {
			if response.Error == "" {
				return Result{}, ErrUnavailable
			}
			return Result{Area: response.Area, Action: response.Action, Output: response.Output, Source: "agent"}, errors.New(response.Error)
		}
		return Result{Area: response.Area, Action: response.Action, Output: response.Output, Source: "agent"}, nil
	}
}

func safeName(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char == '-' || char == '_' || char == '.' || char == '@' || char == ':' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func commandFor(osName string, request protocol.OperationRequest) (string, error) {
	if err := validate(request); err != nil {
		return "", err
	}
	if strings.Contains(strings.ToLower(osName), "windows") {
		return windowsCommand(request)
	}
	return unixCommand(request)
}

func unixCommand(request protocol.OperationRequest) (string, error) {
	name, pid := shellQuote(request.Name), fmt.Sprintf("%d", request.PID)
	var command string
	switch request.Area {
	case "overview":
		if request.Action != "get" {
			return "", ErrInvalidRequest
		}
		command = "uname -a; uptime; nproc; free -b; df -P; ss -s"
	case "services":
		switch request.Action {
		case "list":
			command = "systemctl list-units --type=service --all --no-legend --no-pager"
		case "status":
			command = "systemctl status --no-pager --full " + name
		case "start", "stop", "restart", "reload":
			command = "systemctl " + request.Action + " " + name
		case "logs":
			command = "journalctl -u " + name + " -n 100 --no-pager"
		default:
			return "", ErrInvalidRequest
		}
	case "processes":
		switch request.Action {
		case "list":
			command = "ps -eo pid,user,comm,%cpu,%mem --sort=-%cpu | head -50"
		case "terminate":
			command = "kill -TERM -- " + pid
		default:
			return "", ErrInvalidRequest
		}
	case "ports":
		switch request.Action {
		case "list":
			command = "ss -tulpen"
		case "connections":
			command = "ss -tunap"
		default:
			return "", ErrInvalidRequest
		}
	default:
		return "", ErrInvalidRequest
	}
	return command, nil
}

func windowsCommand(request protocol.OperationRequest) (string, error) {
	name, pid := powershellQuote(request.Name), fmt.Sprintf("%d", request.PID)
	var command string
	switch request.Area {
	case "overview":
		if request.Action != "get" {
			return "", ErrInvalidRequest
		}
		command = "Get-CimInstance Win32_OperatingSystem | Select Caption,LastBootUpTime,TotalVisibleMemorySize,FreePhysicalMemory | Format-List; Get-NetTCPConnection -ErrorAction SilentlyContinue | Measure-Object"
	case "services":
		switch request.Action {
		case "list":
			command = "Get-Service | Select Name,Status,DisplayName | Format-Table -AutoSize"
		case "status":
			command = "Get-Service -Name " + name + " | Format-List Name,Status,DisplayName"
		case "start", "stop", "restart", "reload":
			serviceAction := request.Action
			// Windows has no separate service reload primitive; map the
			// capability to the fixed restart operation.
			if serviceAction == "reload" {
				serviceAction = "restart"
			}
			command = serviceAction + "-Service -Name " + name
		case "logs":
			command = "Get-WinEvent -LogName System -MaxEvents 100 | Format-List TimeCreated,Id,ProviderName,Message"
		default:
			return "", ErrInvalidRequest
		}
	case "processes":
		switch request.Action {
		case "list":
			command = "Get-Process | Sort CPU -Descending | Select -First 50 Id,ProcessName,CPU,WorkingSet64 | Format-Table -AutoSize"
		case "terminate":
			command = "Stop-Process -Id " + pid
		default:
			return "", ErrInvalidRequest
		}
	case "ports":
		if request.Action != "list" && request.Action != "connections" {
			return "", ErrInvalidRequest
		}
		command = "Get-NetTCPConnection -ErrorAction SilentlyContinue | Select LocalAddress,LocalPort,RemoteAddress,RemotePort,State,OwningProcess | Format-Table -AutoSize"
	default:
		return "", ErrInvalidRequest
	}
	return command, nil
}

func shellQuote(value string) string      { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
func powershellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
