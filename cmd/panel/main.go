// panel starts the isolated V4 server-rendered control plane.
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/dashboard"
	"github.com/dapenginfo/server-panel-v4/internal/directfile"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/dapenginfo/server-panel-v4/internal/terminal"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
	"github.com/dapenginfo/server-panel-v4/internal/web"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func main() {
	databasePath := env("PANEL_V4_DB_PATH", filepath.Join("data", "v4-panel.db"))
	staticDir := env("PANEL_V4_STATIC_DIR", filepath.Join("web", "static"))
	legacyRoot := env("PANEL_V4_LEGACY_UI_DIR", ".")
	if err := web.ValidateStaticDir(staticDir); err != nil {
		log.Fatalf("configure static assets: %v", err)
	}
	proxyPolicy, err := web.ParseTrustedProxyPolicy(os.Getenv("PANEL_V4_TRUSTED_PROXY_CIDRS"))
	if err != nil {
		log.Fatalf("configure trusted proxies: %v", err)
	}
	migrations, err := migration.Open(databasePath)
	if err != nil {
		log.Fatalf("open V4 storage: %v", err)
	}
	defer migrations.Close()
	if source := os.Getenv("PANEL_V3_DB_PATH"); source != "" {
		result, err := migrations.MigrateV3(context.Background(), source)
		if err != nil {
			log.Fatalf("migrate V3 database: %v", err)
		}
		if result.Migrated {
			log.Printf("V3 core migration completed: users=%d credentials=%d hosts=%d access=%d", result.Users, result.Credentials, result.Hosts, result.Assignments)
		}
	}
	credentialResolver, err := credentials.NewResolver(credentials.NewSQLiteRepository(migrations.Database()), os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY"))
	if err != nil {
		log.Fatalf("configure credential resolver: %v", err)
	}
	authService := auth.NewService(auth.NewSQLiteStore(migrations.Database()), 2*time.Hour)
	hostResolver := hosts.NewSQLiteAccessResolver(migrations.Database())
	hostManager := hosts.NewSQLiteService(migrations.Database())
	directResolver := remote.NewDirectResolver(hostResolver, credentialResolver)
	sshClient := remote.NewSSHClient(remote.SSHClientOptions{})
	var hostKeyCallback ssh.HostKeyCallback
	if knownHostsPath := os.Getenv("PANEL_V4_KNOWN_HOSTS"); knownHostsPath != "" {
		hostKeyCallback, err = knownhosts.New(knownHostsPath)
		if err != nil {
			log.Fatalf("configure SSH known hosts: %v", err)
		}
	} else if fingerprints := parseHostKeyFingerprints(os.Getenv("PANEL_V4_SSH_HOST_KEY_FINGERPRINTS")); len(fingerprints) > 0 {
		hostKeyCallback = remote.NewFingerprintHostKeyCallback(fingerprints)
	}
	monitorCollector := monitoring.NewDirectCollector(directResolver, sshClient, hostKeyCallback)
	agents := agent.NewRepository(migrations.Database())
	agentSessions := agentsession.New(hostResolver, agents)
	agentTunnel := agenttunnel.New(agents, agentSessions)
	operationService := &hostoperations.Service{Hosts: hostResolver, Direct: directResolver, SSH: sshClient, HostKey: hostKeyCallback, Sessions: agentSessions, Tunnel: agentTunnel}
	remoteDesktop := remote.NewRemoteDesktopService(hostResolver, agents)
	softwareService := software.NewService(hostResolver, software.NewSQLiteStore(migrations.Database()), &software.RouterExecutor{Direct: &software.DirectExecutor{Direct: directResolver, SSH: sshClient, HostKey: hostKeyCallback}, Agent: &software.AgentExecutor{Sessions: agentSessions, Tunnel: agentTunnel}})
	if _, err := softwareService.RecoverInterrupted(context.Background()); err != nil {
		log.Fatalf("recover V4 software tasks: %v", err)
	}
	transferService := transfer.NewWithStore(nil, transfer.NewRepository(migrations.Database()))
	if err := transferService.RecoverInterrupted(context.Background()); err != nil {
		log.Fatalf("recover V4 transfers: %v", err)
	}
	auditService := audit.NewService(audit.NewSQLiteStore(migrations.Database()))
	transferCoordinator := transfer.NewCoordinator(transferService, agentSessions, agentTunnel)
	transferCoordinator.OnComplete = func(ctx context.Context, user hosts.User, task transfer.Task) {
		outcome := "failed"
		message := "transfer relay " + string(task.Status)
		if task.Status == transfer.Success {
			outcome = "success"
			message = "transfer relay completed"
		}
		_ = auditService.Record(ctx, audit.Event{UserID: user.ID, Role: user.Role, Action: "transfer.relay.complete", HostID: task.SourceHostID, Target: task.ID, Outcome: outcome, Message: message})
	}
	agentTunnel.SetDisconnectHandler(transferCoordinator.InterruptAgent)
	monitorService := monitoring.NewService(&monitoring.RoutingCollector{Hosts: hostResolver, Direct: monitorCollector, Agent: &monitoring.AgentCollector{Hosts: hostResolver, Agents: agents}}, monitoring.NewSQLiteHistoryRepository(migrations.Database()))
	alertService := alerts.NewService(hostResolver, alerts.NewSQLiteRepository(migrations.Database()))
	settingsService := settings.NewService(settings.NewSQLiteStore(migrations.Database()))
	aiService := ai.NewService(migrations.Database(), ai.Config{ProviderID: env("PANEL_AI_PROVIDER_ID", "default"), ProviderName: env("PANEL_AI_PROVIDER_NAME", "AI Provider"), BaseURL: env("PANEL_AI_BASE_URL", ""), Model: env("PANEL_AI_MODEL", ""), APIKey: env("PANEL_AI_API_KEY", ""), Reasoning: env("PANEL_AI_REASONING", "false") == "true", Context: func(ctx context.Context, userID, role, hostID, contextType string) (string, error) {
		user := hosts.User{ID: userID, Role: role}
		host, err := hostResolver.AuthorizeHost(user, hostID)
		if err != nil {
			return "", hosts.ErrDenied
		}
		sample, err := monitorService.Collect(ctx, user, host.ID)
		if err != nil {
			return "", err
		}
		var b strings.Builder
		fmt.Fprintf(&b, "host=%s address=%s os=%s environment=%s connectionMode=%s\n", host.Name, host.Address, host.OS, host.Environment, host.ConnectionMode)
		fmt.Fprintf(&b, "current: source=%s capturedAt=%s cpu=%.1f%% memory=%.1f%% load1=%.2f uptimeSeconds=%.0f processes=%d tcpConnections=%d\n", sample.Source, sample.CapturedAt.UTC().Format(time.RFC3339), sample.CPU.Usage, sample.Memory.Usage, sample.Load.One, sample.UptimeSeconds, sample.ProcessCount, sample.TCPConnections)
		for _, disk := range sample.Disk {
			fmt.Fprintf(&b, "disk: mount=%s usage=%.1f%% usedBytes=%d totalBytes=%d\n", disk.Mount, disk.Usage, disk.UsedBytes, disk.TotalBytes)
		}
		for _, nic := range sample.Network {
			fmt.Fprintf(&b, "network: iface=%s rxBytesPerSec=%.0f txBytesPerSec=%.0f\n", nic.Interface, nic.ReceiveRateBytes, nic.TransmitRateBytes)
		}
		if points, histErr := monitorService.History(ctx, host.ID, "1h"); histErr == nil && len(points) > 0 {
			var cpuSum, memSum, cpuMax, memMax float64
			for _, p := range points {
				cpuSum += p.CPU.Average; memSum += p.Memory.Average
				if p.CPU.Maximum > cpuMax { cpuMax = p.CPU.Maximum }
				if p.Memory.Maximum > memMax { memMax = p.Memory.Maximum }
			}
			n := float64(len(points))
			fmt.Fprintf(&b, "history(1h): points=%d cpuAvg=%.1f%% cpuMax=%.1f%% memoryAvg=%.1f%% memoryMax=%.1f%%\n", len(points), cpuSum/n, cpuMax, memSum/n, memMax)
		}
		if alertService != nil {
			if firing, _, listErr := alertService.List(ctx, user, alerts.Filter{HostID: host.ID, State: "firing", Limit: 10}); listErr == nil {
				fmt.Fprintf(&b, "alerts: firing=%d\n", len(firing))
				for _, item := range firing {
					fmt.Fprintf(&b, "alert: severity=%s metric=%s rule=%s current=%.1f threshold=%.1f\n", item.Severity, item.Metric, item.RuleName, item.CurrentValue, item.Threshold)
				}
			}
		}
		if record, agentErr := agents.ByHost(ctx, host.ID); agentErr == nil {
			fmt.Fprintf(&b, "agent: status=%s version=%s lastHeartbeat=%s\n", record.Status, record.Version, record.LastHeartbeat.UTC().Format(time.RFC3339))
			fmt.Fprintf(&b, "agent capability: remoteDesktopSupported=%v protocols=%v\n", record.Identity.RemoteDesktop.Supported, record.Identity.RemoteDesktop.AvailableProtocols)
		} else {
			b.WriteString("agent: not enrolled\n")
		}
		fmt.Fprintf(&b, "contextType=%s\n", contextType)
		b.WriteString("The assistant is read-only: it must not execute commands or mutate resources; any suggested command requires explicit user confirmation.")
		return b.String(), nil
	}})
	aiSecretBox, aiSecretErr := ai.NewSecretBox(os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY"))
	if aiSecretErr == nil {
		aiService.SetProviderStore(ai.NewProviderStore(migrations.Database(), aiSecretBox))
	}
	monitorService.Alerts = alertService
	alertService.Start(context.Background(), monitorService.Collector, time.Minute)
	dashboardService := &dashboard.Service{Hosts: hostResolver, Agents: agents, Monitor: monitorService, Transfers: transferService, Desktop: remoteDesktop}
	terminalHandler := &terminal.Handler{Auth: authService, Service: &terminal.Service{Direct: directResolver, SSH: sshClient, HostKey: hostKeyCallback}, Connections: terminal.NewConnectionCounter(), Audit: auditService}
	directFileHandler := &directfile.Handler{Auth: authService, Direct: directResolver, SSH: sshClient, HostKey: hostKeyCallback, Roots: parseDirectFileRoots(os.Getenv("PANEL_V4_DIRECT_ALLOWED_ROOTS")), Audit: auditService}
	services := web.Services{Database: migrations.Database(), Auth: authService, Credentials: credentialResolver, SSH: sshClient, HostKey: hostKeyCallback, Hosts: hostResolver, HostManager: hostManager, Dashboard: dashboardService, Operations: operationService, Audit: auditService, Alerts: alertService, Settings: settingsService, AI: aiService, StaticDir: staticDir, LegacyRoot: legacyRoot, ProxyPolicy: proxyPolicy, Monitor: monitorService, Terminal: terminalHandler, DirectFiles: directFileHandler, Agents: agents, AgentTunnel: agentTunnel, AgentSessions: agentSessions, Transfers: transferService, TransferCoordinator: transferCoordinator, RemoteDesktop: remoteDesktop, Software: softwareService}
	address := env("PANEL_V4_BIND", "127.0.0.1:8084")
	server := &http.Server{Addr: address, Handler: web.NewServer(services), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 0, IdleTimeout: 60 * time.Second}
	log.Printf("V4 panel HTTP listening on %s", address)
	log.Fatal(server.ListenAndServe())
}

func parseHostKeyFingerprints(raw string) map[string]string {
	entries := map[string]string{}
	for _, item := range strings.FieldsFunc(raw, func(r rune) bool { return r == ';' || r == ',' || r == '\n' }) {
		parts := strings.SplitN(item, "=", 2)
		if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
			entries[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}
	return entries
}

// parseDirectFileRoots accepts `host-id=/srv/panel|/var/www;other=/tmp`.
// It is intentionally server-only: Host metadata and browser requests never
// decide which remote paths a Direct SFTP session may access.
func parseDirectFileRoots(raw string) map[string][]string {
	roots := map[string][]string{}
	for _, entry := range strings.FieldsFunc(raw, func(value rune) bool { return value == ';' || value == '\n' || value == '\r' }) {
		parts := strings.SplitN(entry, "=", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
			continue
		}
		for _, root := range strings.Split(parts[1], "|") {
			if root = strings.TrimSpace(root); root != "" {
				roots[strings.TrimSpace(parts[0])] = append(roots[strings.TrimSpace(parts[0])], root)
			}
		}
	}
	return roots
}
func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
