package web

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/diagnostics"
	"github.com/dapenginfo/server-panel-v4/internal/updates"
)

// nginxDiagnostic performs only a bounded, read-only configuration test. It
// never accepts browser input and does not reload or mutate the service.
func nginxDiagnostic(ctx context.Context) bool {
	path, err := exec.LookPath("nginx")
	if err != nil {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return exec.CommandContext(probeCtx, path, "-t").Run() == nil
}

func (s *Server) diagnosticsAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "diagnostics are read-only")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	databaseOK := false
	if s.services.Database != nil {
		databaseOK = s.services.Database.Ping() == nil
	}
	diskOK := true
	if strings.TrimSpace(s.services.StaticDir) != "" {
		_, diskErr := os.Stat(s.services.StaticDir)
		diskOK = diskErr == nil
	}
	aiOK := s.services.AI != nil && len(s.services.AI.Providers()) > 0
	report := diagnostics.Evaluate(diagnostics.Inputs{
		PanelService: true, Agent: s.services.Agents != nil && s.services.AgentTunnel != nil,
		Database: databaseOK, Disk: diskOK, Runtime: s.runtimeMeta.ServerVersion != "" && s.runtimeMeta.BuildCommit != "",
		Frontend: s.frontendManifestOK, APIContract: s.runtimeMeta.APIContractHash != "", Schema: s.runtimeMeta.DatabaseSchemaVersion == 7,
		SSE: s.runtimeEvents != nil, TaskWorker: s.services.TaskCenter != nil, Backup: s.services.Backups != nil,
		Docker: s.services.DockerController != nil, Nginx: nginxDiagnostic(request.Context()), AIProvider: aiOK, Now: time.Now().UTC(),
	})
	s.recordAudit(request.Context(), user, "diagnostics.view", "", "panel", "success", "panel diagnostics viewed")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "report": report})
}

func (s *Server) updatesAPI(writer http.ResponseWriter, request *http.Request) {
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	meta := updates.Metadata{CurrentVersion: s.runtimeMeta.ServerVersion, LatestVersion: s.runtimeMeta.ServerVersion, Commit: s.runtimeMeta.BuildCommit, FrontendHash: s.runtimeMeta.FrontendHash, ContractHash: s.runtimeMeta.APIContractHash, AgentVersion: s.runtimeMeta.MinAgentVersion, CheckedAt: time.Now().UTC()}
	if latest := strings.TrimSpace(os.Getenv("PANEL_LATEST_VERSION")); latest != "" {
		meta.LatestVersion, meta.Available = latest, latest != meta.CurrentVersion
	}
	if request.Method == http.MethodGet {
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "update": meta, "changes": []updates.Change{{Version: meta.CurrentVersion, Summary: "当前安装版本；升级通过 atomic deploy/upgrade.sh 执行"}}})
		return
	}
	if request.Method != http.MethodPost {
		writeAPIError(writer, http.StatusMethodNotAllowed, "invalid update method")
		return
	}
	var input struct {
		Action string `json:"action"`
	}
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	switch strings.ToLower(strings.TrimSpace(input.Action)) {
	case "check", "changes", "refresh":
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "update": meta})
	case "upgrade", "rollback":
		// The deploy scripts own process replacement and rollback. Refusing to
		// shell out from an HTTP request prevents a browser from turning this
		// endpoint into an arbitrary command runner.
		s.recordAudit(request.Context(), user, "updates."+strings.ToLower(input.Action), "", "panel", "failed", "atomic release action must be run by deploy tooling")
		writeAPIError(writer, http.StatusConflict, "请使用 atomic upgrade.sh 执行升级或回滚")
	default:
		writeAPIError(writer, http.StatusBadRequest, "unsupported update action")
	}
}

func (s *Server) hostWorkspaceAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "host workspace is read-only")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok || s.services.Hosts == nil {
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v7/hosts/"), "/")
	if !strings.HasSuffix(path, "/workspace") {
		writeAPIError(writer, http.StatusNotFound, "workspace not found")
		return
	}
	hostID := strings.TrimSuffix(path, "/workspace")
	hostID = strings.Trim(hostID, "/")
	if hostID == "" || strings.Contains(hostID, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid host")
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(toHostUser(user), hostID)
	if err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	workspace := map[string]any{"host": host, "accessMode": normalizedAccessMode(host.ConnectionMode), "capabilities": defaultHostCapabilities(host), "monitoring": nil, "inventory": nil, "agent": nil, "docker": nil}
	if s.services.Monitor != nil {
		if sample, monitorErr := s.services.Monitor.Collect(request.Context(), toHostUser(user), hostID); monitorErr == nil {
			workspace["monitoring"] = sample
		}
	}
	if s.services.Inventory != nil {
		if items, inventoryErr := s.services.Inventory.List(request.Context(), hostID); inventoryErr == nil {
			workspace["inventory"] = items
		}
	}
	if s.services.Agents != nil {
		if record, agentErr := s.services.Agents.ByHost(request.Context(), hostID); agentErr == nil {
			workspace["agent"] = map[string]any{"agentId": record.AgentID, "status": record.Status, "version": record.Version, "lastHeartbeat": record.LastHeartbeat, "capabilities": record.Identity.Capabilities}
		}
	}
	if s.services.Docker != nil {
		if snapshot, snapshotErr := s.services.Docker.Snapshot(request.Context(), hostID); snapshotErr == nil {
			workspace["docker"] = snapshot
		}
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "workspace": workspace})
}
