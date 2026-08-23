package web

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logcenter"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

func (s *Server) aiOpsV73API(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Auth == nil {
		writeAPIError(writer, http.StatusMethodNotAllowed, "AI operations are read-only")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	hostID := strings.TrimSpace(request.URL.Query().Get("hostId"))
	if hostID == "" || s.services.Hosts == nil {
		writeAPIError(writer, http.StatusBadRequest, "hostId required")
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(toHostUser(user), hostID)
	if err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	path := strings.TrimPrefix(strings.TrimPrefix(request.URL.Path, "/api/v7/ai/"), "/")
	snapshot, contextData, observations, err := s.aiOpsSnapshot(request, user, host)
	if err != nil {
		writeAIError(writer, err)
		return
	}
	switch path {
	case "health":
		report := aiops.Inspect(snapshot)
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hostId": host.ID, "report": report})
	case "incidents":
		incident := aiops.AnalyzeIncident(observations)
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hostId": host.ID, "incident": incident})
	case "context":
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hostId": host.ID, "context": contextData})
	default:
		writeAPIError(writer, http.StatusNotFound, "AI operations endpoint not found")
	}
}

func (s *Server) aiOpsSnapshot(request *http.Request, user auth.User, host hosts.Host) (aiops.Snapshot, aiops.Context, []aiops.Observation, error) {
	if s.services.Monitor == nil {
		return aiops.Snapshot{}, aiops.Context{}, nil, aiops.ErrUnavailable
	}
	sample, err := s.services.Monitor.Collect(request.Context(), toHostUser(user), host.ID)
	if err != nil {
		return aiops.Snapshot{}, aiops.Context{}, nil, err
	}
	now := time.Now().UTC()
	snapshot := aiops.Snapshot{CPUUsage: sample.CPU.Usage, MemoryUsage: sample.Memory.Usage, ProcessCount: sample.ProcessCount, CapturedAt: sample.CapturedAt}
	for _, disk := range sample.Disk {
		if disk.Usage > snapshot.DiskUsage {
			snapshot.DiskUsage = disk.Usage
		}
	}
	for _, network := range sample.Network {
		snapshot.NetworkErrors += int(network.ReceiveErrors + network.TransmitErrors + network.ReceiveDrops + network.TransmitDrops)
	}
	snapshot.FailedServices = serviceFailures(sample.ServiceStatus)
	snapshot.DatabaseHealthy = s.services.Database != nil
	if snapshot.DatabaseHealthy {
		pingContext, cancel := context.WithTimeout(request.Context(), 2*time.Second)
		snapshot.DatabaseHealthy = s.services.Database.PingContext(pingContext) == nil
		cancel()
	}
	snapshot.WebsiteHealthy = true
	if s.services.Operations != nil {
		websiteContext, cancel := context.WithTimeout(request.Context(), 5*time.Second)
		_, websiteErr := s.services.Operations.Run(websiteContext, toHostUser(user), host.ID, protocol.OperationRequest{Area: "website", Action: "status"})
		snapshot.WebsiteHealthy = websiteErr == nil
		cancel()
	}
	contextInput := map[string]map[string]any{
		"dashboard":     {"hostId": host.ID, "hostName": host.Name, "os": host.OS, "connectionMode": host.ConnectionMode},
		"monitoring":    {"capturedAt": sample.CapturedAt.UTC().Format(time.RFC3339), "cpuUsage": sample.CPU.Usage, "memoryUsage": sample.Memory.Usage, "processCount": sample.ProcessCount, "tcpConnections": sample.TCPConnections, "diskUsage": snapshot.DiskUsage, "networkErrors": snapshot.NetworkErrors},
		"services":      {"status": sample.ServiceStatus},
		"processes":     {"count": sample.ProcessCount},
		"website":       {"health": snapshot.WebsiteHealthy},
		"database":      {"health": snapshot.DatabaseHealthy},
		"filesMetadata": {"available": s.services.DirectFiles != nil},
	}
	if s.services.Docker != nil {
		if docker, dockerErr := s.services.Docker.Snapshot(request.Context(), host.ID); dockerErr == nil {
			snapshot.DockerInstalled, snapshot.DockerHealthy = docker.Host.Installed, docker.Host.Running
			containers := make([]map[string]any, 0, len(docker.Containers))
			for _, item := range docker.Containers {
				containers = append(containers, map[string]any{"name": safeAIContextValue(item.Name), "image": safeAIContextValue(item.Image), "status": safeAIContextValue(item.Status), "ports": safeAIContextValue(item.Ports)})
			}
			images := make([]map[string]any, 0, len(docker.Images))
			for _, item := range docker.Images {
				images = append(images, map[string]any{"repository": safeAIContextValue(item.Repository), "tag": safeAIContextValue(item.Tag), "size": safeAIContextValue(item.Size)})
			}
			composeStatus := "unavailable"
			if strings.TrimSpace(docker.Host.ComposeVersion) != "" {
				composeStatus = "available"
			}
			contextInput["docker"] = map[string]any{"installed": docker.Host.Installed, "health": docker.Host.Running, "compose": map[string]any{"status": composeStatus, "version": safeAIContextValue(docker.Host.ComposeVersion)}, "containers": containers, "images": images}
		}
	}
	if s.services.Software != nil {
		contextInput["software"] = map[string]any{"catalogCount": len(s.services.Software.Catalog())}
	}
	if s.services.LogCenter != nil {
		if logs, _, logErr := s.services.LogCenter.List(request.Context(), logcenter.Filter{HostID: host.ID, Limit: 50}); logErr == nil {
			warning := 0
			for _, item := range logs {
				if item.Level == "warn" || item.Level == "error" {
					warning++
				}
			}
			snapshot.WarningLogCount = warning
			contextInput["logs"] = map[string]any{"recentCount": len(logs), "warningCount": warning}
		}
	}
	if s.services.TaskCenter != nil {
		if tasks, _, taskErr := s.services.TaskCenter.List(request.Context(), user.ID, user.Role, taskcenter.Filter{HostID: host.ID, Limit: 50}); taskErr == nil {
			failed := 0
			for _, item := range tasks {
				if item.Status == taskcenter.Failed {
					failed++
				}
			}
			snapshot.FailedTaskCount = failed
			contextInput["tasks"] = map[string]any{"recentCount": len(tasks), "failedCount": failed}
		}
	}
	if s.services.Backups != nil {
		if records, backupErr := s.services.Backups.List(request.Context(), 20); backupErr == nil {
			contextInput["backup"] = map[string]any{"recentCount": len(records)}
			if len(records) > 0 {
				age := now.Sub(records[0].CreatedAt).Hours()
				if age > 0 {
					snapshot.BackupAgeHours = age
				}
			} else {
				snapshot.BackupAgeHours = 999
			}
		}
	}
	if _, exists := contextInput["docker"]; !exists {
		contextInput["docker"] = map[string]any{"installed": snapshot.DockerInstalled, "health": snapshot.DockerHealthy, "compose": map[string]any{"status": "unavailable"}, "containers": []any{}, "images": []any{}}
	}
	contextData, err := aiops.BuildContext(contextInput)
	if err != nil {
		return aiops.Snapshot{}, aiops.Context{}, nil, err
	}
	if s.services.AIKnowledge != nil {
		contextData.Knowledge = s.services.AIKnowledge.List(5)
	}
	report := aiops.Inspect(snapshot)
	observations := make([]aiops.Observation, 0, len(report.Findings))
	for _, finding := range report.Findings {
		observations = append(observations, aiops.Observation{At: sample.CapturedAt, Component: finding.Component, Severity: finding.Severity, Message: finding.Reason})
	}
	return snapshot, contextData, observations, nil
}

func safeAIContextValue(value string) string {
	if aiops.IsSensitive(value) {
		return "[REDACTED]"
	}
	return strings.TrimSpace(value)
}

func serviceFailures(status string) int {
	status = strings.ToLower(strings.TrimSpace(status))
	if strings.Contains(status, "fail") || strings.Contains(status, "unhealthy") || strings.Contains(status, "down") {
		return 1
	}
	return 0
}
