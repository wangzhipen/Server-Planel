package web

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/diagnostics"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/panelrelease"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

var panelStarted = time.Now()

var selfCheckAdmin = hosts.User{ID: "panel-self-check", Role: "admin"}

// panelSelfCheck gathers what the self-check and the diagnostics bundle read.
func (s *Server) panelSelfCheck() *v8api.PanelSelfCheckHandler {
	check := diagnostics.SelfCheck{DB: s.services.Database, Version: panelrelease.Store{}.Info().Current, Started: panelStarted}
	if check.Version == "" {
		check.Version = runtime.Version()
	}
	if s.services.Prometheus != nil {
		manager := s.services.Prometheus
		check.Prometheus = func(ctx context.Context) diagnostics.PrometheusState {
			status := manager.Status(ctx)
			return diagnostics.PrometheusState{Configured: status.URL != "", Healthy: status.Health && status.Ready, Targets: status.TargetCount, HealthyTargets: status.HealthyTargets, Reason: status.Reason}
		}
	}
	dataDir := strings.TrimSpace(os.Getenv("PANEL_DATA_DIR"))
	if dataDir == "" {
		dataDir = "data"
	}
	check.Disks = append(check.Disks, diagnostics.Disk{Label: "data", Path: dataDir})
	if s.services.BackupCenter != nil && s.services.BackupCenter.StorageRoot != "" {
		check.Disks = append(check.Disks, diagnostics.Disk{Label: "backups", Path: s.services.BackupCenter.StorageRoot})
	}
	if runtime.GOOS == "linux" {
		check.MemInfo = "/proc/meminfo"
	}
	if s.services.Hosts != nil && s.services.Agents != nil {
		check.Agents = func(ctx context.Context) ([]diagnostics.AgentState, error) {
			items, err := s.services.Hosts.ManagedHosts(selfCheckAdmin)
			if err != nil {
				return nil, err
			}
			result := []diagnostics.AgentState{}
			for _, host := range items {
				if !host.Enabled || host.ConnectionMode != "agent" {
					continue
				}
				state := diagnostics.AgentState{Name: host.Name}
				if record, recordErr := s.services.Agents.ByHost(ctx, host.ID); recordErr == nil {
					state.Online, state.LastSeen, state.Version = record.Status == "online", record.LastHeartbeat, record.Version
				}
				result = append(result, state)
			}
			return result, nil
		}
	}
	if s.services.PanelTLS != nil {
		manager := s.services.PanelTLS
		check.Certificate = func() (time.Time, bool) {
			info := manager.Info()
			return info.NotAfter, info.SelfSigned
		}
	}
	usage := diagnostics.DataUsage{DB: s.services.Database, DataDir: dataDir, ArchiveDir: filepath.Join(dataDir, "log-audit-archive")}
	return &v8api.PanelSelfCheckHandler{Check: check, Logs: s.services.PanelLog, Audit: s.services.Audit, Sections: s.diagnosticSections, Usage: usage}
}

// diagnosticSections are the extra files of the diagnostics bundle. Each is
// best effort: a part that cannot be read says so instead of failing the zip.
func (s *Server) diagnosticSections(ctx context.Context) map[string]any {
	sections := map[string]any{"release": panelrelease.Store{}.Info(), "dbCompat": postgres.CompatHealth(), "runtime": map[string]any{"go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "cpus": runtime.NumCPU(), "startedAt": panelStarted.UTC()}}
	if s.services.Hosts != nil {
		if items, err := s.services.Hosts.ManagedHosts(selfCheckAdmin); err != nil {
			sections["hosts"] = map[string]string{"error": err.Error()}
		} else {
			list := []map[string]any{}
			for _, host := range items {
				entry := map[string]any{"id": host.ID, "name": host.Name, "address": host.Address, "mode": host.ConnectionMode, "os": host.OS, "enabled": host.Enabled}
				if host.ConnectionMode == "agent" && s.services.Agents != nil {
					if record, recordErr := s.services.Agents.ByHost(ctx, host.ID); recordErr == nil {
						entry["agentStatus"], entry["agentVersion"], entry["lastHeartbeat"] = record.Status, record.Version, record.LastHeartbeat.UTC()
					}
				}
				list = append(list, entry)
			}
			sections["hosts"] = list
		}
	}
	if s.services.Smoke != nil {
		if report, ok := s.services.Smoke.Last(); ok {
			sections["upgrade-check"] = report
		}
	}
	if s.services.TaskCenter != nil {
		if items, _, err := s.services.TaskCenter.List(ctx, selfCheckAdmin.ID, "admin", taskcenter.Filter{Status: taskcenter.Failed, Limit: 50}); err == nil {
			failed := []map[string]any{}
			for _, item := range items {
				failed = append(failed, map[string]any{"id": item.ID, "source": item.Source, "name": item.Name, "hostId": item.HostID, "message": item.Message, "error": item.ErrorMessage, "updatedAt": item.UpdatedAt.UTC()})
			}
			sections["failed-tasks"] = failed
		}
	}
	return sections
}
