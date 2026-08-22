package agentclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
)

var errOperationInvalid = errors.New("operation is not allowed")

const protocolPurposeInventory desktopPurpose = "inventory"
const protocolPurposeDocker desktopPurpose = "docker"

func (o *Operations) inventory(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var command protocol.InventoryCommand
	if err := json.Unmarshal(frame.Payload, &command); err != nil || strings.ToLower(strings.TrimSpace(command.Action)) != "collect" {
		_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(protocol.InventoryResponse{Error: "inventory request is invalid"})})
		return
	}
	items, err := CollectInventory()
	response := protocol.InventoryResponse{Success: err == nil, Inventory: items}
	if err != nil {
		response.Error = "inventory collection failed"
	}
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(response)})
}

func (o *Operations) docker(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var request protocol.DockerRequest
	if err := json.Unmarshal(frame.Payload, &request); err != nil || dockerservice.ValidateRequest(request) != nil {
		_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(protocol.DockerResponse{Error: "docker request is invalid"})})
		return
	}
	response := runDockerRequest(request)
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(response)})
}

func (o *Operations) operationOpen(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	if frame.SessionID == "" || frame.Purpose != string(protocolPurposeOperations) {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: errOperationInvalid.Error()})
		return
	}
	_ = send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID, Purpose: frame.Purpose})
}

func (o *Operations) operation(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var request protocol.OperationRequest
	if err := jsonUnmarshal(frame.Payload, &request); err != nil {
		operationError(frame, send, "operation request is invalid")
		return
	}
	command, args, err := operationCommand(request)
	if err != nil {
		operationError(frame, send, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, args...)
	var output limitedOperationBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	response := protocol.OperationResponse{Success: err == nil, Area: request.Area, Action: request.Action, Output: output.String()}
	if err != nil {
		if ctx.Err() != nil {
			response.Error = "operation timed out"
		} else {
			response.Error = "operation failed"
		}
	}
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(response)})
}

func operationError(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error, message string) {
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(protocol.OperationResponse{Area: "", Action: "", Error: message})})
}

func fixedOperationCommand(request protocol.OperationRequest) (string, []string, error) {
	if err := validateOperationRequest(request); err != nil {
		return "", nil, err
	}
	area, action := strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action))
	if runtime.GOOS == "windows" {
		return fixedWindowsOperation(area, action, request)
	}
	return fixedUnixOperation(area, action, request)
}

func validateOperationRequest(request protocol.OperationRequest) error {
	area, action := strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action))
	if area == "" || action == "" {
		return errOperationInvalid
	}
	if request.Name != "" && !safeOperationName(request.Name) {
		return errOperationInvalid
	}
	if request.PID < 0 {
		return errOperationInvalid
	}
	mutating := (area == "services" && (action == "start" || action == "stop" || action == "restart" || action == "reload")) || (area == "processes" && action == "terminate")
	if mutating && !request.Confirm {
		return errors.New("operation confirmation is required")
	}
	if area == "processes" && action == "terminate" && request.PID < 1 {
		return errOperationInvalid
	}
	return nil
}

func operationCommand(request protocol.OperationRequest) (string, []string, error) {
	if err := validateOperationRequest(request); err != nil {
		return "", nil, err
	}
	if runtime.GOOS != "linux" {
		return fixedOperationCommand(request)
	}
	return "sudo", []string{"-n", softwareHelperBinary, "operation-helper", strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action)), strings.TrimSpace(request.Name), strconv.Itoa(request.PID), strconv.FormatBool(request.Confirm)}, nil
}

// ValidateOperationHelperArgs validates the closed argument vocabulary used by
// the Linux root-only operation helper.
func ValidateOperationHelperArgs(args []string) (protocol.OperationRequest, error) {
	if len(args) != 5 {
		return protocol.OperationRequest{}, errOperationInvalid
	}
	pid, err := strconv.Atoi(args[3])
	if err != nil {
		return protocol.OperationRequest{}, errOperationInvalid
	}
	confirmed, err := strconv.ParseBool(args[4])
	if err != nil {
		return protocol.OperationRequest{}, errOperationInvalid
	}
	request := protocol.OperationRequest{Area: args[0], Action: args[1], Name: args[2], PID: pid, Confirm: confirmed}
	if err := validateOperationRequest(request); err != nil {
		return protocol.OperationRequest{}, err
	}
	if _, _, err := fixedUnixOperation(strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action)), request); err != nil {
		return protocol.OperationRequest{}, err
	}
	return request, nil
}

// OperationHelperCommand returns only the fixed Unix command run by the
// privileged helper. It never accepts a shell command or executable path.
func OperationHelperCommand(args []string) (string, []string, error) {
	request, err := ValidateOperationHelperArgs(args)
	if err != nil {
		return "", nil, err
	}
	return fixedUnixOperation(strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action)), request)
}

// OperationHelperSudoers returns the single bounded sudoers rule for the
// closed operation helper. The helper performs the final area/action/name/PID
// validation before executing any fixed command.
func OperationHelperSudoers() string {
	return "server-panel-v4-agent ALL=(root) NOPASSWD: " + softwareHelperBinary + " operation-helper *\n"
}

func fixedUnixOperation(area, action string, request protocol.OperationRequest) (string, []string, error) {
	name := shellQuote(request.Name)
	pid := strconv.Itoa(request.PID)
	var command string
	switch area {
	case "overview":
		if action != "get" {
			return "", nil, errOperationInvalid
		}
		command = "uname -a; uptime; nproc; free -b; df -P; ss -s"
	case "services":
		switch action {
		case "list":
			command = "systemctl list-units --type=service --all --no-legend --no-pager"
		case "status":
			command = "systemctl status --no-pager --full " + name
		case "start", "stop", "restart", "reload":
			command = "systemctl " + action + " " + name
		case "logs":
			command = "journalctl -u " + name + " -n 100 --no-pager"
		default:
			return "", nil, errOperationInvalid
		}
	case "processes":
		switch action {
		case "list":
			command = "ps -eo pid,user,comm,%cpu,%mem --sort=-%cpu | head -50"
		case "terminate":
			if request.PID < 1 {
				return "", nil, errOperationInvalid
			}
			command = "kill -TERM -- " + pid
		default:
			return "", nil, errOperationInvalid
		}
	case "ports":
		switch action {
		case "list":
			command = "ss -tulpen"
		case "connections":
			command = "ss -tunap"
		default:
			return "", nil, errOperationInvalid
		}
	default:
		return "", nil, errOperationInvalid
	}
	return "/bin/sh", []string{"-c", command}, nil
}

func fixedWindowsOperation(area, action string, request protocol.OperationRequest) (string, []string, error) {
	name := powershellQuote(request.Name)
	pid := strconv.Itoa(request.PID)
	var command string
	switch area {
	case "overview":
		if action != "get" {
			return "", nil, errOperationInvalid
		}
		command = "Get-CimInstance Win32_OperatingSystem | Select Caption,LastBootUpTime,TotalVisibleMemorySize,FreePhysicalMemory | Format-List; Get-NetTCPConnection -ErrorAction SilentlyContinue | Measure-Object"
	case "services":
		switch action {
		case "list":
			command = "Get-Service | Select Name,Status,DisplayName | Format-Table -AutoSize"
		case "status":
			command = "Get-Service -Name " + name + " | Format-List Name,Status,DisplayName"
		case "start", "stop", "restart", "reload":
			serviceAction := action
			// Windows has no separate service reload primitive; map the
			// capability to the fixed restart operation.
			if serviceAction == "reload" {
				serviceAction = "restart"
			}
			command = serviceAction + "-Service -Name " + name
		case "logs":
			command = "Get-WinEvent -LogName System -MaxEvents 100 | Format-List TimeCreated,Id,ProviderName,Message"
		default:
			return "", nil, errOperationInvalid
		}
	case "processes":
		switch action {
		case "list":
			command = "Get-Process | Sort CPU -Descending | Select -First 50 Id,ProcessName,CPU,WorkingSet64 | Format-Table -AutoSize"
		case "terminate":
			if request.PID < 1 {
				return "", nil, errOperationInvalid
			}
			command = "Stop-Process -Id " + pid
		default:
			return "", nil, errOperationInvalid
		}
	case "ports":
		switch action {
		case "list", "connections":
			command = "Get-NetTCPConnection -ErrorAction SilentlyContinue | Select LocalAddress,LocalPort,RemoteAddress,RemotePort,State,OwningProcess | Format-Table -AutoSize"
		default:
			return "", nil, errOperationInvalid
		}
	default:
		return "", nil, errOperationInvalid
	}
	return powershellExecutable(), []string{"-NoProfile", "-NonInteractive", "-Command", command}, nil
}

func safeOperationName(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char == '-' || char == '_' || char == '.' || char == '@' || char == ':' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func shellQuote(value string) string      { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
func powershellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

type limitedOperationBuffer struct{ bytes.Buffer }

func (b *limitedOperationBuffer) Write(value []byte) (int, error) {
	if b.Len() >= 2<<20 {
		return len(value), nil
	}
	remaining := (2 << 20) - b.Len()
	if len(value) > remaining {
		value = value[:remaining]
	}
	return b.Buffer.Write(value)
}

func jsonUnmarshal(raw []byte, destination any) error {
	return json.Unmarshal(raw, destination)
}

func mustOperationJSON(value any) []byte {
	raw, _ := json.Marshal(value)
	return raw
}
