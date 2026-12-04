package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

// sshAgentRepair restarts or reinstalls the Agent of an Agent host whose
// Agent is down, over the host's saved SSH connection (the credential it was
// added or installed with). Linux hosts only; the host stays in Agent mode.
type sshAgentRepair struct {
	Action    string    `json:"action"` // restart, reinstall
	State     string    `json:"state"`  // running, done, failed
	Reason    string    `json:"reason,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	Output    string    `json:"output,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	EndedAt   time.Time `json:"endedAt,omitempty"`
}

var sshAgentRepairs sync.Map // host ID -> *sshAgentRepair (copied on write)

// agentRestartCommand restarts the dedicated Agent service (the legacy unit
// on older installs) and shows whether it came up, with its last log lines.
const agentRestartCommand = `S=$([ "$(id -u)" -eq 0 ] || { command -v sudo >/dev/null 2>&1 && echo sudo -n; })
unit=server-panel-agent-v8.service
$S systemctl cat "$unit" >/dev/null 2>&1 || unit=linux-agent.service
$S systemctl reset-failed "$unit" >/dev/null 2>&1 || true
$S systemctl restart "$unit" || exit 3
sleep 5
$S journalctl -u "$unit" -n 20 --no-pager 2>/dev/null || true
$S systemctl is-active "$unit"`

func (s *Server) agentSSHRepair(writer http.ResponseWriter, request *http.Request, hostID string) {
	user, status, msg := s.authenticateAgentAdmin(request)
	if status != http.StatusOK {
		writeAPIError(writer, status, msg)
		return
	}
	hostID = strings.Trim(hostID, "/")
	host, err := s.services.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		writeAPIError(writer, http.StatusNotFound, "host not found")
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	if request.Method == http.MethodGet {
		job, ok := sshAgentRepairs.Load(host.ID)
		if !ok {
			writeHostJSON(writer, http.StatusOK, map[string]any{"state": "none"})
			return
		}
		writeHostJSON(writer, http.StatusOK, job)
		return
	}
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var input struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 4096)).Decode(&input); err != nil || (input.Action != "restart" && input.Action != "reinstall") {
		writeAPIError(writer, http.StatusBadRequest, "action must be restart or reinstall")
		return
	}
	switch {
	case !strings.EqualFold(host.ConnectionMode, "agent"):
		writeAPIError(writer, http.StatusConflict, "该主机不是 Agent 模式")
		return
	case isWindowsHost(host):
		writeAPIError(writer, http.StatusBadRequest, "Windows 主机请在主机上用管理员 PowerShell 重启或重装 Agent")
		return
	case !host.Enabled:
		writeAPIError(writer, http.StatusConflict, "主机已停用")
		return
	case host.CredentialID == "":
		writeAPIError(writer, http.StatusConflict, "这台主机没有保存 SSH 凭据，面板无法登录它；请在主机设置里添加 SSH 凭据，或到主机上手动处理")
		return
	case s.services.HostExec == nil || (input.Action == "reinstall" && s.services.Agents == nil):
		writeAPIError(writer, http.StatusServiceUnavailable, "agent host is unavailable")
		return
	}
	if job, ok := sshAgentRepairs.Load(host.ID); ok && job.(*sshAgentRepair).State == "running" {
		writeAPIError(writer, http.StatusConflict, "该主机的 Agent 正在处理")
		return
	}
	command, secret := agentRestartCommand, ""
	if input.Action == "reinstall" {
		_, agentID, token, err := s.services.Agents.Issue(request.Context(), host, 15*time.Minute)
		if err != nil {
			writeAPIError(writer, http.StatusBadGateway, "could not issue registration token")
			return
		}
		command = s.linuxInstallCommand(request, sshInstallTokenPlaceholder, host.ID, agentID)
		if command == "" {
			writeAPIError(writer, http.StatusServiceUnavailable, "Linux Agent is not part of this release")
			return
		}
		command, secret = sshInstallCommand(command), token+"\n"
	}
	job := &sshAgentRepair{Action: input.Action, State: "running", StartedAt: time.Now().UTC()}
	sshAgentRepairs.Store(host.ID, job)
	s.recordSSHRepair(user, host.ID, input.Action, "started", "")
	go s.runSSHAgentRepair(user, host, input.Action, command, secret)
	writeHostJSON(writer, http.StatusAccepted, job)
}

func (s *Server) runSSHAgentRepair(user hosts.User, host hosts.Host, action, command, secret string) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	result, err := s.services.HostExec.RescueOverSSH(ctx, user, host.ID, command, []byte(secret), 5*time.Minute)
	finished := &sshAgentRepair{Action: action, EndedAt: time.Now().UTC(), Output: lastLines(result.Output, 30)}
	if previous, ok := sshAgentRepairs.Load(host.ID); ok {
		finished.StartedAt = previous.(*sshAgentRepair).StartedAt
	}
	switch {
	case errors.Is(err, remote.ErrNoRescueCredential):
		finished.State, finished.Reason = "failed", "credential"
	case err != nil:
		finished.State, finished.Reason, finished.Detail = "failed", "connect", err.Error()
	case result.TimedOut:
		finished.State, finished.Reason = "failed", "timeout"
	case result.ExitCode != 0:
		finished.State, finished.Reason, finished.Detail = "failed", "exit", itoa(result.ExitCode)
	default:
		finished.State = "done"
	}
	sshAgentRepairs.Store(host.ID, finished)
	s.recordSSHRepair(user, host.ID, action, finished.State, strings.TrimSpace(finished.Reason+" "+finished.Detail))
}

func (s *Server) recordSSHRepair(user hosts.User, hostID, action, outcome, message string) {
	if s.services.Audit == nil {
		return
	}
	if outcome == "done" {
		outcome = "success"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = s.services.Audit.Record(ctx, audit.Event{UserID: user.ID, Role: user.Role, Action: "host.agent.ssh_" + action, HostID: hostID, Target: "ssh", Outcome: outcome, Message: message})
}
