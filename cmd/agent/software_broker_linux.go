//go:build linux

package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentclient"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/softwarebroker"
)

// softwareBrokerExecutor runs privileged work for the Agent. agentUID owns
// what the broker creates in shared sticky directories such as /tmp, where the
// Agent could otherwise never remove it again.
type softwareBrokerExecutor struct{ agentUID int }

func (softwareBrokerExecutor) Validate(request protocol.SoftwareRequest) error {
	if request.Operation != "preflight" && request.Operation != "install" && request.Operation != "upgrade" && request.Operation != "uninstall" {
		return errors.New("software operation is not allowed")
	}
	if request.TargetDir != "" && request.TargetDir != "/opt/server-panel/software" {
		return errors.New("software target is not allowed")
	}
	_, _, err := agentclient.SoftwareHelperCommand([]string{request.Operation, request.Software, request.Version})
	return err
}

func (softwareBrokerExecutor) Execute(ctx context.Context, request protocol.SoftwareRequest) protocol.SoftwareResponse {
	response := protocol.SoftwareResponse{Operation: request.Operation, Software: request.Software}
	command, args, err := agentclient.SoftwareHelperCommand([]string{request.Operation, request.Software, request.Version})
	if err != nil {
		response.Error = "software request is not allowed"
		return response
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C", "DEBIAN_FRONTEND=noninteractive"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	output := &brokerOutput{}
	cmd.Stdout, cmd.Stderr = output, output
	err = cmd.Run()
	response.Output = output.value.String()
	response.Success = err == nil && !output.overflow
	if err != nil || output.overflow {
		response.Error = "software helper execution failed"
		if ctx.Err() != nil {
			response.Error = "software helper execution cancelled or timed out"
		}
		if output.overflow {
			response.Error = "software helper output exceeded its limit"
		}
	}
	return response
}

type brokerOutput struct {
	value    strings.Builder
	overflow bool
}

func (b *brokerOutput) Write(p []byte) (int, error) {
	n := len(p)
	remaining := softwarebroker.MaxOutputBytes - b.value.Len()
	if len(p) > remaining {
		b.overflow = true
		p = p[:remaining]
	}
	_, _ = b.value.Write(p)
	return n, nil
}

func runSoftwareBroker(args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("software broker must run as root")
	}
	flags := flag.NewFlagSet("software-broker", flag.ContinueOnError)
	agentUser := flags.String("agent-user", "server-panel-v8-agent", "dedicated non-root V8 Agent account")
	allowedRootsFlag := flags.String("allowed-roots", os.Getenv("PANEL_SOFTWARE_BROKER_ALLOWED_ROOTS"), "comma-separated broker-enforced file roots (empty preserves host-wide managed reach)")
	allowExecDefault := !strings.EqualFold(strings.TrimSpace(os.Getenv("PANEL_SOFTWARE_BROKER_ALLOW_EXEC")), "false")
	allowRootExec := flags.Bool("allow-root-exec", allowExecDefault, "allow /v1/exec root command execution")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected software broker argument")
	}
	account, err := user.Lookup(*agentUser)
	if err != nil {
		return errors.New("software broker Agent account is unavailable")
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil || uid == 0 {
		return errors.New("software broker requires a non-root Agent account")
	}
	var allowedRoots []string
	for _, entry := range strings.Split(*allowedRootsFlag, ",") {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			allowedRoots = append(allowedRoots, trimmed)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return softwarebroker.ListenAndServeWithConfig(ctx, uint32(uid), softwareBrokerExecutor{agentUID: int(uid)}, softwarebroker.Config{
		AllowedFileRoots: allowedRoots,
		DisableRootExec:  !*allowRootExec,
	})
}

// ValidateOperation accepts only the shared closed operation vocabulary.
func (softwareBrokerExecutor) ValidateOperation(request protocol.OperationRequest) error {
	if err := hostoperations.ValidateRequest(request); err != nil {
		return err
	}
	_, err := hostoperations.CommandFor("linux", request)
	return err
}

// ExecuteOperation runs the fixed command for a validated operation as root.
func (softwareBrokerExecutor) ExecuteOperation(ctx context.Context, request protocol.OperationRequest) protocol.OperationResponse {
	response := protocol.OperationResponse{Area: request.Area, Action: request.Action}
	command, err := hostoperations.CommandFor("linux", request)
	if err != nil {
		response.Error = "operation request is not allowed"
		return response
	}
	// The broker already runs as root; the shared commands' "sudo -n"
	// prefixes are for non-root SSH users and are dropped here.
	command = strings.ReplaceAll(command, "sudo -n ", "")
	args, stdin := hostoperations.ShellInvocation(command)
	cmd := exec.CommandContext(ctx, "/bin/sh", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C", "LC_ALL=C"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	output := &brokerOutput{}
	cmd.Stdout, cmd.Stderr = output, output
	err = cmd.Run()
	response.Output = output.value.String()
	response.Success = err == nil
	response.Processes, response.Ports = hostoperations.StructuredOperation(request.Area, request.Action, response.Output)
	if err != nil {
		// The exit status or exec error, never command text: the panel shows
		// it in the task log when the command printed nothing.
		response.Error = "operation failed: " + err.Error()
		if ctx.Err() != nil {
			response.Error = "operation timed out"
		}
	}
	return response
}

// brokerFiles keeps one root file handler per Agent root set so upload
// sessions survive across the chunk requests that make up one transfer.
const maxBrokerRootSets = 64

var brokerFiles = struct {
	sync.Mutex
	byRoots map[string]*agentclient.Operations
}{byRoots: map[string]*agentclient.Operations{}}

// HandleFile serves a file frame forwarded by the non-root Agent as root,
// bounded by the broker's own allowed-roots policy (and the Agent's roots).
func (e softwareBrokerExecutor) HandleFile(roots []string, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	key := strings.Join(roots, "\x00")
	brokerFiles.Lock()
	operations := brokerFiles.byRoots[key]
	if operations == nil {
		if len(brokerFiles.byRoots) >= maxBrokerRootSets {
			brokerFiles.byRoots = make(map[string]*agentclient.Operations, 8)
		}
		operations = agentclient.NewOperations(fileaccess.Policy{AllowedRoots: roots})
		operations.AdoptParentOwnership()
		if e.agentUID > 0 {
			operations.OwnSharedEntries(e.agentUID)
		}
		brokerFiles.byRoots[key] = operations
	}
	brokerFiles.Unlock()
	operations.ServeBrokerFile(frame, send)
}
