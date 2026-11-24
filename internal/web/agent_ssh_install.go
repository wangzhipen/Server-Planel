package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// sshAgentInstall is one Direct SSH host being moved to the Agent: the panel
// runs the same install command an administrator would paste, over the
// host's saved SSH connection, and switches the host to Agent mode when it
// succeeds (back to Direct SSH when it fails).
type sshAgentInstall struct {
	State string `json:"state"` // running, done, failed
	// Reason says why it failed (connect, timeout, exit); Detail carries
	// the SSH error or the exit code. RestoreFailed: the host could not be
	// switched back to Direct SSH.
	Reason        string    `json:"reason,omitempty"`
	Detail        string    `json:"detail,omitempty"`
	RestoreFailed bool      `json:"restoreFailed,omitempty"`
	Output        string    `json:"output,omitempty"`
	StartedAt     time.Time `json:"startedAt"`
	EndedAt       time.Time `json:"endedAt,omitempty"`
}

var sshAgentInstalls sync.Map // host ID -> *sshAgentInstall (copied on write)

const sshInstallTokenPlaceholder = "SP-SSH-INSTALL-TOKEN"

// sshInstallCommand is the Linux install command for a session the panel
// drives: the token comes on stdin into $SP_INPUT (never in a process list
// on the host; see hostexec.InstallInputPrelude),
// and sudo runs only non-interactively, as there is nobody to type a password.
func sshInstallCommand(command string) string {
	command = strings.Replace(command, "printf '%s' "+shellSingleQuote(sshInstallTokenPlaceholder), `printf '%s' "$SP_INPUT"`, 1)
	return strings.Replace(command, "$(command -v sudo) env ", `$([ "$(id -u)" -eq 0 ] || { command -v sudo >/dev/null 2>&1 && echo sudo -n; }) env `, 1)
}

func lastLines(text string, count int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	return strings.Join(lines, "\n")
}

func (s *Server) agentSSHInstall(writer http.ResponseWriter, request *http.Request, hostID string) {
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
		job, ok := sshAgentInstalls.Load(host.ID)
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
	switch {
	case !strings.EqualFold(host.ConnectionMode, "direct"):
		writeAPIError(writer, http.StatusConflict, "该主机已经通过 Agent 连接")
		return
	case strings.Contains(strings.ToLower(host.OS), "windows"):
		writeAPIError(writer, http.StatusBadRequest, "Windows 主机请在主机上用管理员 PowerShell 运行安装命令")
		return
	case !host.Enabled:
		writeAPIError(writer, http.StatusConflict, "主机已停用")
		return
	case s.services.Agents == nil || s.services.HostExec == nil || s.services.HostManager == nil:
		writeAPIError(writer, http.StatusServiceUnavailable, "agent host is unavailable")
		return
	}
	if job, ok := sshAgentInstalls.Load(host.ID); ok && job.(*sshAgentInstall).State == "running" {
		writeAPIError(writer, http.StatusConflict, "该主机正在安装 Agent")
		return
	}
	// Issue checks the host is an Agent host; the token is bound to this host
	// and the mode switches only once the SSH session is open.
	agentHost := host
	agentHost.ConnectionMode = "agent"
	_, agentID, token, err := s.services.Agents.Issue(request.Context(), agentHost, 15*time.Minute)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "could not issue registration token")
		return
	}
	command := s.linuxInstallCommand(request, sshInstallTokenPlaceholder, host.ID, agentID)
	if command == "" {
		writeAPIError(writer, http.StatusServiceUnavailable, "Linux Agent is not part of this release")
		return
	}
	command = sshInstallCommand(command)
	job := &sshAgentInstall{State: "running", StartedAt: time.Now().UTC()}
	sshAgentInstalls.Store(host.ID, job)
	s.recordSSHInstall(user, host.ID, "started", "")
	go s.runSSHAgentInstall(user, host, command, token)
	writeHostJSON(writer, http.StatusAccepted, job)
}

func (s *Server) runSSHAgentInstall(user hosts.User, host hosts.Host, command, token string) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	switched := false
	result, err := s.services.HostExec.InstallOverSSH(ctx, user, host.ID, command, []byte(token+"\n"), 5*time.Minute, func() error {
		agentHost := host
		agentHost.ConnectionMode = "agent"
		if _, err := s.services.HostManager.Update(ctx, host.ID, agentHost); err != nil {
			return err
		}
		switched = true
		return nil
	})
	finished := &sshAgentInstall{StartedAt: time.Now().UTC(), EndedAt: time.Now().UTC(), Output: lastLines(result.Output, 30)}
	if previous, ok := sshAgentInstalls.Load(host.ID); ok {
		finished.StartedAt = previous.(*sshAgentInstall).StartedAt
	}
	switch {
	case err == nil && result.ExitCode == 0 && !result.TimedOut:
		finished.State = "done"
	case err != nil:
		finished.State, finished.Reason, finished.Detail = "failed", "connect", err.Error()
	case result.TimedOut:
		finished.State, finished.Reason = "failed", "timeout"
	default:
		finished.State, finished.Reason, finished.Detail = "failed", "exit", itoa(result.ExitCode)
	}
	if finished.State == "failed" && switched {
		// The host goes back to Direct SSH, as it was.
		restoreCtx, restoreCancel := context.WithTimeout(context.Background(), 30*time.Second)
		if _, restoreErr := s.services.HostManager.Update(restoreCtx, host.ID, host); restoreErr != nil {
			finished.RestoreFailed = true
		}
		restoreCancel()
	}
	sshAgentInstalls.Store(host.ID, finished)
	s.recordSSHInstall(user, host.ID, finished.State, strings.TrimSpace(finished.Reason+" "+finished.Detail))
}

func (s *Server) recordSSHInstall(user hosts.User, hostID, outcome, message string) {
	if s.services.Audit == nil {
		return
	}
	if outcome == "done" {
		outcome = "success"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = s.services.Audit.Record(ctx, audit.Event{UserID: user.ID, Role: user.Role, Action: "host.agent.ssh_install", HostID: hostID, Target: "ssh", Outcome: outcome, Message: message})
}

func itoa(value int) string {
	data, _ := json.Marshal(value)
	return string(data)
}
