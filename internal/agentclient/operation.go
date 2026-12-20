package agentclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/softwarebroker"
)

var errOperationInvalid = errors.New("operation is not allowed")

const protocolPurposeInventory desktopPurpose = "inventory"
const protocolPurposeDocker desktopPurpose = "docker"
const protocolPurposeDatabase desktopPurpose = "database"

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
	o.mu.Lock()
	session := o.dockerSessions[frame.SessionID]
	o.mu.Unlock()
	if session == nil {
		_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(protocol.DockerResponse{Error: "docker session is unavailable"})})
		return
	}
	var request protocol.DockerRequest
	if err := json.Unmarshal(frame.Payload, &request); err != nil || validateAgentDockerRequest(request) != nil {
		_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(protocol.DockerResponse{Error: "docker request is invalid"})})
		return
	}
	response := runDockerRequest(session.ctx, request)
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(response)})
	o.mu.Lock()
	if current := o.dockerSessions[frame.SessionID]; current == session {
		delete(o.dockerSessions, frame.SessionID)
	}
	o.mu.Unlock()
	session.cancel()
}

func (o *Operations) database(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	o.mu.Lock()
	session := o.databaseSessions[frame.SessionID]
	o.mu.Unlock()
	if session == nil {
		_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(protocol.DatabaseResponse{Error: "database session is unavailable"})})
		return
	}
	var request protocol.DatabaseRequest
	if err := json.Unmarshal(frame.Payload, &request); err != nil || validateAgentDatabaseRequest(request) != nil {
		_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(protocol.DatabaseResponse{Error: "database request is invalid"})})
		return
	}
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(runDatabaseRequest(session.ctx, request))})
	o.mu.Lock()
	if current := o.databaseSessions[frame.SessionID]; current == session {
		delete(o.databaseSessions, frame.SessionID)
	}
	o.mu.Unlock()
	session.cancel()
}

func (o *Operations) operationOpen(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	if frame.SessionID == "" || frame.Purpose != string(protocolPurposeOperations) {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: errOperationInvalid.Error()})
		return
	}
	o.startOperationSession(parent, frame.SessionID)
	_ = send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID, Purpose: frame.Purpose})
}

func (o *Operations) operation(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var request protocol.OperationRequest
	if err := jsonUnmarshal(frame.Payload, &request); err != nil {
		operationError(frame, send, "operation request is invalid")
		return
	}
	if area := strings.ToLower(strings.TrimSpace(request.Area)); runtime.GOOS == "windows" && (area == "cron" || area == "website" || area == "database") {
		if err := validateOperationRequest(request); err != nil {
			operationError(frame, send, err.Error())
			return
		}
		var output string
		var err error
		switch area {
		case "cron":
			output, err = windowsCronOperation(request)
		case "website":
			output, err = windowsWebsiteOperation(request)
		default:
			output, err = windowsDatabaseOperation(request)
		}
		response := protocol.OperationResponse{Success: err == nil, Area: request.Area, Action: request.Action, Output: output}
		if err != nil {
			response.Error = err.Error()
		}
		_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(response)})
		return
	}
	if strings.EqualFold(strings.TrimSpace(request.Area), "agent") {
		if runtime.GOOS != "windows" || validateOperationRequest(request) != nil {
			operationError(frame, send, errOperationInvalid.Error())
			return
		}
		response := protocol.OperationResponse{Success: true, Area: request.Area, Action: request.Action, Output: "__STARTED__"}
		if err := startAgentUpgradeWorker(request); err != nil {
			response = protocol.OperationResponse{Area: request.Area, Action: request.Action, Error: err.Error()}
		}
		_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(response)})
		return
	}
	if strings.EqualFold(strings.TrimSpace(request.Area), "exec") {
		// PowerShell scripts on Windows; one /bin/sh command elsewhere.
		action := strings.ToLower(strings.TrimSpace(request.Action))
		shell := action == "shell" || action == "root"
		if (runtime.GOOS == "windows") == shell || validateOperationRequest(request) != nil {
			operationError(frame, send, errOperationInvalid.Error())
			return
		}
		ctx := o.operationContext(frame.SessionID)
		var response protocol.OperationResponse
		switch action {
		case "root":
			var tooOld bool
			response, tooOld = runRootExec(ctx, request)
			if tooOld {
				// An old broker: the panel uses the root terminal instead.
				operationError(frame, send, errOperationInvalid.Error())
				return
			}
		case "shell":
			output, code, execErr := runShellCommand(ctx, request.Command, request.TimeoutSeconds)
			response = protocol.OperationResponse{Success: execErr == nil, Output: output, ExitCode: code, Identity: "agent"}
			if execErr != nil {
				response.Error = execErr.Error()
			}
		default:
			output, code, execErr := runPowerShellScript(ctx, request.Command, request.TimeoutSeconds)
			response = protocol.OperationResponse{Success: execErr == nil, Output: output, ExitCode: code}
			if execErr != nil {
				response.Error = execErr.Error()
			}
		}
		response.Area, response.Action = request.Area, request.Action
		_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: fitExecResponse(response)})
		return
	}
	command, args, err := operationCommand(request)
	if err != nil {
		operationError(frame, send, err.Error())
		return
	}
	// The V8 Agent unit sets NoNewPrivileges, so sudo cannot elevate. Root
	// operations go to the restricted root broker, which re-validates the
	// same closed vocabulary; the sudo helper remains for older installs.
	if runtime.GOOS == "linux" && !unprivilegedReadOperation(request) {
		brokerCtx, brokerCancel := context.WithTimeout(o.operationContext(frame.SessionID), 100*time.Second)
		response, handled := softwarebroker.RequestOperation(brokerCtx, softwarebroker.SocketPath, request)
		brokerCancel()
		if handled {
			response.Area, response.Action = request.Area, request.Action
			_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: frame.Purpose, Payload: mustOperationJSON(response)})
			return
		}
		// The sudo helper's argument list has no version or job id, so a
		// market job can only start through the root broker.
		if strings.EqualFold(strings.TrimSpace(request.Area), "market") {
			operationError(frame, send, "this Agent has no root broker for software jobs; reinstall the Agent with the command from the Agent access guide")
			return
		}
	}
	ctx, cancel := context.WithTimeout(o.operationContext(frame.SessionID), 20*time.Second)
	defer cancel()
	var stdin string
	if command == "/bin/sh" && len(args) == 2 && args[0] == "-c" {
		args, stdin = hostoperations.ShellInvocation(args[1])
	}
	cmd := exec.CommandContext(ctx, command, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	// A child that keeps the output pipe open must not hold the operation
	// past its deadline.
	cmd.WaitDelay = 5 * time.Second
	if request.Secret != "" {
		// Passwords reach the command through its environment only.
		cmd.Env = append(os.Environ(), "SP_SECRET="+request.Secret)
	}
	var output limitedOperationBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	response := protocol.OperationResponse{Success: err == nil, Area: request.Area, Action: request.Action, Output: output.String()}
	response.Processes, response.Ports = hostoperations.StructuredOperation(request.Area, request.Action, output.String())
	if err != nil {
		if ctx.Err() != nil {
			response.Error = "operation timed out"
		} else {
			response.Error = "operation failed: " + err.Error()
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
	if err := hostoperations.ValidateRequest(request); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "confirmation") {
			return errors.New("operation confirmation is required")
		}
		return errOperationInvalid
	}
	return nil
}

func unprivilegedReadOperation(request protocol.OperationRequest) bool {
	area := strings.ToLower(strings.TrimSpace(request.Area))
	action := strings.ToLower(strings.TrimSpace(request.Action))
	switch area {
	case "overview":
		return action == "get"
	case "services":
		return action == "list" || action == "status"
	case "processes":
		return action == "list"
	case "ports":
		// Socket listings go through the root broker: only root sees which
		// process owns each port. Without a broker they still run here.
		return false
	case "market":
		return hostoperations.IsMarketRead(action)
	case "network":
		switch action {
		case "status", "interfaces", "routes", "dns":
			return true
		case "ports", "connections":
			return false
		}
		return hostoperations.IsNetworkTool(action) && action != "ping" && action != "traceroute"
	}
	return false
}

func operationCommand(request protocol.OperationRequest) (string, []string, error) {
	if err := validateOperationRequest(request); err != nil {
		return "", nil, err
	}
	if runtime.GOOS != "linux" {
		return fixedOperationCommand(request)
	}
	// These closed, read-only host queries need no elevated privileges. Running
	// them as the Agent account keeps them compatible with the service unit's
	// NoNewPrivileges hardening; mutations stay behind the bounded root helper.
	if unprivilegedReadOperation(request) {
		return fixedUnixOperation(strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action)), request)
	}
	args := []string{"-n", helperBinaryPath(), "operation-helper", strings.ToLower(strings.TrimSpace(request.Area)), strings.ToLower(strings.TrimSpace(request.Action)), strings.TrimSpace(request.Name), strconv.Itoa(request.PID), strconv.FormatBool(request.Confirm)}
	if request.Domain != "" || request.Root != "" || request.Proxy != "" {
		args = append(args, request.Schedule, request.Command, request.Scope, request.User, request.Domain, request.Root, request.Proxy)
		if request.Port != 0 {
			args = append(args, strconv.Itoa(request.Port))
		}
	} else if request.Schedule != "" || request.Command != "" || request.Scope != "" || request.User != "" {
		args = append(args, request.Schedule, request.Command, request.Scope, request.User)
	}
	return "sudo", args, nil
}

// ValidateOperationHelperArgs validates the closed argument vocabulary used by
// the Linux root-only operation helper.
func ValidateOperationHelperArgs(args []string) (protocol.OperationRequest, error) {
	if len(args) != 5 && len(args) != 9 && len(args) != 12 && len(args) != 13 {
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
	if len(args) == 9 {
		request.Schedule, request.Command, request.Scope, request.User = args[5], args[6], args[7], args[8]
	}
	if len(args) == 12 || len(args) == 13 {
		request.Schedule, request.Command, request.Scope, request.User = args[5], args[6], args[7], args[8]
		request.Domain, request.Root, request.Proxy = args[9], args[10], args[11]
	}
	if len(args) == 13 {
		port, err := strconv.Atoi(args[12])
		if err != nil {
			return protocol.OperationRequest{}, errOperationInvalid
		}
		request.Port = port
	}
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
	return "server-panel-agent ALL=(root) NOPASSWD: " + softwareHelperBinary + " operation-helper *\n"
}

func fixedUnixOperation(area, action string, request protocol.OperationRequest) (string, []string, error) {
	_ = area
	_ = action
	command, err := hostoperations.CommandFor("linux", request)
	if err != nil {
		return "", nil, errOperationInvalid
	}
	return "/bin/sh", []string{"-c", command}, nil
}

func fixedWindowsOperation(area, action string, request protocol.OperationRequest) (string, []string, error) {
	name := powershellQuote(request.Name)
	pid := strconv.Itoa(request.PID)
	var command string
	switch area {
	case "network":
		script, err := hostoperations.WindowsNetworkCommand(request)
		if err != nil {
			return "", nil, errOperationInvalid
		}
		command = script
	case "firewall":
		script, err := hostoperations.WindowsFirewallCommand(request)
		if err != nil {
			return "", nil, errOperationInvalid
		}
		command = script
	case "desktop":
		script, err := hostoperations.WindowsDesktopScript(request)
		if err != nil {
			return "", nil, errOperationInvalid
		}
		command = script
	case "overview":
		if action != "get" {
			return "", nil, errOperationInvalid
		}
		command = "Get-CimInstance Win32_OperatingSystem | Select Caption,LastBootUpTime,TotalVisibleMemorySize,FreePhysicalMemory | Format-List; Get-NetTCPConnection -ErrorAction SilentlyContinue | Measure-Object"
	case "services":
		switch action {
		case "list":
			command = hostoperations.WindowsServicesListCommand()
		case "status":
			command = "Get-Service -Name " + name + " | Format-List Name,Status,StartType,DisplayName"
		case "start", "stop", "restart", "reload", "enable", "disable", "manual", "delayed":
			command = hostoperations.WindowsServiceActionCommand(action, name)
		case "logs":
			command = hostoperations.WindowsServiceLogsCommand(name)
		default:
			return "", nil, errOperationInvalid
		}
	case "processes":
		switch action {
		case "list":
			command = hostoperations.WindowsProcessCommand()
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
			command = hostoperations.WindowsPortCommand()
		default:
			return "", nil, errOperationInvalid
		}
	default:
		return "", nil, errOperationInvalid
	}
	// Without this PowerShell prints in the console code page (GBK on a
	// Chinese system) and names arrive garbled.
	command = "[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false); " + command
	return powershellExecutable(), []string{"-NoProfile", "-NonInteractive", "-Command", command}, nil
}

// runPowerShellScript runs a panel-built script from a temporary UTF-8 file
// (no command-line length limit, no code-page damage) and returns its
// output and exit code. A non-zero exit code is a result, not an error.
func runPowerShellScript(parent context.Context, script string, timeoutSeconds int) (string, int, error) {
	if timeoutSeconds <= 0 {
		timeoutSeconds = 60
	}
	dir := filepath.Join(os.Getenv("ProgramData"), "ServerPanel", "Agent", "exec")
	var tempDir string
	if err := os.MkdirAll(dir, 0o700); err != nil {
		// Fall back to an isolated per-invocation directory rather than the
		// shared temp root so scripts never collide or get tampered with.
		tempDir, err = os.MkdirTemp("", "server-panel-exec-*")
		if err != nil {
			return "", -1, errors.New("create agent exec directory: " + err.Error())
		}
		defer os.RemoveAll(tempDir)
		dir = tempDir
	}
	file, err := os.CreateTemp(dir, "exec-*.ps1")
	if err != nil {
		return "", -1, err
	}
	path := file.Name()
	defer os.Remove(path)
	// A UTF-8 BOM makes Windows PowerShell 5.1 read the file as UTF-8.
	body := string(rune(0xFEFF)) + "[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)\n$ProgressPreference='SilentlyContinue'\n" + script + "\n"
	if _, err = file.WriteString(body); err != nil {
		file.Close()
		return "", -1, err
	}
	file.Close()
	ctx, cancel := context.WithTimeout(parent, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, powershellExecutable(), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", path)
	cmd.WaitDelay = 5 * time.Second
	var output limitedOperationBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	if ctx.Err() != nil {
		return output.String(), -1, errors.New("script timed out")
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return output.String(), exitErr.ExitCode(), nil
	}
	if err != nil {
		return output.String(), -1, err
	}
	return output.String(), 0, nil
}

var shellQuote = shellquote.Quote
var powershellQuote = shellquote.PowerShell

type limitedOperationBuffer struct{ bytes.Buffer }

func (b *limitedOperationBuffer) Write(value []byte) (int, error) {
	const maxBytes = 768 << 10
	if b.Len() >= maxBytes {
		return len(value), nil
	}
	remaining := maxBytes - b.Len()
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
