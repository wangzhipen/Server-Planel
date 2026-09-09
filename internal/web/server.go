// Package web renders the V8 application from server-owned authentication and Host state.
package web

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/automation"
	"github.com/dapenginfo/server-panel-v4/internal/backup"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/contract"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/dashboard"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	deploymentruntime "github.com/dapenginfo/server-panel-v4/internal/deployment"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	"github.com/dapenginfo/server-panel-v4/internal/healthcheck"
	"github.com/dapenginfo/server-panel-v4/internal/hostmeta"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/license"
	"github.com/dapenginfo/server-panel-v4/internal/logcenter"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	hostrepository "github.com/dapenginfo/server-panel-v4/internal/repository/host"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
	agentv8service "github.com/dapenginfo/server-panel-v4/internal/service/agent"
	aiv8service "github.com/dapenginfo/server-panel-v4/internal/service/ai"
	appcenterv8service "github.com/dapenginfo/server-panel-v4/internal/service/appcenter"
	dashboardv8service "github.com/dapenginfo/server-panel-v4/internal/service/dashboard"
	deploymentv8service "github.com/dapenginfo/server-panel-v4/internal/service/deployment"
	dockerv8service "github.com/dapenginfo/server-panel-v4/internal/service/docker"
	hostservice "github.com/dapenginfo/server-panel-v4/internal/service/host"
	mcpv8service "github.com/dapenginfo/server-panel-v4/internal/service/mcp"
	pluginv8service "github.com/dapenginfo/server-panel-v4/internal/service/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

const sessionCookie = "panel_v4_session"

type Services struct {
	Database            *sql.DB
	Auth                *auth.Service
	Credentials         *credentials.Resolver
	SSH                 *remote.SSHClient
	HostKey             ssh.HostKeyCallback
	Hosts               *hosts.AccessResolver
	HostManager         *hosts.Service
	Dashboard           *dashboard.Service
	Operations          *hostoperations.Service
	Audit               *audit.Service
	StaticDir           string
	StaticFS            fs.FS
	LegacyRoot          string
	LegacyFS            fs.FS
	ProxyPolicy         TrustedProxyPolicy
	Monitor             monitoringCollector
	Terminal            http.Handler
	DirectFiles         http.Handler
	Agents              *agent.Repository
	AgentTunnel         *agenttunnel.Manager
	AgentSessions       *agentsession.Manager
	Transfers           *transfer.Service
	TransferCoordinator *transfer.Coordinator
	RemoteDesktop       *remote.RemoteDesktopService
	Software            *software.Service
	Alerts              *alerts.Service
	Settings            *settings.Service
	AI                  *ai.Service
	AIKnowledge         *aiops.KnowledgeStore
	TaskCenter          *taskcenter.Service
	LogCenter           *logcenter.Service
	HealthChecks        *healthcheck.Service
	Inventory           *inventory.Service
	Backups             *backup.Service
	BackupCenter        *backupcenter.Service
	BackupPolicies      *backup.PolicyStore
	License             *license.Service
	Docker              *dockerservice.Service
	DockerController    *dockerservice.Controller
	DockerComposeRoots  []string
	DatabaseService     *databaseservice.Service
	DatabaseBackups     databaseservice.BackupStore
	HostMeta            *hostmeta.Service
	Plugins             *plugin.Service
	Deployment          *deploymentv8service.Service
	AppCenter           *appcenterv8service.Service
	Automation          *automation.Service
	MCPRegistry         *mcp.Registry
	MCP                 *mcp.Gateway
	// V8Only disables externally reachable pre-V8 panel API routes. Tests and
	// embedded callers can leave it false while the production panel enables it.
	V8Only bool
}

type monitoringCollector interface {
	Collect(context.Context, hosts.User, string) (monitoring.Sample, error)
}

type appCenterDockerAdapter struct{ service *dockerv8service.Service }

type appCenterDataAdapter struct {
	workspace *deploymentruntime.AgentFileWorkspace
}

func (a *appCenterDataAdapter) RemoveData(ctx context.Context, actor hosts.User, hostID, path string) error {
	if a == nil || a.workspace == nil {
		return deploymentruntime.ErrExecutorUnavailable
	}
	return a.workspace.RemoveTree(ctx, actor, hostID, path)
}

func (a *appCenterDockerAdapter) Snapshot(ctx context.Context, actor hosts.User, hostID string) (appcenterv8service.DockerSnapshot, error) {
	if a == nil || a.service == nil {
		return appcenterv8service.DockerSnapshot{}, dockerservice.ErrUnavailable
	}
	snapshot, err := a.service.Snapshot(ctx, actor, hostID)
	if err != nil {
		return appcenterv8service.DockerSnapshot{}, err
	}
	result := appcenterv8service.DockerSnapshot{Containers: make([]appcenterv8service.DockerContainer, 0, len(snapshot.Containers))}
	for _, container := range snapshot.Containers {
		result.Containers = append(result.Containers, appcenterv8service.DockerContainer{Name: container.Name, Ports: container.Ports})
	}
	return result, nil
}

func (a *appCenterDockerAdapter) Logs(ctx context.Context, actor hosts.User, hostID, containerID string, tail int) ([]string, error) {
	if a == nil || a.service == nil {
		return nil, dockerservice.ErrUnavailable
	}
	return a.service.Logs(ctx, actor, hostID, containerID, tail)
}

func (a *appCenterDockerAdapter) Action(ctx context.Context, actor hosts.User, hostID string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if a == nil || a.service == nil {
		return protocol.DockerResponse{}, dockerservice.ErrUnavailable
	}
	return a.service.Action(ctx, actor, hostID, request)
}

type Server struct {
	services               Services
	mux                    *http.ServeMux
	monitorShell           *template.Template
	terminalShell          *template.Template
	filesShell             *template.Template
	desktopShell           *template.Template
	legacyShell            *template.Template
	serversPage            *template.Template
	uploadShell            *template.Template
	uploadUnavailableShell *template.Template
	dashboardShell         *template.Template
	operationsShell        *template.Template
	softwareShell          *template.Template
	alertsShell            *template.Template
	settingsShell          *template.Template
	auditShell             *template.Template
	taskCenterShell        *template.Template
	systemLogsShell        *template.Template
	healthChecksShell      *template.Template
	backupsShell           *template.Template
	licenseShell           *template.Template
	dockerShell            *template.Template
	linuxToolsShell        *template.Template
	appCenterShell         *template.Template
	websiteShell           *template.Template
	pluginsShell           *template.Template
	hostGroupsShell        *template.Template
	automationShell        *template.Template
	diagnosticsShell       *template.Template
	updatesShell           *template.Template
	staticFS               fs.FS
	legacyFS               fs.FS
	runtimeMeta            runtimecontract.Metadata
	runtimeEvents          *runtimecontract.Broker
	runtimeShutdown        chan struct{}
	runtimeShutdownOnce    sync.Once
	frontendManifestOK     bool
	v8Gateway              *v8server.Gateway
	v8WSRateLimit          *v8server.RateLimiter
	v8AgentRateLimit       *v8server.RateLimiter
	notificationMu         sync.RWMutex
	notificationRead       map[string]bool
}

func NewServer(services Services) *Server {
	appTemplates := appcenter.NewOfficialTemplateRepository()
	var appInstances appcenter.InstanceRepository = appcenter.NewMemoryInstanceRepository()
	var appVault appcenter.SecretVault = appcenter.NewMemorySecretVault()
	if services.Database != nil {
		appInstances = appcenter.NewSQLiteInstanceRepository(services.Database)
		// A durable database without the configured encryption resolver must
		// fail closed for secret-bearing templates; never silently downgrade to
		// an in-memory vault that loses credentials on restart.
		appVault = nil
		if services.Credentials != nil {
			appVault = appcenter.NewSQLiteSecretVault(services.Database, services.Credentials)
		}
	}
	if services.AppCenter == nil {
		services.AppCenter = appcenterv8service.NewService(appTemplates, appInstances, appVault, services.Hosts, nil, nil, services.Audit)
	}
	fileWorkspace := &deploymentruntime.AgentFileWorkspace{Sessions: services.AgentSessions, Tunnel: services.AgentTunnel}
	if services.HostMeta == nil {
		services.HostMeta = hostmeta.NewService(services.Database)
	}
	if services.Plugins == nil {
		services.Plugins = plugin.NewService(services.Database)
	}
	if services.Deployment == nil {
		var native software.Executor
		if services.Software != nil {
			native = services.Software.Executor
		}
		var store deploymentruntime.Store = deploymentruntime.NewMemoryStore()
		if services.Database != nil {
			store = deploymentruntime.NewSQLiteStore(services.Database)
		}
		composeRoots := append([]string(nil), services.DockerComposeRoots...)
		if len(composeRoots) == 0 {
			composeRoots = append([]string(nil), dockerservice.DefaultComposeRoots...)
		}
		runtime := deploymentruntime.NewService(services.Hosts, services.Plugins, store, deploymentruntime.AgentEnvironmentDetector{Agents: services.Agents, Docker: services.DockerController}, &deploymentruntime.AgentExecutor{Native: native, Operations: services.Operations, Docker: services.DockerController, Files: fileWorkspace, ComposeRoots: composeRoots, ComposeProvider: services.AppCenter}, services.Audit)
		services.Deployment = deploymentv8service.NewService(runtime)
		go func() {
			_, _ = runtime.RecoverInterrupted(context.Background(), hosts.User{ID: "system", Role: "admin"})
		}()
	}
	if services.AppCenter.Deployment == nil {
		services.AppCenter.Deployment = services.Deployment
	}
	if services.AppCenter.Docker == nil {
		services.AppCenter.Docker = &appCenterDockerAdapter{service: dockerv8service.NewService(services.DockerController, services.Hosts)}
	}
	if services.AppCenter.Data == nil {
		services.AppCenter.Data = &appCenterDataAdapter{workspace: fileWorkspace}
	}
	if services.Automation == nil {
		if services.Database != nil {
			services.Automation = automation.NewService(automation.NewSQLiteStore(services.Database))
		} else {
			services.Automation = automation.NewService(automation.NewMemoryStore())
		}
	}
	if services.AIKnowledge == nil {
		if services.Database != nil {
			services.AIKnowledge = aiops.NewKnowledgeStoreDB(services.Database)
		} else {
			services.AIKnowledge = aiops.NewKnowledgeStore()
		}
	}
	if services.BackupPolicies == nil {
		services.BackupPolicies = backup.NewPolicyStore(services.Database)
	}
	if services.BackupCenter == nil {
		backupRoot := strings.TrimSpace(os.Getenv("PANEL_V8_BACKUP_DIR"))
		if backupRoot == "" {
			backupRoot = filepath.Join("data", "v8-backups")
		}
		var backupRepository backupcenter.Repository
		if services.Database != nil {
			backupRepository = backupcenter.NewSQLiteRepository(services.Database, backupRoot)
		} else {
			backupRepository = backupcenter.NewMemoryRepository(backupRoot)
		}
		// Never use the legacy UI root as a blanket source root: in the normal
		// process it is the repository root and would make arbitrary files
		// eligible for archiving. V8.8 local sources are restricted to the
		// configured artifact directory and the persistent data directory.
		allowedRoots := []string{backupRoot, filepath.Join("data")}
		if legacyRoot := strings.TrimSpace(services.LegacyRoot); legacyRoot != "" && legacyRoot != "." {
			allowedRoots = append(allowedRoots, legacyRoot)
		}
		services.BackupCenter = backupcenter.NewService(backupRepository, backupRoot, allowedRoots, services.TaskCenter)
	}
	// Backup resources are host-scoped even when the browser route only
	// requires authentication. Keep the authorization check in the service so
	// downloads, retries and background restore workers cannot bypass it.
	services.BackupCenter.SetHostAccess(services.Hosts)
	if services.BackupCenter.DatabaseExecutor == nil {
		services.BackupCenter.DatabaseExecutor = backupcenter.NewRemoteDatabaseExecutor(backupcenter.RemoteDatabaseExecutorOptions{
			Hosts: services.Hosts, Agents: services.Agents, Credentials: services.Credentials,
			Direct: remote.NewDirectResolver(services.Hosts, services.Credentials), SSH: services.SSH,
			HostKey: services.HostKey, Sessions: services.AgentSessions, Tunnel: services.AgentTunnel,
		})
	}
	if services.BackupCenter.ApplicationExecutor == nil {
		services.BackupCenter.ApplicationExecutor = backupcenter.NewRemoteApplicationExecutor(backupcenter.RemoteApplicationExecutorOptions{
			Applications: services.AppCenter, Files: fileWorkspace, Config: services.AppCenter,
			Health: services.AppCenter, Quiescer: services.AppCenter,
		})
	}
	services.BackupCenter.Audit = services.Audit
	if services.TaskCenter != nil && services.Database != nil {
		go func() {
			if _, err := services.TaskCenter.RecoverInterrupted(context.Background()); err != nil {
				log.Printf("task center recovery failed: %v", err)
			}
		}()
	}
	if services.MCPRegistry == nil {
		services.MCPRegistry = mcp.NewRegistry(services.Database)
		if err := services.MCPRegistry.Register(mcp.NewLinuxConnector(services.Operations)); err != nil {
			services.MCPRegistry.RecordInitializationError(err)
		}
		if err := services.MCPRegistry.Register(mcp.NewDockerConnector(services.Docker, services.DockerController)); err != nil {
			services.MCPRegistry.RecordInitializationError(err)
		}
		if err := services.MCPRegistry.Register(mcp.NewMutatingConnector(newStructuredMutationRunner(services, fileWorkspace))); err != nil {
			services.MCPRegistry.RecordInitializationError(err)
		}
	}
	if services.MCP == nil {
		services.MCP = mcp.NewGateway(services.MCPRegistry, services.Hosts, services.Audit)
	}
	if services.AI != nil && services.MCPRegistry != nil && services.MCP != nil {
		services.AI.SetMCPBridge(ai.MCPBridge{
			Tools: func(ctx context.Context) []ai.MCPTool {
				definitions := services.MCPRegistry.Tools(ctx)
				result := make([]ai.MCPTool, 0, len(definitions))
				for _, definition := range definitions {
					result = append(result, ai.MCPTool{Name: definition.Name, Description: definition.Description, Parameters: definition.InputSchema, ReadOnly: definition.ReadOnly, Risk: definition.Risk, Confirmation: definition.Confirmation})
				}
				return result
			},
			Invoke: func(ctx context.Context, userID, role, hostID, tool string, arguments map[string]any) (any, error) {
				return services.MCP.Invoke(ctx, mcp.User{ID: userID, Role: role}, hostID, tool, arguments)
			},
		})
	}
	staticFS := services.StaticFS
	if staticFS != nil {
		if sub, err := fs.Sub(staticFS, "static"); err == nil {
			staticFS = sub
		}
	}
	frontendHash := ""
	if staticFS != nil {
		frontendHash, _ = runtimecontract.HashFrontendFS(staticFS)
	} else {
		frontendHash = runtimecontract.HashFrontendDirectory(services.StaticDir)
	}
	schemaVersion := runtimecontract.CurrentSchemaVersion
	if services.Database != nil {
		_ = services.Database.QueryRow(`SELECT version FROM schema_version LIMIT 1`).Scan(&schemaVersion)
	}
	meta := runtimecontract.NewMetadata(frontendHash, feature.Hash(), schemaVersion)
	meta.ProviderCapabilityHash = ai.EmptyProviderCapabilityContractHash()
	if services.AI != nil {
		meta.ProviderCapabilityHash = services.AI.ProviderCapabilityContractHash(context.Background())
	}
	manifestFS := staticFS
	if manifestFS == nil && strings.TrimSpace(services.StaticDir) != "" {
		manifestFS = os.DirFS(services.StaticDir)
	}
	layout := strings.ReplaceAll(productionLayout, "__PANEL_VERSION__", meta.ServerVersion)
	// V8 production pages use the React bundle; keep the legacy shell's
	// host runtime out of the generated document so it cannot issue V4/V7
	// requests before the application mounts.
	layout = strings.Replace(layout, "{{.Scripts}}", `<script src="/static/generated/v8-hosts-api.js?v=__PANEL_VERSION__"></script><script src="/static/js/v8-hosts-runtime.js?v=__PANEL_VERSION__"></script>{{.Scripts}}`, 1)
	layout = strings.ReplaceAll(layout, "__PANEL_VERSION__", meta.ServerVersion)
	operationsContent := strings.Replace(productionOperationsContent, "</nav><section", "</nav><div class=\"inline-actions\" data-v5-management-centers><span class=\"connection-note\">Linux 管理中心：</span><a class=\"btn btn-secondary btn-sm\" href=\"/cron\">计划任务</a><a class=\"btn btn-secondary btn-sm\" href=\"/network\">网络</a><a class=\"btn btn-secondary btn-sm\" href=\"/security\">安全</a><a class=\"btn btn-secondary btn-sm\" href=\"/database\">数据库</a><a class=\"btn btn-secondary btn-sm\" href=\"/websites\">网站</a><a class=\"btn btn-secondary btn-sm\" href=\"/apps\">应用中心</a><a class=\"btn btn-secondary btn-sm\" href=\"/plugins\">插件</a><a class=\"btn btn-secondary btn-sm\" href=\"/host-groups\">分组标签</a><a class=\"btn btn-secondary btn-sm\" href=\"/diagnostics\">面板诊断</a><a class=\"btn btn-secondary btn-sm\" href=\"/updates\">更新中心</a></div><section", 1)
	server := &Server{services: services, mux: http.NewServeMux(), staticFS: staticFS, legacyFS: services.LegacyFS, runtimeMeta: meta, runtimeEvents: runtimecontract.NewBroker(), runtimeShutdown: make(chan struct{}), notificationRead: map[string]bool{}, v8WSRateLimit: v8server.NewRateLimiter(120, time.Minute), v8AgentRateLimit: v8server.NewRateLimiter(240, time.Minute), frontendManifestOK: validateFrontendManifest(manifestFS, meta), monitorShell: template.Must(template.New("monitor").Parse(monitoringTemplatePhase21Fixed)), terminalShell: template.Must(template.New("terminal").Parse(terminalTemplateClean)), filesShell: template.Must(template.New("files").Parse(filesTemplate)), desktopShell: template.Must(template.New("desktop").Parse(productionRemoteDesktopContent)), legacyShell: template.Must(template.New("production-layout").Parse(layout)), serversPage: template.Must(template.New("production-servers").Parse(productionServersContentV2)), uploadShell: template.Must(template.New("production-upload").Parse(productionUploadContent)), uploadUnavailableShell: template.Must(template.New("production-upload-unavailable").Parse(productionUploadUnavailableContent)), dashboardShell: template.Must(template.New("production-dashboard").Parse(v81DashboardTemplate())), operationsShell: template.Must(template.New("production-operations").Parse(operationsContent)), softwareShell: template.Must(template.New("production-software").Parse(productionSoftwareContent)), alertsShell: template.Must(template.New("production-alerts").Parse(productionAlertsContent)), settingsShell: template.Must(template.New("production-settings").Parse(productionSettingsContent)), auditShell: template.Must(template.New("production-audit").Parse(productionAuditContent)), taskCenterShell: template.Must(template.New("production-task-center").Parse(productionTaskCenterContent)), systemLogsShell: template.Must(template.New("production-system-logs").Parse(productionSystemLogsContent)), healthChecksShell: template.Must(template.New("production-health-checks").Parse(productionHealthChecksContent)), backupsShell: template.Must(template.New("production-backups").Parse(productionBackupsContent)), licenseShell: template.Must(template.New("production-license").Parse(productionLicenseContent)), dockerShell: template.Must(template.New("production-docker").Parse(productionDockerContent)), linuxToolsShell: template.Must(template.New("production-linux-tools").Parse(productionLinuxToolsContent)), appCenterShell: template.Must(template.New("production-app-center").Parse(productionAppCenterContent)), websiteShell: template.Must(template.New("production-website").Parse(productionWebsiteContent)), pluginsShell: template.Must(template.New("production-plugins").Parse(productionPluginsContent)), hostGroupsShell: template.Must(template.New("production-host-groups").Parse(productionHostGroupsContent)), automationShell: template.Must(template.New("production-automation").Parse(productionAutomationContent)), diagnosticsShell: template.Must(template.New("production-diagnostics").Parse(productionDiagnosticsContent)), updatesShell: template.Must(template.New("production-updates").Parse(productionUpdatesContent))}
	server.routes()
	server.v8Gateway = server.newV8Gateway()
	return server
}

func (s *Server) newV8Gateway() *v8server.Gateway {
	var authenticate v8server.Authenticator
	if s.services.Auth != nil {
		authenticate = func(ctx context.Context, request *http.Request) (v8server.Principal, error) {
			cookie, err := request.Cookie(sessionCookie)
			if err != nil {
				return v8server.Principal{}, err
			}
			user, err := s.services.Auth.CurrentUser(ctx, cookie.Value)
			if err != nil {
				return v8server.Principal{}, err
			}
			return v8server.Principal{ID: user.ID, Username: user.Username, Role: user.Role}, nil
		}
	}
	authorize := func(ctx context.Context, principal v8server.Principal, request *http.Request) error {
		path := request.URL.Path
		actor := hosts.User{ID: principal.ID, Role: principal.Role}
		permission, covered := v8RoutePermission(path, request.Method)
		if !covered {
			return errors.New("V8 route permission is not configured")
		}
		switch permission {
		case "authenticated":
			return nil
		case "admin":
			if principal.Role != "admin" {
				return errors.New("admin access required")
			}
			return nil
		case "host-access":
			if s.services.Hosts == nil {
				return errors.New("host permission is unavailable")
			}
			hostID := v8RequestHostID(request)
			if hostID != "" {
				request.Header.Set("X-V8-Host-ID", hostID)
			}
			if hostID == "" {
				return errors.New("host id is required")
			}
			_, err := s.services.Hosts.AuthorizeHost(actor, hostID)
			return err
		default:
			return errors.New("V8 route permission is not configured")
		}
	}
	auditRequest := func(ctx context.Context, principal v8server.Principal, request *http.Request, status int) {
		if s.services.Audit == nil {
			return
		}
		hostID := ""
		if strings.HasPrefix(request.URL.Path, "/api/v8/hosts/") || strings.HasPrefix(request.URL.Path, "/api/v8/software/") || request.URL.Path == "/api/v8/ai/diagnostics" || request.URL.Path == "/api/v8/mcp/invoke" {
			hostID = v8RequestHostID(request)
		}
		if hostID == "" {
			hostID = strings.TrimSpace(request.Header.Get("X-V8-Host-ID"))
		}
		outcome := "success"
		if status >= http.StatusBadRequest {
			outcome = "failed"
		}
		s.recordAudit(ctx, auth.User{ID: principal.ID, Username: principal.Username, Role: principal.Role}, "api.v8.request", hostID, request.URL.Path, outcome, request.Method+" "+request.URL.Path)
	}
	var legacyFallback http.Handler
	if !s.services.V8Only {
		legacyFallback = s.mux
	}
	gateway := v8server.NewGateway(v8server.Config{
		Legacy:              legacyFallback,
		Authenticate:        authenticate,
		Authorize:           authorize,
		Audit:               auditRequest,
		APIContractHash:     contract.Hash(),
		APIVersion:          "v8",
		APIVersionHash:      runtimecontract.APIVersionHash(),
		RateLimit:           v8server.NewRateLimiter(120, time.Minute),
		TrustContractHeader: true,
	})
	service := hostservice.NewHostService(hostrepository.NewAccessAdapter(s.services.Hosts), s.services.HostManager)
	if s.services.Credentials != nil {
		service.SetCredentialResolver(s.services.Credentials)
	}
	service.SetAudit(func(ctx context.Context, actor hosts.User, action, target, outcome, message string) {
		s.recordAudit(ctx, auth.User{ID: actor.ID, Role: actor.Role}, action, target, target, outcome, message)
	})
	v8api.RegisterHostRoutes(gateway.API(), v8api.NewHostHandler(service, agentv8service.NewService(s.services.Hosts, s.services.Agents, s.services.Inventory, agentv8service.Options{Operations: s.services.Operations, Monitor: s.services.Monitor, Software: s.services.Software, Audit: s.services.Audit})))
	v8api.RegisterHostOperationRoutes(gateway.API(), v8api.NewHostOperationHandler(s.services.Operations))
	v8api.RegisterMonitoringRoutes(gateway.API(), v8api.NewMonitoringHandler(s.services.Hosts, s.services.Monitor))
	v8api.RegisterDashboardRoutes(gateway.API(), v8api.NewDashboardHandler(dashboardv8service.NewService(s.services.Dashboard)))
	v8api.RegisterDockerRoutes(gateway.API(), v8api.NewDockerHandler(dockerv8service.NewService(s.services.DockerController, s.services.Hosts)))
	mcpService := mcpv8service.NewService(s.services.MCPRegistry, s.services.MCP)
	v8api.RegisterMCPRoutes(gateway.API(), v8api.NewMCPHandler(mcpService))
	v8api.RegisterPluginRoutes(gateway.API(), v8api.NewPluginHandler(pluginv8service.NewService(s.services.Plugins, mcpService, s.services.Audit)))
	v8api.RegisterDeploymentRoutes(gateway.API(), v8api.NewDeploymentHandler(s.services.Deployment))
	v8api.RegisterAppCenterRoutes(gateway.API(), v8api.NewAppCenterHandler(s.services.AppCenter))
	v8api.RegisterBackupRoutes(gateway.API(), v8api.NewBackupHandler(s.services.BackupCenter))
	v8api.RegisterCredentialRoutes(gateway.API(), v8api.NewCredentialHandler(s.services.Credentials))
	var aiProviders interface {
		List(context.Context) []ai.ProviderPublic
		Get(context.Context, string) (ai.ProviderPublic, bool)
		Save(context.Context, string, ai.ProviderInput) (ai.ProviderPublic, error)
		Delete(context.Context, string) error
		Test(context.Context, string) error
	}
	if s.services.AI != nil {
		aiProviders = s.services.AI.ProviderStore()
	}
	v8api.RegisterAIRoutes(gateway.API(), v8api.NewAIHandler(aiv8service.NewService(s.services.AI, aiProviders, s.services.Hosts, s.services.Audit)))
	v8api.RegisterSessionRoutes(gateway.API(), v8api.NewSessionHandler())
	v8api.RegisterWorkflowRoutes(gateway.API(), v8api.NewWorkflowHandler(s.services.TaskCenter, s.services.Transfers, s.services.TransferCoordinator, s.services.Auth, s.services.Hosts, s.services.Audit, s.services.Settings))
	v8api.RegisterSoftwareRoutes(gateway.API(), v8api.NewSoftwareHandler(s.services.Software))
	v8api.RegisterDatabaseRoutes(gateway.API(), v8api.NewDatabaseHandler(s.services.DatabaseService, s.services.Credentials, s.services.DatabaseBackups, s.services.TaskCenter))
	// Runtime metadata is part of the protected V8 surface. Keeping it behind
	// the same gateway ensures the frontend never needs an unversioned endpoint.
	gateway.API().GET("/runtime", func(c *gin.Context) { s.runtimeAPI(c.Writer, c.Request) })
	gateway.API().GET("/runtime/events", func(c *gin.Context) { s.runtimeEventsAPI(c.Writer, c.Request) })
	// Agent enrollment and bootstrap are protected V8 operations too. Register
	// them on the gateway rather than relying on the legacy mux registration;
	// otherwise the V8-only router would return a misleading 404.
	gateway.API().POST("/agent/enrollment-token", func(c *gin.Context) { s.agentEnrollmentToken(c.Writer, c.Request) })
	gateway.API().GET("/agent/windows/bootstrap.ps1", func(c *gin.Context) { s.windowsBootstrapScript(c.Writer, c.Request) })
	return gateway
}

// v8RoutePermission is the single Gateway policy table. It is intentionally
// independent from Gin route registration so the contract coverage test can
// verify every generated V8 route is fail-closed and authorized.
func v8RoutePermission(path, method string) (string, bool) {
	if path == "/api/v8/tasks" && method == http.MethodGet || path == "/api/v8/audit" && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/api/v8/tasks/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/tasks/"), "/")
		if len(parts) == 1 && method == http.MethodGet || len(parts) == 2 && parts[1] == "logs" && method == http.MethodGet || len(parts) == 2 && (parts[1] == "cancel" || parts[1] == "retry") && method == http.MethodPost {
			return "authenticated", parts[0] != ""
		}
	}
	if path == "/api/v8/transfers" && (method == http.MethodGet || method == http.MethodPost) {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/api/v8/transfers/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/transfers/"), "/")
		if len(parts) == 1 && method == http.MethodGet || len(parts) == 2 && (parts[1] == "start" || parts[1] == "resume" || parts[1] == "cancel") && method == http.MethodPost {
			return "authenticated", parts[0] != ""
		}
	}
	if path == "/api/v8/users" {
		if method == http.MethodGet || method == http.MethodPost {
			return "admin", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/users/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/users/"), "/")
		if len(parts) == 1 && (method == http.MethodPut || method == http.MethodDelete) || len(parts) == 2 && parts[1] == "password" && method == http.MethodPut || len(parts) == 2 && parts[1] == "hosts" && (method == http.MethodGet || method == http.MethodPost) || len(parts) == 3 && parts[1] == "hosts" && method == http.MethodDelete {
			return "admin", parts[0] != ""
		}
	}
	if path == "/api/v8/settings/panel" && (method == http.MethodGet || method == http.MethodPut) {
		return "admin", true
	}
	if path == "/api/v8/features" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/software/catalog" && method == http.MethodGet || path == "/api/v8/software/tasks" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/software/tasks" && method == http.MethodPost || path == "/api/v8/software/installed" && method == http.MethodGet || path == "/api/v8/software/preflight" && method == http.MethodPost {
		return "host-access", true
	}
	if strings.HasPrefix(path, "/api/v8/software/tasks/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/software/tasks/"), "/")
		if len(parts) == 1 && method == http.MethodGet || len(parts) == 2 && parts[1] == "logs" && method == http.MethodGet || len(parts) == 2 && parts[1] == "events" && method == http.MethodGet || len(parts) == 2 && (parts[1] == "start" || parts[1] == "cancel") && method == http.MethodPost {
			return "authenticated", parts[0] != ""
		}
	}
	if permission, covered := v8DatabaseRoutePermission(path, method); covered {
		return permission, true
	}
	if path == "/api/v8/session" && method == http.MethodGet {
		return "authenticated", true
	}
	if (path == "/api/v8/runtime" || path == "/api/v8/runtime/events") && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/agent/enrollment-token" && method == http.MethodPost {
		return "admin", true
	}
	if path == "/api/v8/agent/windows/bootstrap.ps1" && method == http.MethodGet {
		return "admin", true
	}
	if path == "/api/v8/credentials" && method == http.MethodGet {
		return "admin", true
	}
	if path == "/api/v8/dashboard/operations" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/backups" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/backups/artifacts" && (method == http.MethodGet || method == http.MethodPost) {
		return "authenticated", true
	}
	if path == "/api/v8/backups/preflight" && method == http.MethodPost {
		return "authenticated", true
	}
	if path == "/api/v8/backups/plans" && method == http.MethodPost {
		return "authenticated", true
	}
	if path == "/api/v8/backups/restore-plans" && method == http.MethodPost {
		return "authenticated", true
	}
	if path == "/api/v8/backups/policies" && (method == http.MethodGet || method == http.MethodPost) {
		return "authenticated", true
	}
	if path == "/api/v8/backups/storage" && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/api/v8/backups/artifacts/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/backups/artifacts/"), "/")
		if len(parts) == 1 && (method == http.MethodGet || method == http.MethodDelete) {
			return "authenticated", true
		}
		if len(parts) == 2 && (parts[1] == "verify" || parts[1] == "restore") && method == http.MethodPost {
			return "authenticated", true
		}
		if len(parts) == 2 && parts[1] == "download" && method == http.MethodGet {
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/backups/restores/") && method == http.MethodGet {
		if strings.TrimPrefix(path, "/api/v8/backups/restores/") != "" && !strings.Contains(strings.TrimPrefix(path, "/api/v8/backups/restores/"), "/") {
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/backups/tasks/") && method == http.MethodPost {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/backups/tasks/"), "/")
		if len(parts) == 2 && (parts[1] == "cancel" || parts[1] == "retry") {
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/backups/restores/") && method == http.MethodPost {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/backups/restores/"), "/")
		if len(parts) == 2 && (parts[1] == "cancel" || parts[1] == "retry" || parts[1] == "rollback") {
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/backups/policies/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/backups/policies/"), "/")
		if len(parts) == 1 && (method == http.MethodPatch || method == http.MethodDelete) {
			return "authenticated", true
		}
		if len(parts) == 2 && (parts[1] == "enable" || parts[1] == "disable") && method == http.MethodPost {
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/apps") {
		switch {
		case path == "/api/v8/apps" && method == http.MethodGet:
			return "authenticated", true
		case strings.HasPrefix(path, "/api/v8/apps/templates/") && method == http.MethodGet:
			return "authenticated", true
		case path == "/api/v8/apps/preflight" && method == http.MethodPost:
			return "authenticated", true
		case path == "/api/v8/apps/install" && method == http.MethodPost:
			return "admin", true
		case path == "/api/v8/apps/instances" && method == http.MethodGet:
			return "authenticated", true
		case strings.HasPrefix(path, "/api/v8/apps/instances/"):
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/apps/instances/"), "/")
			if len(parts) == 1 && method == http.MethodGet {
				return "authenticated", true
			}
			if len(parts) == 2 && parts[1] == "logs" && method == http.MethodGet {
				return "authenticated", true
			}
			if len(parts) == 2 && (parts[1] == "actions" || parts[1] == "config" || parts[1] == "upgrade" || parts[1] == "rollback" || parts[1] == "uninstall") && (method == http.MethodPost || method == http.MethodPatch) {
				return "admin", true
			}
			if len(parts) == 2 && parts[1] == "deployments" && method == http.MethodGet {
				return "authenticated", true
			}
		}
	}
	if path == "/api/v8/hosts" {
		switch method {
		case http.MethodGet:
			return "authenticated", true
		case http.MethodPost:
			return "admin", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/hosts/") {
		suffix := strings.TrimPrefix(path, "/api/v8/hosts/")
		parts := strings.Split(suffix, "/")
		if len(parts) >= 2 {
			switch {
			case len(parts) == 3 && parts[1] == "operations" && method == http.MethodPost:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "docker" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "docker" && method == http.MethodPost:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "docker" && parts[2] == "logs" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "capabilities" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "monitor" && parts[2] == "current" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "monitor" && parts[2] == "history" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "services" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 4 && parts[1] == "services" && parts[3] == "logs" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 4 && parts[1] == "services" && (parts[3] == "restart" || parts[3] == "action") && method == http.MethodPost:
				return "host-access", true
			}
		}
		if len(parts) == 1 {
			switch method {
			case http.MethodGet:
				return "host-access", true
			case http.MethodPatch, http.MethodDelete:
				return "admin", true
			}
		}
	}
	if strings.HasPrefix(path, "/api/v8/ai/") {
		switch path {
		case "/api/v8/ai/chat":
			return "authenticated", method == http.MethodPost
		case "/api/v8/ai/diagnostics":
			return "host-access", method == http.MethodPost
		case "/api/v8/ai/providers":
			if method == http.MethodGet {
				return "authenticated", true
			}
			if method == http.MethodPost {
				return "admin", true
			}
		case "/api/v8/ai/conversations":
			if method == http.MethodGet || method == http.MethodPost {
				return "authenticated", true
			}
		}
		if strings.HasPrefix(path, "/api/v8/ai/conversations/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/ai/conversations/"), "/")
			if len(parts) == 1 && (method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete) {
				return "authenticated", true
			}
		}
		if strings.HasPrefix(path, "/api/v8/ai/providers/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/ai/providers/"), "/")
			switch {
			case len(parts) == 1 && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 1 && (method == http.MethodPatch || method == http.MethodDelete):
				return "admin", true
			case len(parts) == 2 && parts[1] == "capability" && (method == http.MethodGet || method == http.MethodPost):
				return "admin", true
			case len(parts) == 2 && parts[1] == "capability-override" && (method == http.MethodGet || method == http.MethodPost || method == http.MethodDelete):
				return "admin", true
			case len(parts) == 2 && parts[1] == "test" && method == http.MethodPost:
				return "admin", true
			}
		}
	}
	if strings.HasPrefix(path, "/api/v8/mcp/") {
		if path == "/api/v8/mcp/invoke" && method == http.MethodPost {
			return "host-access", true
		}
		if (path == "/api/v8/mcp/contract" || path == "/api/v8/mcp/tools" || path == "/api/v8/mcp/connectors") && method == http.MethodGet {
			return "authenticated", true
		}
		if path == "/api/v8/mcp/connectors" && method == http.MethodPost {
			return "admin", true
		}
		if strings.HasPrefix(path, "/api/v8/mcp/connectors/") && (method == http.MethodPatch || method == http.MethodDelete) {
			return "admin", true
		}
	}
	if path == "/api/v8/plugins" {
		if method == http.MethodGet {
			return "authenticated", true
		}
		if method == http.MethodPost {
			return "admin", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/plugins/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/plugins/"), "/")
		switch {
		case len(parts) == 1 && method == http.MethodGet:
			return "authenticated", true
		case len(parts) == 1 && method == http.MethodDelete:
			return "admin", true
		case len(parts) == 2 && parts[1] == "contract" && method == http.MethodGet:
			return "authenticated", true
		case len(parts) == 2 && parts[1] == "state" && method == http.MethodPatch:
			return "admin", true
		}
	}
	if path == "/api/v8/deployments/catalog" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/deployments" {
		if method == http.MethodGet {
			return "authenticated", true
		}
		if method == http.MethodPost {
			return "admin", true
		}
	}
	if path == "/api/v8/deployments/plan" && method == http.MethodPost {
		return "host-access", true
	}
	if strings.HasPrefix(path, "/api/v8/deployments/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/deployments/"), "/")
		switch {
		case len(parts) == 1 && method == http.MethodGet:
			return "authenticated", true
		case len(parts) == 2 && parts[1] == "logs" && method == http.MethodGet:
			return "authenticated", true
		case len(parts) == 2 && (parts[1] == "start" || parts[1] == "rollback" || parts[1] == "cancel" || parts[1] == "retry") && method == http.MethodPost:
			return "admin", true
		}
	}
	return "", false
}

// v8DatabaseRoutePermission mirrors the generated database contract exactly.
// Keep unknown database paths fail-closed; a broad prefix check would allow a
// future typo or unsupported verb to bypass the gateway policy table.
func v8DatabaseRoutePermission(path, method string) (string, bool) {
	const prefix = "/api/v8/hosts/"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	parts := strings.Split(strings.TrimPrefix(path, prefix), "/")
	if len(parts) < 3 || parts[0] == "" || parts[1] != "database" {
		return "", false
	}
	nonEmpty := func(value string) bool { return strings.TrimSpace(value) != "" }
	switch {
	case len(parts) == 3 && parts[2] == "databases" && (method == http.MethodGet || method == http.MethodPost):
		return "host-access", true
	case len(parts) == 4 && parts[2] == "databases" && method == http.MethodDelete && nonEmpty(parts[3]):
		return "host-access", true
	case len(parts) == 3 && parts[2] == "users" && (method == http.MethodGet || method == http.MethodPost):
		return "host-access", true
	case len(parts) == 4 && parts[2] == "users" && method == http.MethodDelete && nonEmpty(parts[3]):
		return "host-access", true
	case len(parts) == 5 && parts[2] == "users" && nonEmpty(parts[3]) && parts[4] == "password" && method == http.MethodPut:
		return "host-access", true
	case len(parts) == 5 && parts[2] == "users" && nonEmpty(parts[3]) && parts[4] == "permissions" && (method == http.MethodGet || method == http.MethodPost):
		return "host-access", true
	case len(parts) == 3 && parts[2] == "backup" && method == http.MethodPost:
		return "host-access", true
	case len(parts) == 3 && parts[2] == "restore" && method == http.MethodPost:
		return "host-access", true
	case len(parts) == 3 && parts[2] == "backups" && method == http.MethodGet:
		return "host-access", true
	case len(parts) == 5 && parts[2] == "backups" && nonEmpty(parts[3]) && parts[4] == "download" && method == http.MethodGet:
		return "host-access", true
	case len(parts) == 4 && parts[2] == "backups" && nonEmpty(parts[3]) && method == http.MethodDelete:
		return "host-access", true
	default:
		return "", false
	}
}

func v8HostID(path string) string {
	const prefix = "/api/v8/hosts/"
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	remainder := strings.Trim(strings.TrimPrefix(path, prefix), "/")
	if remainder == "" {
		return ""
	}
	return strings.Split(remainder, "/")[0]
}

// v8RequestHostID resolves the host scope in the same order used by the
// generated V8 clients: resource paths first, then a GET query parameter or
// a JSON body for operations that carry hostId in their payload. Reading the
// body is bounded and restores it so the typed handler can decode it again.
func v8RequestHostID(request *http.Request) string {
	if request == nil {
		return ""
	}
	if hostID := v8HostID(request.URL.Path); hostID != "" {
		return hostID
	}
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		if hostID := v8BodyHostID(request); hostID != "" {
			return hostID
		}
	}
	return strings.TrimSpace(request.URL.Query().Get("hostId"))
}

func v8BodyHostID(request *http.Request) string {
	if request == nil || request.Body == nil {
		return ""
	}
	payload, err := io.ReadAll(io.LimitReader(request.Body, 1<<20))
	if err != nil {
		return ""
	}
	_ = request.Body.Close()
	request.Body = io.NopCloser(bytes.NewReader(payload))
	var input struct {
		HostID string `json:"hostId"`
	}
	if json.Unmarshal(payload, &input) != nil {
		return ""
	}
	return strings.TrimSpace(input.HostID)
}

func (s *Server) currentMCPContractHash() string {
	if s != nil && s.services.MCPRegistry != nil {
		return s.services.MCPRegistry.ContractHash()
	}
	if s != nil {
		return s.runtimeMeta.MCPContractHash
	}
	return ""
}

func (s *Server) currentProviderCapabilityHash() string {
	if s != nil && s.services.AI != nil {
		return s.services.AI.ProviderCapabilityContractHash(context.Background())
	}
	if s != nil {
		return s.runtimeMeta.ProviderCapabilityHash
	}
	return ""
}

func (s *Server) currentRuntimeMetadata() runtimecontract.Metadata {
	meta := s.runtimeMeta
	meta.MCPContractHash = s.currentMCPContractHash()
	meta.ProviderCapabilityHash = s.currentProviderCapabilityHash()
	return meta
}

// ValidateLegacyRoot checks the small, intentionally scoped visual asset
// bundle used by the production shell. The shell still references these
// legacy-compatible CSS paths, so a release without them would start
// successfully but render as unstyled HTML.
func ValidateLegacyRoot(root string) error {
	if strings.TrimSpace(root) == "" {
		return errors.New("legacy UI root is empty")
	}
	info, err := os.Stat(root)
	if err != nil {
		return fmt.Errorf("legacy UI root: %w", err)
	}
	if !info.IsDir() {
		return errors.New("legacy UI root is not a directory")
	}
	for _, name := range []string{"styles.css", "v3.css"} {
		asset := filepath.Join(root, "css", name)
		assetInfo, err := os.Stat(asset)
		if err != nil {
			return fmt.Errorf("legacy UI asset %s: %w", name, err)
		}
		if !assetInfo.Mode().IsRegular() {
			return fmt.Errorf("legacy UI asset %s is not a regular file", name)
		}
	}
	return nil
}

func (s *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	s.setRuntimeHeaders(writer)
	if s.services.V8Only {
		if target, ok := v8PageAlias(request.URL.Path); ok && (request.Method == http.MethodGet || request.Method == http.MethodHead) {
			if request.URL.RawQuery != "" {
				target += "?" + request.URL.RawQuery
			}
			http.Redirect(writer, request, target, http.StatusTemporaryRedirect)
			return
		}
	}
	if s.services.V8Only && isDeprecatedPanelRoute(request.URL.Path) {
		// V8 is the only supported runtime. Retired transports are deliberately
		// indistinguishable from unknown routes so clients cannot keep probing or
		// infer a compatibility surface from a retirement response.
		http.NotFound(writer, request)
		return
	}
	if s.services.V8Only && isDeprecatedStaticAsset(request.URL.Path) {
		http.NotFound(writer, request)
		return
	}
	if s.v8Gateway != nil {
		s.v8Gateway.ServeHTTP(writer, request)
		return
	}
	s.mux.ServeHTTP(writer, request)
}

// v8WebSocketGuard is the HTTP-side admission boundary for the three V8
// browser sockets. Their upgraded connection cannot traverse Gin middleware,
// so authentication, host authorization, request identity, rate limiting and
// audit admission are enforced before the protocol-specific handler runs.
func (s *Server) v8WebSocketGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || !strings.EqualFold(strings.TrimSpace(request.Header.Get("Upgrade")), "websocket") {
			writer.Header().Set("Allow", http.MethodGet)
			writeAPIError(writer, http.StatusUpgradeRequired, "V8 WebSocket upgrade required")
			return
		}
		requestID := strings.TrimSpace(request.Header.Get("X-Request-ID"))
		if requestID == "" {
			requestID = uuid.NewString()
		}
		writer.Header().Set("X-Request-ID", requestID)
		writer.Header().Set("X-API-Version", "v8")
		writer.Header().Set("X-API-Version-Hash", runtimecontract.APIVersionHash())
		writer.Header().Set("X-API-Contract-Hash", contract.Hash())
		if s.v8WSRateLimit != nil && !s.v8WSRateLimit.Allow(request) {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(http.StatusTooManyRequests)
			_, _ = writer.Write([]byte(`{"success":false,"message":"rate limit exceeded"}`))
			return
		}
		if s.services.Auth == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "authentication is unavailable")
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
		if hostID == "" {
			s.recordAudit(request.Context(), user, "ws.v8.connect", hostID, request.URL.Path, "failed", "host id is required")
			writeAPIError(writer, http.StatusBadRequest, "host id is required")
			return
		}
		if s.services.Hosts == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "host authorization is unavailable")
			return
		}
		if _, err = s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID); err != nil {
			s.recordAudit(request.Context(), user, "ws.v8.connect", hostID, request.URL.Path, "failed", "host access denied")
			writeAPIError(writer, http.StatusForbidden, "host access denied")
			return
		}
		s.recordAudit(request.Context(), user, "ws.v8.connect", hostID, request.URL.Path, "success", "V8 WebSocket admitted")
		next.ServeHTTP(writer, request)
	})
}

// v8AgentGuard is the protocol admission boundary for browser-independent
// Agent traffic. Agent credentials remain the handler's authentication
// responsibility, while this guard provides the same bounded request
// correlation, rate limiting, contract negotiation, and fail-closed method
// checks as the browser V8 gateway.
func (s *Server) v8AgentGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost && request.URL.Path != "/agent/v8/tunnel" {
			writer.Header().Set("Allow", http.MethodPost)
			writeAPIError(writer, http.StatusMethodNotAllowed, "V8 Agent method not allowed")
			return
		}
		requestID := strings.TrimSpace(request.Header.Get("X-Request-ID"))
		if requestID == "" {
			requestID = uuid.NewString()
		}
		writer.Header().Set("X-Request-ID", requestID)
		writer.Header().Set("X-API-Version", "v8")
		writer.Header().Set("X-API-Version-Hash", runtimecontract.APIVersionHash())
		writer.Header().Set("X-API-Contract-Hash", contract.Hash())
		if provided := strings.TrimSpace(request.Header.Get("X-API-Contract-Hash")); provided != "" && provided != contract.Hash() {
			writeAPIError(writer, http.StatusConflict, "API contract mismatch")
			return
		}
		if s.v8AgentRateLimit != nil && !s.v8AgentRateLimit.Allow(request) {
			writeAPIError(writer, http.StatusTooManyRequests, "rate limit exceeded")
			return
		}
		next.ServeHTTP(writer, request)
	})
}

func isDeprecatedPanelRoute(path string) bool {
	for _, prefix := range []string{"/api/v4", "/api/v6", "/api/v7", "/api/transfers", "/api/users", "/api/runtime", "/ws/v4", "/agent/v4", "/legacy"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

func isDeprecatedStaticAsset(path string) bool {
	if strings.HasPrefix(path, "/static/react/") {
		return false
	}
	return strings.HasPrefix(path, "/static/js/") || strings.HasPrefix(path, "/static/generated/") || strings.HasPrefix(path, "/static/css/")
}

// v8PageAlias keeps bookmarked pre-V8 page URLs usable without rendering the
// legacy shell. Redirecting to the React application also guarantees the
// page's data requests use generated V8 clients and the global V8 assistant.
func v8PageAlias(path string) (string, bool) {
	if path == "/" || path == "/dashboard" {
		return "/app/", true
	}
	if path == "/servers" {
		return "/app/hosts", true
	}
	if strings.HasPrefix(path, "/hosts/") {
		return "/app" + path, true
	}
	for _, route := range []string{"/search", "/notifications", "/monitor", "/terminal", "/files", "/transfers", "/services", "/processes", "/ports", "/software", "/cron", "/network", "/docker", "/compose", "/websites", "/database", "/backups", "/deployments", "/apps", "/plugins", "/ai", "/diagnostic", "/mcp", "/tasks", "/audit", "/users"} {
		if path == route || strings.HasPrefix(path, route+"/") {
			return "/app" + path, true
		}
	}
	if path == "/settings" || strings.HasPrefix(path, "/settings/") {
		return "/app/settings/general", true
	}
	return "", false
}
func (s *Server) routes() {
	if s.staticFS != nil {
		s.mux.Handle("/static/", http.StripPrefix("/static/", revalidatingFSFileServer(s.staticFS)))
	} else {
		s.mux.Handle("/static/", http.StripPrefix("/static/", revalidatingFileServer(s.services.StaticDir)))
	}
	if !s.services.V8Only {
		if s.legacyFS != nil {
			s.mux.Handle("/legacy/css/", http.StripPrefix("/legacy/css/", revalidatingFSFileServer(s.legacyFS)))
		} else if strings.TrimSpace(s.services.LegacyRoot) != "" {
			// The legacy shell only consumes its CSS. Keep the configurable root
			// from becoming a static project-root or legacy business-code mount.
			prefix := "/legacy/css/"
			directory := filepath.Join(s.services.LegacyRoot, "css")
			s.mux.Handle(prefix, http.StripPrefix(prefix, revalidatingFileServer(directory)))
		}
		// Do not let other legacy-looking paths fall through to the application
		// root handler. This also makes the static boundary explicit to callers.
		s.mux.HandleFunc("/legacy/", http.NotFound)
	}
	s.mux.HandleFunc("/app", s.reactApp)
	s.mux.HandleFunc("/app/", s.reactApp)
	s.mux.HandleFunc("/", s.home)
	s.mux.HandleFunc("/health", s.health)
	s.mux.HandleFunc("/ready", s.ready)
	s.mux.HandleFunc("/login", s.login)
	s.mux.HandleFunc("/logout", s.logout)
	if !s.services.V8Only {
		s.mux.HandleFunc("/api/v4/hosts", s.hostAPI)
		s.mux.HandleFunc("/api/v4/hosts/", s.hostAPI)
		s.mux.HandleFunc("/api/v4/credentials", s.credentialAPI)
		s.mux.HandleFunc("/api/v4/credentials/", s.credentialAPI)
		s.mux.HandleFunc("/api/v4/dashboard", s.dashboardAPI)
		s.mux.HandleFunc("/api/v4/audit", s.auditAPI)
		s.mux.HandleFunc("/api/v4/tasks", s.taskCenterAPI)
		s.mux.HandleFunc("/api/v4/tasks/", s.taskCenterAPI)
		s.mux.HandleFunc("/api/v4/system-logs", s.systemLogsAPI)
		s.mux.HandleFunc("/api/v4/health-checks", s.healthChecksAPI)
		s.mux.HandleFunc("/api/v4/health-checks/", s.healthChecksAPI)
		s.mux.HandleFunc("/api/v4/backups", s.backupsAPI)
		s.mux.HandleFunc("/api/v4/backups/", s.backupsAPI)
		s.mux.HandleFunc("/api/v7/backups/policies", s.backupPoliciesAPI)
		s.mux.HandleFunc("/api/v4/license", s.licenseAPI)
		s.mux.HandleFunc("/api/v4/transfers", s.transferAPI)
		s.mux.HandleFunc("/api/v4/transfers/", s.transferAPI)
		s.mux.HandleFunc("/api/v4/remote-desktop/", s.remoteDesktopAPI)
		// Keep the established V3 UI contract while the V4 API is adopted.
		s.mux.HandleFunc("/api/transfers", s.transferAPI)
		s.mux.HandleFunc("/api/transfers/", s.transferAPI)
		s.mux.HandleFunc("/api/v4/agent/enrollment-token", s.agentEnrollmentToken)
		s.mux.HandleFunc("/api/v4/agent/windows/bootstrap.ps1", s.windowsBootstrapScript)
		s.mux.HandleFunc("/agent/v4/register", s.agentRegister)
		s.mux.HandleFunc("/agent/v4/heartbeat", s.agentHeartbeat)
		s.mux.HandleFunc("/agent/v4/metrics", s.agentMetrics)
		s.mux.HandleFunc("/agent/v4/inventory", s.agentInventory)
		if s.services.AgentTunnel != nil {
			s.mux.Handle("/agent/v4/tunnel", s.services.AgentTunnel)
		}
		s.mux.HandleFunc("/api/v4/software/catalog", s.softwareAPI)
		s.mux.HandleFunc("/api/v4/software/preflight", s.softwareAPI)
		s.mux.HandleFunc("/api/v4/software/bundles", s.softwareAPI)
		s.mux.HandleFunc("/api/v4/software/bundles/plan", s.softwareAPI)
		s.mux.HandleFunc("/api/v4/software/bundles/deploy", s.softwareAPI)
		s.mux.HandleFunc("/api/v4/software/tasks", s.softwareAPI)
		s.mux.HandleFunc("/api/v4/software/tasks/", s.softwareAPI)
		// Keep every SoftwareService sub-resource inside the Go API namespace so a
		// newly added endpoint cannot fall through to the page router.
		s.mux.HandleFunc("/api/v4/software/", s.softwareAPI)
		s.mux.HandleFunc("/api/v4/alerts", s.alertAPI)
		s.mux.HandleFunc("/api/v4/alerts/", s.alertAPI)
		s.mux.HandleFunc("/api/v4/settings/panel", s.settingsAPI)
		s.mux.HandleFunc("/api/v4/users", s.usersAPI)
		s.mux.HandleFunc("/api/v4/users/", s.usersAPI)
		s.mux.HandleFunc("/api/users", s.usersAPI)
		s.mux.HandleFunc("/api/users/", s.usersAPI)
		s.mux.HandleFunc("/api/v4/ai/", s.aiAPI)
		s.mux.HandleFunc("/api/v7/ai/knowledge", s.aiKnowledgeAPI)
		s.mux.HandleFunc("/api/v7/ai/", s.aiOpsV73API)
		s.mux.HandleFunc("/api/v4/apps/catalog", s.appCatalogAPI)
		s.mux.HandleFunc("/api/v7/hosts/overview", s.v74OverviewAPI)
		s.mux.HandleFunc("/api/v7/hosts/batch", s.v74BatchAPI)
		s.mux.HandleFunc("/api/v7/apps/manifests", s.appManifestsAPI)
		s.mux.HandleFunc("/api/v7/notifications", s.notificationsAPI)
		s.mux.HandleFunc("/api/v7/notifications/", s.notificationsAPI)
		s.mux.HandleFunc("/api/v7/search", s.globalSearchAPI)
		s.mux.HandleFunc("/api/v7/quick-actions", s.quickActionsAPI)
		s.mux.HandleFunc("/api/v7/ai/multihost", s.aiMultiHostAPI)
		s.mux.HandleFunc("/api/v7/ai/compare", s.aiCompareAPI)
		s.mux.HandleFunc("/api/v7/ai/app-advice", s.aiAppAdviceAPI)
		s.mux.HandleFunc("/api/v6/plugins", s.pluginsAPI)
		s.mux.HandleFunc("/api/v6/plugins/", s.pluginsAPI)
		s.mux.HandleFunc("/api/v7/plugins", s.pluginsAPI)
		s.mux.HandleFunc("/api/v7/plugins/", s.pluginsV74Dispatch)
		s.mux.HandleFunc("/api/v7/automation", s.automationAPI)
		s.mux.HandleFunc("/api/v7/automation/", s.automationAPI)
		s.mux.HandleFunc("/api/v7/runtime", s.runtimeAPI)
		s.mux.HandleFunc("/api/v7/runtime/events", s.runtimeEventsAPI)
		s.mux.HandleFunc("/api/runtime", s.runtimeAPI)
		s.mux.HandleFunc("/api/runtime/events", s.runtimeEventsAPI)
		s.mux.HandleFunc("/api/v7/features", s.featuresAPI)
		s.mux.HandleFunc("/api/v7/diagnostics", s.diagnosticsAPI)
		s.mux.HandleFunc("/api/v7/updates", s.updatesAPI)
		s.mux.HandleFunc("/api/v7/mcp", s.mcpAPI)
		s.mux.HandleFunc("/api/v7/mcp/", s.mcpAPI)
		s.mux.HandleFunc("/api/v7/hosts/", s.hostCapabilitiesAPI)
		s.mux.HandleFunc("/api/v6/host-groups", s.hostGroupsAPI)
		s.mux.HandleFunc("/api/v6/host-groups/", s.hostGroupsAPI)
		s.mux.HandleFunc("/api/v6/hosts/", s.hostMetadataAPI)
	}
	// V8 Agent protocol remains available in production; every endpoint is
	// admitted through the V8 method, rate-limit and contract guard.
	s.mux.HandleFunc("/api/v8/agent/enrollment-token", s.agentEnrollmentToken)
	s.mux.HandleFunc("/api/v8/agent/windows/bootstrap.ps1", s.windowsBootstrapScript)
	s.mux.Handle("/agent/v8/register", s.v8AgentGuard(http.HandlerFunc(s.agentRegister)))
	s.mux.Handle("/agent/v8/heartbeat", s.v8AgentGuard(http.HandlerFunc(s.agentHeartbeat)))
	s.mux.Handle("/agent/v8/metrics", s.v8AgentGuard(http.HandlerFunc(s.agentMetrics)))
	s.mux.Handle("/agent/v8/inventory", s.v8AgentGuard(http.HandlerFunc(s.agentInventory)))
	if s.services.AgentTunnel != nil {
		s.mux.Handle("/agent/v8/tunnel", s.v8AgentGuard(s.services.AgentTunnel))
	}
	if s.services.AgentTunnel != nil && s.services.AgentSessions != nil {
		s.mux.Handle("/ws/v8/agent", s.v8WebSocketGuard(&agenttunnel.BrowserHandler{Auth: s.services.Auth, Sessions: s.services.AgentSessions, Tunnel: s.services.AgentTunnel, Agents: s.services.Agents, Desktop: s.services.RemoteDesktop, Audit: s.services.Audit}))
	}
	if s.services.Terminal != nil {
		s.mux.Handle("/ws/v8/terminal", s.v8WebSocketGuard(s.services.Terminal))
	}
	if s.services.DirectFiles != nil {
		s.mux.Handle("/ws/v8/files", s.v8WebSocketGuard(s.services.DirectFiles))
	}
	for _, path := range []string{"/dashboard", "/servers", "/terminal", "/monitor", "/files", "/transfers", "/remote-desktop", "/software", "/docker", "/host-operations", "/services", "/processes", "/ports", "/cron", "/network", "/security", "/database", "/apps", "/websites", "/plugins", "/host-groups", "/automation", "/alerts", "/audit", "/tasks", "/system-logs", "/health-checks", "/backups", "/license", "/ai", "/agents", "/settings", "/diagnostics", "/updates"} {
		s.mux.HandleFunc(path, s.pagePhase21)
	}
	s.mux.HandleFunc("/hosts/", s.hostWorkspace)
}

func (s *Server) auditAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Audit == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "audit unavailable")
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
	limit := queryInt(request, "limit", 100)
	if limit < 1 || limit > 500 {
		limit = 100
	}
	filter := audit.Filter{HostID: request.URL.Query().Get("hostId"), Action: request.URL.Query().Get("action"), Outcome: request.URL.Query().Get("outcome"), Limit: limit + 1, Offset: queryInt(request, "offset", 0)}
	if filter.HostID != "" {
		if s.services.Hosts == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "host access unavailable")
			return
		}
		if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, filter.HostID); err != nil {
			writeAPIError(writer, http.StatusForbidden, "host access denied")
			return
		}
	}
	if user.Role != "admin" {
		filter.UserID = user.ID
	}
	items, err := s.services.Audit.List(request.Context(), filter)
	if err != nil {
		writeAPIError(writer, http.StatusInternalServerError, "audit unavailable")
		return
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "events": items, "hasMore": hasMore})
}

func (s *Server) appCatalogAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "application catalog is read-only")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	if _, err = s.services.Auth.CurrentUser(request.Context(), cookie.Value); err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	if id := strings.TrimSpace(request.URL.Query().Get("id")); id != "" {
		item, getErr := appcenter.Get(id)
		if getErr != nil {
			writeAPIError(writer, http.StatusNotFound, "application template not found")
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "template": item})
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "templates": appcenter.Search(request.URL.Query().Get("q"), request.URL.Query().Get("category"))})
}

// taskCenterAPI exposes the durable cross-feature task lifecycle. Every read
// is scoped by the session user and, when present, the current Host grant.
// The endpoint intentionally contains no command execution capability.
func (s *Server) taskCenterAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.TaskCenter == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "task center unavailable")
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
	actor := hosts.User{ID: user.ID, Role: user.Role}
	remainder := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/tasks"), "/")
	if remainder == "" {
		switch request.Method {
		case http.MethodGet:
			filter := taskcenter.Filter{HostID: request.URL.Query().Get("hostId"), Source: taskcenter.Source(request.URL.Query().Get("source")), Status: taskcenter.Status(request.URL.Query().Get("status")), Limit: queryInt(request, "limit", 50), Offset: queryInt(request, "offset", 0)}
			if filter.HostID != "" {
				if err := s.authorizeTaskHost(actor, filter.HostID); err != nil {
					s.writeTaskCenterError(writer, err)
					return
				}
			} else if user.Role != "admin" && s.services.Hosts != nil {
				visible, visibleErr := s.services.Hosts.AccessibleHosts(actor)
				if visibleErr != nil {
					writeAPIError(writer, http.StatusInternalServerError, "host access unavailable")
					return
				}
				for _, host := range visible {
					filter.HostIDs = append(filter.HostIDs, host.ID)
				}
			}
			items, total, listErr := s.services.TaskCenter.List(request.Context(), user.ID, user.Role, filter)
			if listErr != nil {
				if errors.Is(listErr, taskcenter.ErrInvalidTask) {
					writeAPIError(writer, http.StatusBadRequest, "invalid task filter")
					return
				}
				writeAPIError(writer, http.StatusInternalServerError, "task list unavailable")
				return
			}
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "tasks": items, "total": total})
			return
		case http.MethodPost:
			var input taskcenter.Task
			if !decodeAgentRequest(writer, request, &input) {
				return
			}
			input.UserID = user.ID
			if input.HostID != "" {
				if err := s.authorizeTaskHost(actor, input.HostID); err != nil {
					s.writeTaskCenterError(writer, err)
					return
				}
			}
			created, createErr := s.services.TaskCenter.Create(request.Context(), input)
			if createErr != nil {
				writeAPIError(writer, http.StatusBadRequest, "invalid task")
				return
			}
			s.recordAudit(request.Context(), user, "task.create", created.HostID, created.ID, "success", "task created")
			if s.services.LogCenter != nil {
				_ = s.services.LogCenter.Record(request.Context(), logcenter.Entry{Source: "task", Level: "info", UserID: user.ID, HostID: created.HostID, TaskID: created.ID, Message: "task created"})
			}
			writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "task": created})
			return
		default:
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
	}
	parts := strings.Split(remainder, "/")
	if len(parts) > 2 || parts[0] == "" {
		writeAPIError(writer, http.StatusBadRequest, "invalid task path")
		return
	}
	id := parts[0]
	if len(parts) == 1 && request.Method == http.MethodGet {
		task, getErr := s.services.TaskCenter.Get(request.Context(), user.ID, user.Role, id)
		if getErr != nil {
			s.writeTaskCenterError(writer, getErr)
			return
		}
		if err := s.authorizeTaskHost(actor, task.HostID); err != nil {
			s.writeTaskCenterError(writer, err)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "task": task})
		return
	}
	if len(parts) == 2 && parts[1] == "logs" && (request.Method == http.MethodGet || request.Method == http.MethodPost) {
		task, getErr := s.services.TaskCenter.Get(request.Context(), user.ID, user.Role, id)
		if getErr != nil {
			s.writeTaskCenterError(writer, getErr)
			return
		}
		if err := s.authorizeTaskHost(actor, task.HostID); err != nil {
			s.writeTaskCenterError(writer, err)
			return
		}
		if request.Method == http.MethodPost {
			var input struct {
				Stream  string `json:"stream"`
				Message string `json:"message"`
			}
			if !decodeAgentRequest(writer, request, &input) {
				return
			}
			if err := s.services.TaskCenter.AddLog(request.Context(), user.ID, user.Role, id, input.Stream, input.Message); err != nil {
				s.writeTaskCenterError(writer, err)
				return
			}
			s.recordAudit(request.Context(), user, "task.log.append", task.HostID, task.ID, "success", "task log appended")
			if s.services.LogCenter != nil {
				_ = s.services.LogCenter.Record(request.Context(), logcenter.Entry{Source: "task", Level: "info", UserID: user.ID, HostID: task.HostID, TaskID: task.ID, Message: input.Message})
			}
			writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true})
			return
		}
		logs, logErr := s.services.TaskCenter.Logs(request.Context(), user.ID, user.Role, id, queryInt(request, "after", 0), queryInt(request, "limit", 200))
		if logErr != nil {
			s.writeTaskCenterError(writer, logErr)
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "logs": logs})
		return
	}
	if len(parts) == 2 && request.Method == http.MethodPost && (parts[1] == "cancel" || parts[1] == "retry") {
		task, getErr := s.services.TaskCenter.Get(request.Context(), user.ID, user.Role, id)
		if getErr != nil {
			s.writeTaskCenterError(writer, getErr)
			return
		}
		if err := s.authorizeTaskHost(actor, task.HostID); err != nil {
			s.writeTaskCenterError(writer, err)
			return
		}
		var updated taskcenter.Task
		if parts[1] == "cancel" {
			updated, err = s.services.TaskCenter.Cancel(request.Context(), user.ID, user.Role, id)
		} else {
			updated, err = s.services.TaskCenter.Retry(request.Context(), user.ID, user.Role, id)
		}
		if err != nil {
			s.writeTaskCenterError(writer, err)
			return
		}
		s.recordAudit(request.Context(), user, "task."+parts[1], updated.HostID, updated.ID, "success", "task "+parts[1])
		if s.services.LogCenter != nil {
			_ = s.services.LogCenter.Record(request.Context(), logcenter.Entry{Source: "task", Level: "info", UserID: user.ID, HostID: updated.HostID, TaskID: updated.ID, Message: "task " + parts[1]})
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "task": updated})
		return
	}
	writer.WriteHeader(http.StatusMethodNotAllowed)
}

func (s *Server) authorizeTaskHost(user hosts.User, hostID string) error {
	if hostID == "" {
		return nil
	}
	if s.services.Hosts == nil {
		return errors.New("host access unavailable")
	}
	_, err := s.services.Hosts.AuthorizeHost(user, hostID)
	return err
}

func (s *Server) writeTaskCenterError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, taskcenter.ErrDenied), errors.Is(err, hosts.ErrDenied):
		writeAPIError(writer, http.StatusForbidden, "host or task access denied")
	case errors.Is(err, taskcenter.ErrNotFound):
		writeAPIError(writer, http.StatusNotFound, "task not found")
	case errors.Is(err, taskcenter.ErrInvalidTransition):
		writeAPIError(writer, http.StatusConflict, "task state does not allow this operation")
	case errors.Is(err, taskcenter.ErrNotCancellable):
		writeAPIError(writer, http.StatusConflict, "Docker task cannot be cancelled while the Agent operation is running")
	case strings.Contains(err.Error(), "host access unavailable"):
		writeAPIError(writer, http.StatusServiceUnavailable, "host access unavailable")
	default:
		writeAPIError(writer, http.StatusInternalServerError, "task center unavailable")
	}
}

func (s *Server) systemLogsAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.LogCenter == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "system log center unavailable")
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
	query := request.URL.Query()
	filter := logcenter.Filter{HostID: query.Get("hostId"), Source: query.Get("source"), Level: query.Get("level"), Query: query.Get("q"), Limit: queryInt(request, "limit", 100), Offset: queryInt(request, "offset", 0)}
	if value := query.Get("from"); value != "" {
		filter.From, _ = time.Parse(time.RFC3339, value)
	}
	if value := query.Get("to"); value != "" {
		filter.To, _ = time.Parse(time.RFC3339, value)
	}
	if filter.HostID != "" {
		if err := s.authorizeTaskHost(hosts.User{ID: user.ID, Role: user.Role}, filter.HostID); err != nil {
			s.writeTaskCenterError(writer, err)
			return
		}
	}
	if user.Role != "admin" {
		filter.UserID = user.ID
		if s.services.Hosts != nil {
			visible, visibleErr := s.services.Hosts.AccessibleHosts(hosts.User{ID: user.ID, Role: user.Role})
			if visibleErr != nil {
				writeAPIError(writer, http.StatusInternalServerError, "host access unavailable")
				return
			}
			for _, host := range visible {
				filter.HostIDs = append(filter.HostIDs, host.ID)
			}
		}
	}
	if request.Method == http.MethodGet && query.Get("format") == "csv" {
		writer.Header().Set("Content-Type", "text/csv; charset=utf-8")
		writer.Header().Set("Content-Disposition", "attachment; filename=system-logs.csv")
		if err := s.services.LogCenter.ExportCSV(request.Context(), filter, writer); err != nil {
			return
		}
		return
	}
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	items, total, listErr := s.services.LogCenter.List(request.Context(), filter)
	if listErr != nil {
		writeAPIError(writer, http.StatusInternalServerError, "system log list unavailable")
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "logs": items, "total": total})
}

func (s *Server) healthChecksAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.HealthChecks == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "health check unavailable")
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
	actor := hosts.User{ID: user.ID, Role: user.Role}
	remainder := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/health-checks"), "/")
	if remainder == "" {
		switch request.Method {
		case http.MethodGet:
			items, listErr := s.services.HealthChecks.List(request.Context(), actor, request.URL.Query().Get("hostId"), queryInt(request, "limit", 50))
			if listErr != nil {
				if errors.Is(listErr, healthcheck.ErrDenied) {
					writeAPIError(writer, http.StatusForbidden, "host access denied")
				} else {
					writeAPIError(writer, http.StatusInternalServerError, "health checks unavailable")
				}
				return
			}
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "checks": items})
			return
		case http.MethodPost:
			var input struct {
				HostID string `json:"hostId"`
			}
			if !decodeAgentRequest(writer, request, &input) {
				return
			}
			if strings.TrimSpace(input.HostID) == "" {
				writeAPIError(writer, http.StatusBadRequest, "hostId is required")
				return
			}
			check, runErr := s.services.HealthChecks.Run(request.Context(), actor, input.HostID)
			if runErr != nil {
				if errors.Is(runErr, healthcheck.ErrDenied) {
					writeAPIError(writer, http.StatusForbidden, "host access denied")
				} else {
					writeAPIError(writer, http.StatusBadGateway, "health check failed")
				}
				return
			}
			s.recordAudit(request.Context(), user, "host.health-check", check.HostID, check.ID, "success", "host health check completed")
			writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "check": check})
			return
		default:
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
	}
	if request.Method != http.MethodGet || strings.Contains(remainder, "/") {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	check, getErr := s.services.HealthChecks.Get(request.Context(), actor, remainder)
	if getErr != nil {
		if errors.Is(getErr, healthcheck.ErrDenied) {
			writeAPIError(writer, http.StatusForbidden, "host access denied")
		} else {
			writeAPIError(writer, http.StatusNotFound, "health check not found")
		}
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "check": check})
}

func (s *Server) backupsAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.Backups == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "backup center unavailable")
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
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	remainder := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/backups"), "/")
	if remainder == "" {
		switch request.Method {
		case http.MethodGet:
			items, listErr := s.services.Backups.List(request.Context(), queryInt(request, "limit", 50))
			if listErr != nil {
				writeAPIError(writer, http.StatusInternalServerError, "backup list unavailable")
				return
			}
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "backups": items})
			return
		case http.MethodPost:
			var input struct {
				Kind string `json:"kind"`
			}
			if !decodeAgentRequest(writer, request, &input) {
				return
			}
			item, createErr := s.services.Backups.Create(request.Context(), backup.Kind(input.Kind))
			if createErr != nil {
				writeAPIError(writer, http.StatusBadRequest, "backup creation failed")
				return
			}
			s.recordAudit(request.Context(), user, "backup.create", "", item.ID, "success", "backup created")
			writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "backup": item})
			return
		default:
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
	}
	parts := strings.Split(remainder, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] != "restore" || request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	item, restoreErr := s.services.Backups.Restore(request.Context(), parts[0])
	if restoreErr != nil {
		writeAPIError(writer, http.StatusConflict, "backup restore failed")
		return
	}
	s.recordAudit(request.Context(), user, "backup.restore", "", item.ID, "success", "backup restored")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "backup": item})
}

func (s *Server) licenseAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.License == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "license unavailable")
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
	switch request.Method {
	case http.MethodGet:
		item, getErr := s.services.License.Get(request.Context())
		if getErr != nil {
			writeAPIError(writer, http.StatusNotFound, "license not configured")
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "license": item})
		return
	case http.MethodPut:
		if user.Role != "admin" {
			writeAPIError(writer, http.StatusForbidden, "admin access required")
			return
		}
		var item license.License
		if !decodeAgentRequest(writer, request, &item) {
			return
		}
		if err := s.services.License.Save(request.Context(), item); err != nil {
			writeAPIError(writer, http.StatusBadRequest, "invalid license")
			return
		}
		s.recordAudit(request.Context(), user, "license.save", "", "current", "success", "license updated")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "license": item})
		return
	case http.MethodDelete:
		if user.Role != "admin" {
			writeAPIError(writer, http.StatusForbidden, "admin access required")
			return
		}
		if err := s.services.License.Delete(request.Context()); err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "license revoke failed")
			return
		}
		s.recordAudit(request.Context(), user, "license.delete", "", "current", "success", "license revoked")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
		return
	default:
		writer.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) recordAudit(ctx context.Context, user auth.User, action, hostID, target, outcome, message string) {
	if s.services.Audit == nil {
		return
	}
	_ = s.services.Audit.Record(ctx, audit.Event{UserID: user.ID, Username: user.Username, Role: user.Role, Action: action, HostID: hostID, Target: target, Outcome: outcome, Message: message})
	if s.services.LogCenter != nil {
		level := "info"
		if outcome == "failed" {
			level = "error"
		}
		_ = s.services.LogCenter.Record(ctx, logcenter.Entry{Source: "user", Level: level, UserID: user.ID, HostID: hostID, Message: action + ": " + message})
	}
}

func (s *Server) validateLicenseCapacity(ctx context.Context, agents, users int) error {
	if s.services.License == nil {
		return nil
	}
	item, err := s.services.License.Get(ctx)
	if err != nil {
		return nil // no configured license preserves existing V4 behavior
	}
	return item.Validate(time.Now().UTC(), agents, users)
}

func (s *Server) dashboardAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Dashboard == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "dashboard unavailable")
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
	snapshot, err := s.services.Dashboard.Snapshot(request.Context(), hosts.User{ID: user.ID, Role: user.Role})
	if err != nil {
		if errors.Is(err, hosts.ErrDenied) {
			writeAPIError(writer, http.StatusForbidden, "host access denied")
			return
		}
		writeAPIError(writer, http.StatusBadGateway, "dashboard data unavailable")
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "dashboard": snapshot})
}

// hostAPI keeps every host mutation on the Go control plane. It deliberately
// accepts credential references only; secrets have their own encrypted service.
func (s *Server) hostAPI(writer http.ResponseWriter, request *http.Request) {
	if strings.HasSuffix(request.URL.Path, "/test-connection") {
		s.testConnectionAPI(writer, request)
		return
	}
	if strings.Contains(request.URL.Path, "/monitor/") || strings.HasSuffix(request.URL.Path, "/agent/registration-token") {
		s.monitorAPIPhase21(writer, request)
		return
	}
	if strings.HasSuffix(request.URL.Path, "/agent") {
		s.agentStatusAPI(writer, request)
		return
	}
	if strings.HasSuffix(request.URL.Path, "/inventory") {
		s.inventoryAPI(writer, request)
		return
	}
	if strings.HasSuffix(request.URL.Path, "/docker") || strings.Contains(request.URL.Path, "/docker/") {
		s.dockerAPI(writer, request)
		return
	}
	if hostPathParts := strings.Split(strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/hosts/"), "/"), "/"); len(hostPathParts) >= 2 && hostPathParts[1] == "backups" {
		s.hostBackupAPI(writer, request)
		return
	}
	if strings.HasSuffix(request.URL.Path, "/database") || strings.Contains(request.URL.Path, "/database/") {
		s.databaseAPI(writer, request)
		return
	}
	if strings.HasSuffix(request.URL.Path, "/operations") || strings.Contains(request.URL.Path, "/operations/") || strings.HasSuffix(request.URL.Path, "/services") || strings.HasSuffix(request.URL.Path, "/processes") || strings.HasSuffix(request.URL.Path, "/ports") {
		s.operationAPI(writer, request)
		return
	}
	if strings.HasSuffix(request.URL.Path, "/cron") || strings.HasSuffix(request.URL.Path, "/network") || strings.HasSuffix(request.URL.Path, "/security") || strings.HasSuffix(request.URL.Path, "/website") {
		s.operationAPI(writer, request)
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
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/hosts"), "/")
	if path == "" {
		switch request.Method {
		case http.MethodGet:
			items, listErr := s.services.Hosts.AccessibleHosts(hosts.User{ID: user.ID, Role: user.Role})
			if listErr != nil {
				writeAPIError(writer, http.StatusInternalServerError, "host list unavailable")
				return
			}
			writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hosts": items})
			return
		case http.MethodPost:
			s.createHost(writer, request, user)
			return
		default:
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
	}
	if strings.Contains(path, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid host")
		return
	}
	switch request.Method {
	case http.MethodGet:
		host, authorizationErr := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, path)
		if authorizationErr != nil {
			writeAPIError(writer, http.StatusForbidden, "host access denied")
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "host": host})
	case http.MethodPatch:
		s.updateHost(writer, request, user, path)
	case http.MethodDelete:
		s.deleteHost(writer, request, user, path)
	default:
		writer.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) inventoryAPI(writer http.ResponseWriter, request *http.Request) {
	if (request.Method != http.MethodGet && request.Method != http.MethodPost) || s.services.Inventory == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host inventory unavailable")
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
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/hosts/"), "/")
	if !strings.HasSuffix(path, "/inventory") {
		writeAPIError(writer, http.StatusBadRequest, "invalid inventory path")
		return
	}
	hostID := strings.TrimSuffix(path, "/inventory")
	if hostID == "" || strings.Contains(hostID, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid host")
		return
	}
	if _, err = s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID); err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	if s.services.Agents == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "agent inventory unavailable")
		return
	}
	record, err := s.services.Agents.ByHost(request.Context(), hostID)
	if err != nil || !hasAgentCapability(record.Identity.Capabilities, "inventory") {
		writeAPIError(writer, http.StatusForbidden, "agent inventory capability is not registered")
		return
	}
	if request.Method == http.MethodPost {
		refreshCtx, cancel := context.WithTimeout(request.Context(), 30*time.Second)
		defer cancel()
		fresh, refreshErr := s.requestAgentInventory(refreshCtx, hosts.User{ID: user.ID, Role: user.Role}, hostID)
		if refreshErr != nil {
			writeAPIError(writer, http.StatusBadGateway, "agent inventory refresh unavailable")
			return
		}
		if refreshErr = s.persistInventory(refreshCtx, hostID, fresh); refreshErr != nil {
			writeAPIError(writer, http.StatusBadGateway, "host inventory unavailable")
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "source": "agent", "items": fresh})
		return
	}
	items, err := s.services.Inventory.List(request.Context(), hostID)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "host inventory unavailable")
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "source": "agent", "items": items})
}

func (s *Server) dockerAPI(writer http.ResponseWriter, request *http.Request) {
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
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/hosts/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] != "docker" || len(parts) > 3 {
		writeAPIError(writer, http.StatusBadRequest, "invalid docker path")
		return
	}
	hostID := parts[0]
	actor := hosts.User{ID: user.ID, Role: user.Role}
	host, err := s.services.Hosts.AuthorizeHost(actor, hostID)
	if err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	executionMode := "agent"
	if strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "direct") {
		executionMode = "ssh"
	}
	if s.services.Docker == nil || s.services.DockerController == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "docker center unavailable")
		return
	}
	if len(parts) == 3 && parts[2] != "logs" {
		writeAPIError(writer, http.StatusBadRequest, "invalid docker endpoint")
		return
	}
	if len(parts) == 3 {
		if request.Method != http.MethodGet {
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		tail := queryInt(request, "tail", 200)
		response, executeErr := s.services.DockerController.ExecuteWithMode(request.Context(), actor, hostID, executionMode, protocol.DockerRequest{Action: "logs", ContainerID: request.URL.Query().Get("containerId"), Tail: tail})
		if executeErr != nil {
			s.writeDockerError(writer, executeErr)
			return
		}
		s.recordAudit(request.Context(), user, "docker.logs.view", hostID, request.URL.Query().Get("containerId"), "success", dockerExecutionMessage("docker logs viewed", executionMode))
		if s.services.LogCenter != nil {
			_ = s.services.LogCenter.Record(request.Context(), logcenter.Entry{Source: "user", Level: "info", UserID: user.ID, HostID: hostID, Message: fmt.Sprintf("docker logs viewed: lines=%d", len(response.Logs))})
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "logs": response.Logs, "tail": tail})
		return
	}
	if request.Method == http.MethodGet {
		snapshot, refreshErr := s.services.DockerController.RefreshWithMode(request.Context(), actor, hostID, executionMode)
		if refreshErr != nil {
			s.writeDockerError(writer, refreshErr)
			return
		}
		s.recordAudit(request.Context(), user, "docker.view", hostID, "", "success", dockerExecutionMessage("docker state viewed", snapshot.Host.AccessMode))
		writeHostJSON(writer, http.StatusOK, dockerSnapshotJSON(snapshot))
		return
	}
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var dockerRequest protocol.DockerRequest
	if !decodeAgentRequest(writer, request, &dockerRequest) {
		return
	}
	if !dockerTaskMutating(dockerRequest.Action) && !dockerReadOnly(dockerRequest.Action) {
		writeAPIError(writer, http.StatusBadRequest, "unsupported Docker action")
		return
	}
	if taskcenterErr := s.services.DockerController.ValidateRequest(dockerRequest); taskcenterErr != nil {
		writeAPIError(writer, http.StatusBadRequest, "invalid docker action")
		return
	}
	if (strings.EqualFold(dockerRequest.Action, "compose_up") || strings.EqualFold(dockerRequest.Action, "compose_down")) && isAppTemplateComposePath(dockerRequest.ComposeFile) && !s.featureEnabled(request.Context(), "app_marketplace") {
		writeAPIError(writer, http.StatusForbidden, "application marketplace is not enabled by license")
		return
	}
	if dockerReadOnly(dockerRequest.Action) {
		response, executeErr := s.services.DockerController.ExecuteWithMode(request.Context(), actor, hostID, executionMode, dockerRequest)
		if executeErr != nil {
			s.writeDockerError(writer, executeErr)
			return
		}
		action := "docker." + strings.ToLower(strings.TrimSpace(dockerRequest.Action))
		s.recordAudit(request.Context(), user, action, hostID, dockerAuditTarget(dockerRequest), "success", dockerExecutionMessage("docker read-only action completed", executionMode))
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "response": response})
		return
	}
	if s.services.TaskCenter == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "task center unavailable")
		return
	}
	tracked, createErr := s.services.TaskCenter.Create(request.Context(), taskcenter.Task{ID: uuid.NewString(), UserID: user.ID, Source: taskcenter.SourceDocker, SourceID: taskcenter.EncodeDockerSourceWithMode(hostID, executionMode, dockerRequest), HostID: hostID, Name: "Docker " + strings.ToLower(strings.TrimSpace(dockerRequest.Action))})
	if createErr != nil {
		writeAPIError(writer, http.StatusBadRequest, "docker task could not be created")
		return
	}
	s.recordAudit(request.Context(), user, "docker.task.queued", hostID, dockerAuditTarget(dockerRequest), "success", dockerExecutionMessage("docker task queued", executionMode))
	if s.services.LogCenter != nil {
		_ = s.services.LogCenter.Record(request.Context(), logcenter.Entry{Source: "task", Level: "info", UserID: user.ID, HostID: hostID, TaskID: tracked.ID, Message: "docker task queued: " + strings.ToLower(strings.TrimSpace(dockerRequest.Action))})
	}
	tracked, transitionErr := s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, tracked.ID, taskcenter.Running, dockerExecutionMessage("Docker 操作执行中", executionMode))
	if transitionErr != nil {
		writeAPIError(writer, http.StatusInternalServerError, "Docker task could not enter running state")
		return
	}
	response, executeErr := s.services.DockerController.ExecuteWithMode(request.Context(), actor, hostID, executionMode, dockerRequest)
	if executeErr != nil {
		failed, failTransitionErr := s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, tracked.ID, taskcenter.Failed, dockerExecutionMessage("Docker 操作失败", executionMode))
		if failTransitionErr != nil {
			writeAPIError(writer, http.StatusInternalServerError, "Docker task failure state could not be persisted")
			return
		}
		tracked = failed
		_ = s.services.TaskCenter.AddLog(request.Context(), user.ID, user.Role, tracked.ID, "error", dockerExecutionMessage("Docker 操作失败", executionMode))
		s.recordAudit(request.Context(), user, "docker."+strings.ToLower(strings.TrimSpace(dockerRequest.Action)), hostID, dockerAuditTarget(dockerRequest), "failed", dockerExecutionMessage("docker operation failed", executionMode))
		if s.services.LogCenter != nil {
			_ = s.services.LogCenter.Record(request.Context(), logcenter.Entry{Source: "task", Level: "error", UserID: user.ID, HostID: hostID, TaskID: tracked.ID, Message: "docker task failed"})
		}
		writeHostJSON(writer, http.StatusBadGateway, map[string]any{"success": false, "task": tracked})
		return
	}
	if dockerTaskMutating(dockerRequest.Action) {
		if _, refreshErr := s.services.DockerController.RefreshWithMode(request.Context(), actor, hostID, executionMode); refreshErr != nil {
			_ = s.services.TaskCenter.AddLog(request.Context(), user.ID, user.Role, tracked.ID, "warn", "Docker 操作成功，但状态刷新失败")
		}
	}
	completed, completeErr := s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, tracked.ID, taskcenter.Success, dockerExecutionMessage("Docker 操作完成", executionMode))
	if completeErr != nil {
		writeAPIError(writer, http.StatusInternalServerError, "Docker task success state could not be persisted")
		return
	}
	tracked = completed
	_ = s.services.TaskCenter.AddLog(request.Context(), user.ID, user.Role, tracked.ID, "info", dockerExecutionMessage("Docker 操作完成", executionMode))
	s.recordAudit(request.Context(), user, "docker."+strings.ToLower(strings.TrimSpace(dockerRequest.Action)), hostID, dockerAuditTarget(dockerRequest), "success", dockerExecutionMessage("docker operation completed", executionMode))
	if s.services.LogCenter != nil {
		_ = s.services.LogCenter.Record(request.Context(), logcenter.Entry{Source: "task", Level: "info", UserID: user.ID, HostID: hostID, TaskID: tracked.ID, Message: "docker task succeeded"})
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "task": tracked, "response": response})
}

func isAppTemplateComposePath(path string) bool {
	for _, item := range appcenter.Catalog() {
		if item.ComposePath == path {
			return true
		}
	}
	return false
}

func dockerAuditTarget(request protocol.DockerRequest) string {
	if strings.EqualFold(strings.TrimSpace(request.Action), "image_remove") {
		return request.ImageID
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(request.Action)), "network") {
		if request.NetworkID != "" {
			return request.NetworkID
		}
		return request.NetworkName
	}
	if strings.EqualFold(strings.TrimSpace(request.Action), "volumes") {
		return request.VolumeName
	}
	return request.ContainerID
}

func dockerSnapshotJSON(snapshot dockerservice.Snapshot) map[string]any {
	source := strings.ToLower(strings.TrimSpace(snapshot.Host.AccessMode))
	if source != "ssh" {
		source = "agent"
	}
	return map[string]any{"success": true, "source": source, "accessMode": source, "host": snapshot.Host, "containers": snapshot.Containers, "images": snapshot.Images}
}

func dockerTaskMutating(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "start", "stop", "restart", "remove", "image_remove", "network_create", "network_remove", "compose_up", "compose_down", "compose_pull", "compose_start", "compose_stop", "compose_restart":
		return true
	default:
		return false
	}
}

func dockerReadOnly(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "status", "containers", "images", "volumes", "networks", "network_inspect", "inspect", "compose_validate", "compose_services", "compose_ps":
		return true
	default:
		return false
	}
}

func dockerExecutionMessage(message, mode string) string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "ssh" {
		mode = "agent"
	}
	return message + " (mode=" + mode + ")"
}

func (s *Server) writeDockerError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, hosts.ErrDenied), errors.Is(err, dockerservice.ErrDenied):
		writeAPIError(writer, http.StatusForbidden, "host access denied")
	case errors.Is(err, dockerservice.ErrInvalid):
		writeAPIError(writer, http.StatusBadRequest, "invalid docker request")
	case errors.Is(err, agentsession.ErrOffline), errors.Is(err, dockerservice.ErrUnavailable), errors.Is(err, dockerservice.ErrAgentUnavailable), errors.Is(err, dockerservice.ErrSSHUnavailable), errors.Is(err, remote.ErrSSHHostKey), errors.Is(err, remote.ErrSSHAuth), errors.Is(err, remote.ErrSSHConnect), errors.Is(err, remote.ErrTimeout):
		writeAPIError(writer, http.StatusServiceUnavailable, "docker access unavailable")
	default:
		writeAPIError(writer, http.StatusBadGateway, "docker operation unavailable")
	}
}

func (s *Server) requestAgentInventory(ctx context.Context, user hosts.User, hostID string) ([]inventory.Item, error) {
	if s.services.AgentSessions == nil || s.services.AgentTunnel == nil {
		return nil, errors.New("agent tunnel unavailable")
	}
	session, err := s.services.AgentSessions.Open(ctx, user, hostID, agentsession.Inventory)
	if err != nil {
		return nil, err
	}
	defer s.services.AgentSessions.Close(session.ID)
	channel, err := s.services.AgentTunnel.Open(session)
	if err != nil {
		return nil, err
	}
	defer s.services.AgentTunnel.Close(session.ID)
	payload, _ := json.Marshal(protocol.InventoryCommand{Action: "collect"})
	if err = channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(agentsession.Inventory), Payload: payload}); err != nil {
		return nil, err
	}
	for {
		frame, receiveErr := channel.Receive(ctx)
		if receiveErr != nil {
			return nil, receiveErr
		}
		if frame.Type == "error" {
			return nil, errors.New(frame.Error)
		}
		if frame.Type != "data" {
			continue
		}
		var response protocol.InventoryResponse
		if err := json.Unmarshal(frame.Payload, &response); err != nil || !response.Success {
			if response.Error == "" {
				return nil, errors.New("agent inventory response is invalid")
			}
			return nil, errors.New(response.Error)
		}
		items := make([]inventory.Item, 0, len(response.Inventory))
		for _, item := range response.Inventory {
			items = append(items, inventory.Item{Category: item.Category, Key: item.Key, Value: item.Value})
		}
		return items, nil
	}
}

func (s *Server) persistInventory(ctx context.Context, hostID string, items []inventory.Item) error {
	previous, err := s.services.Inventory.List(ctx, hostID)
	if err != nil {
		return err
	}
	if err = s.services.Inventory.Replace(ctx, hostID, items); err != nil {
		return err
	}
	if s.services.Audit != nil {
		action, message := "host.inventory.refresh", "inventory refreshed"
		if len(previous) == 0 {
			action, message = "host.inventory.discover", "inventory discovered"
		}
		_ = s.services.Audit.Record(ctx, audit.Event{UserID: "agent", Username: "agent", Role: "agent", Action: action, HostID: hostID, Target: "source=agent", Outcome: "success", Message: message})
	}
	if s.services.LogCenter != nil {
		_ = s.services.LogCenter.Record(ctx, logcenter.Entry{Source: "agent", Level: "info", HostID: hostID, Message: "agent inventory received"})
	}
	return nil
}

func (s *Server) testConnectionAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.SSH == nil || s.services.HostKey == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "direct connection test unavailable")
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
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	var input struct {
		Address    string `json:"address"`
		Port       int    `json:"port"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		PrivateKey string `json:"privateKey"`
	}
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	if strings.TrimSpace(input.Address) == "" || input.Port < 1 || input.Port > 65535 || strings.TrimSpace(input.Username) == "" || (input.Password == "" && input.PrivateKey == "") {
		writeAPIError(writer, http.StatusBadRequest, "connection parameters are invalid")
		return
	}
	if err := s.services.SSH.Test(request.Context(), input.Address, input.Port, input.Username, input.Password, input.PrivateKey, s.services.HostKey); err != nil {
		writeAPIError(writer, http.StatusBadGateway, "direct connection failed")
		return
	}
	s.recordAudit(request.Context(), user, "host.connection.test", "", input.Address, "success", "direct connection tested")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
}

// credentialAPI is intentionally write-only from the browser's perspective:
// secrets are encrypted by the server and only the public reference is
// returned. Host records store the reference, never the credential material.
func (s *Server) credentialAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodPost && request.Method != http.MethodDelete {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.services.Credentials == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "credential service unavailable")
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
	if user.Role != "admin" {
		if request.Method != http.MethodGet {
			writeAPIError(writer, http.StatusForbidden, "admin access required")
			return
		}
	}
	if request.Method == http.MethodGet {
		items, listErr := s.services.Credentials.Public()
		if listErr != nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "credential listing unavailable")
			return
		}
		public := make([]map[string]any, 0, len(items))
		for _, item := range items {
			public = append(public, map[string]any{
				"id":          item.ID,
				"displayName": item.Username,
				"configured":  item.HasPassword || item.HasPrivateKey,
			})
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "credentials": public})
		return
	}
	if request.Method == http.MethodDelete {
		id := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/credentials/"), "/")
		if id == "" {
			id = strings.TrimSpace(request.URL.Query().Get("id"))
		}
		if id == "" || strings.Contains(id, "/") {
			writeAPIError(writer, http.StatusBadRequest, "credential id is required")
			return
		}
		if err := s.services.Credentials.Delete(id); err != nil {
			writeAPIError(writer, http.StatusNotFound, "credential not found")
			return
		}
		s.recordAudit(request.Context(), user, "credential.delete", "", "managed-value", "success", "deleted")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
		return
	}
	var input struct {
		ID         string `json:"id"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		PrivateKey string `json:"privateKey"`
	}
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	input.ID = strings.TrimSpace(input.ID)
	if input.ID == "" {
		input.ID = "credential-" + uuid.NewString()
	}
	public, err := s.services.Credentials.Store(input.ID, strings.TrimSpace(input.Username), input.Password, input.PrivateKey)
	if err != nil {
		writeAPIError(writer, http.StatusBadRequest, "credential metadata is invalid")
		return
	}
	s.recordAudit(request.Context(), user, "credential.create", "", "managed-value", "success", "stored")
	writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "credential": public})
}

func (s *Server) agentStatusAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Agents == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "agent service unavailable")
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
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/hosts/"), "/")
	if !strings.HasSuffix(path, "/agent") {
		writeAPIError(writer, http.StatusBadRequest, "invalid agent path")
		return
	}
	hostID := strings.TrimSuffix(path, "/agent")
	if hostID == "" || strings.Contains(hostID, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid host")
		return
	}
	if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID); err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	record, err := s.services.Agents.ByHost(request.Context(), hostID)
	if err != nil {
		writeAPIError(writer, http.StatusNotFound, "agent not registered")
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "agent": map[string]any{
		"agentId": record.AgentID, "hostId": record.HostID, "version": record.Version,
		"status": record.Status, "lastHeartbeat": record.LastHeartbeat,
		"identity": record.Identity, "latestSample": record.LatestSample,
	}})
}

func (s *Server) operationAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.Operations == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host operations unavailable")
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
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v4/hosts/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		writeAPIError(writer, http.StatusBadRequest, "invalid operation path")
		return
	}
	var operation protocol.OperationRequest
	if !decodeAgentRequest(writer, request, &operation) {
		return
	}
	if operation.Area == "" {
		operation.Area = parts[1]
	} else if parts[1] != "operations" && strings.ToLower(strings.TrimSpace(operation.Area)) != strings.ToLower(parts[1]) {
		writeAPIError(writer, http.StatusBadRequest, "operation area does not match route")
		return
	}
	var trackedTask taskcenter.Task
	tracked := false
	if s.services.TaskCenter != nil && s.services.Hosts != nil {
		if _, hostErr := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, parts[0]); hostErr == nil {
			trackedTask, err = s.services.TaskCenter.Create(request.Context(), taskcenter.Task{ID: uuid.NewString(), UserID: user.ID, Source: taskcenter.SourceOperations, SourceID: taskcenter.EncodeOperationSource(parts[0], operation), HostID: parts[0], Name: "主机操作 " + operation.Area + "/" + operation.Action})
			if err == nil {
				tracked = true
				trackedTask, _ = s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, trackedTask.ID, taskcenter.Running, "开始执行")
			}
		}
	}
	result, err := s.services.Operations.Run(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, parts[0], operation)
	if err != nil {
		if tracked {
			_, _ = s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, trackedTask.ID, taskcenter.Failed, err.Error())
			if s.services.LogCenter != nil {
				_ = s.services.LogCenter.Record(request.Context(), logcenter.Entry{Source: "task", Level: "error", UserID: user.ID, HostID: parts[0], TaskID: trackedTask.ID, Message: "host operation failed"})
			}
		}
		s.recordAudit(request.Context(), user, "host.operation."+operation.Area+"."+operation.Action, parts[0], operation.Name, "failed", "host operation failed")
		status := http.StatusBadGateway
		message := "host operation failed"
		switch {
		case errors.Is(err, hosts.ErrDenied):
			status, message = http.StatusForbidden, "host access denied"
		case errors.Is(err, hostoperations.ErrInvalidRequest), errors.Is(err, hostoperations.ErrConfirmation):
			status, message = http.StatusBadRequest, err.Error()
		case errors.Is(err, hostoperations.ErrUnavailable):
			status, message = http.StatusServiceUnavailable, err.Error()
		}
		writeAPIError(writer, status, message)
		return
	}
	s.recordAudit(request.Context(), user, "host.operation."+operation.Area+"."+operation.Action, parts[0], operation.Name, "success", "host operation completed")
	if tracked {
		trackedTask, _ = s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, trackedTask.ID, taskcenter.Success, "主机操作完成")
		if s.services.LogCenter != nil {
			_ = s.services.LogCenter.Record(request.Context(), logcenter.Entry{Source: "task", Level: "info", UserID: user.ID, HostID: parts[0], TaskID: trackedTask.ID, Message: "host operation completed"})
		}
	}
	response := map[string]any{"success": true, "result": result}
	if tracked {
		response["task"] = trackedTask
	}
	writeHostJSON(writer, http.StatusOK, response)
}

func (s *Server) createHost(writer http.ResponseWriter, request *http.Request, user auth.User) {
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	if s.services.HostManager == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host management unavailable")
		return
	}
	var host hosts.Host
	if !decodeAgentRequest(writer, request, &host) {
		return
	}
	created, err := s.services.HostManager.Create(request.Context(), host)
	if err != nil {
		s.recordAudit(request.Context(), user, "host.create", host.ID, host.Name, "failed", "host could not be created")
		writeHostServiceError(writer, err)
		return
	}
	s.recordAudit(request.Context(), user, "host.create", created.ID, created.Name, "success", "host created")
	s.PublishHostRuntimeEvent(created.ID, runtimecontract.RuntimeEventHostAdded)
	s.PublishRuntimeEvent("host.capabilities_changed")
	writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "host": created})
}

func (s *Server) updateHost(writer http.ResponseWriter, request *http.Request, user auth.User, id string) {
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	if s.services.HostManager == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host management unavailable")
		return
	}
	var host hosts.Host
	if !decodeAgentRequest(writer, request, &host) {
		return
	}
	updated, err := s.services.HostManager.Update(request.Context(), id, host)
	if err != nil {
		s.recordAudit(request.Context(), user, "host.update", id, host.Name, "failed", "host could not be updated")
		writeHostServiceError(writer, err)
		return
	}
	s.recordAudit(request.Context(), user, "host.update", updated.ID, updated.Name, "success", "host updated")
	s.PublishHostRuntimeEvent(updated.ID, runtimecontract.RuntimeEventHostUpdated)
	s.PublishRuntimeEvent("host.capabilities_changed")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "host": updated})
}

func (s *Server) deleteHost(writer http.ResponseWriter, request *http.Request, user auth.User, id string) {
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	if s.services.HostManager == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host management unavailable")
		return
	}
	if err := s.services.HostManager.Delete(request.Context(), id); err != nil {
		s.recordAudit(request.Context(), user, "host.delete", id, "", "failed", "host could not be deleted")
		writeHostServiceError(writer, err)
		return
	}
	s.recordAudit(request.Context(), user, "host.delete", id, "", "success", "host deleted")
	s.PublishHostRuntimeEvent(id, runtimecontract.RuntimeEventHostRemoved)
	s.PublishRuntimeEvent("permissions.changed")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
}

func writeHostServiceError(writer http.ResponseWriter, err error) {
	if errors.Is(err, hosts.ErrInvalidHost) {
		writeAPIError(writer, http.StatusBadRequest, "invalid host metadata")
		return
	}
	if errors.Is(err, hosts.ErrDenied) {
		writeAPIError(writer, http.StatusNotFound, "host not found")
		return
	}
	writeAPIError(writer, http.StatusConflict, "host could not be saved")
}

func writeHostJSON(writer http.ResponseWriter, status int, body any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(body)
}

func (s *Server) remoteDesktopAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.RemoteDesktop == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "remote desktop unavailable")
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
	hostID := strings.TrimPrefix(request.URL.Path, "/api/v4/remote-desktop/")
	hostID = strings.Trim(hostID, "/")
	if strings.HasPrefix(hostID, "sessions/") {
		if request.Method != http.MethodDelete {
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		desktopID := strings.TrimPrefix(hostID, "sessions/")
		session, sessionErr := s.services.RemoteDesktop.Get(user.ID, desktopID)
		if sessionErr != nil {
			writeAPIError(writer, http.StatusNotFound, "remote desktop session not found")
			return
		}
		s.services.RemoteDesktop.Close(desktopID)
		s.recordAudit(request.Context(), user, "remote_desktop.disconnect", session.HostID, string(session.Protocol), "success", "remote desktop session closed")
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	if strings.HasSuffix(hostID, "/capability") {
		hostID = strings.TrimSuffix(hostID, "/capability")
		if hostID == "capability" {
			hostID = request.URL.Query().Get("hostId")
		}
		cap, capErr := s.services.RemoteDesktop.Capability(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID)
		if capErr != nil {
			writeAPIError(writer, http.StatusForbidden, "remote desktop capability unavailable")
			return
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "capability": cap})
		return
	}
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload struct {
		HostID     string                 `json:"hostId"`
		Protocol   remote.DesktopProtocol `json:"protocol"`
		Credential remote.Credential      `json:"credential"`
	}
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if payload.HostID == "" {
		payload.HostID = hostID
	}
	cap, capErr := s.services.RemoteDesktop.Capability(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, payload.HostID)
	if capErr != nil {
		writeAPIError(writer, http.StatusForbidden, "remote desktop capability unavailable")
		return
	}
	if !cap.Supported {
		writeAPIError(writer, http.StatusConflict, "remote desktop protocol unavailable")
		return
	}
	session, sessionErr := s.services.RemoteDesktop.ConnectAs(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, payload.HostID, payload.Protocol, payload.Credential)
	if sessionErr != nil {
		writeAPIError(writer, http.StatusConflict, "remote desktop protocol unavailable")
		return
	}
	s.recordAudit(request.Context(), user, "remote_desktop.connect", payload.HostID, string(session.Protocol), "success", "remote desktop session prepared")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "protocol": session.Protocol, "capability": cap, "url": "/ws/v8/agent?hostId=" + url.QueryEscape(payload.HostID) + "&purpose=" + url.QueryEscape(string(session.Protocol)) + "&desktopSessionId=" + url.QueryEscape(session.ID)})
}

func (s *Server) health(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	checks := map[string]bool{"database": s.services.Database != nil, "mcp": s.services.MCPRegistry != nil && s.services.MCP != nil && s.services.MCPRegistry.InitializationError() == nil}
	if checks["database"] {
		ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
		checks["database"] = s.services.Database.PingContext(ctx) == nil
		cancel()
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"status": "ok", "version": s.runtimeMeta.ServerVersion, "commit": s.runtimeMeta.BuildCommit, "contract": s.runtimeMeta.APIContractHash, "apiVersionHash": s.runtimeMeta.APIVersionHash, "schemaHash": s.runtimeMeta.SchemaHash, "pluginHash": s.runtimeMeta.PluginHash, "v8ContractHash": s.runtimeMeta.V8ContractHash, "mcpContract": s.currentMCPContractHash(), "providerCapabilityHash": s.currentProviderCapabilityHash(), "frontend": s.runtimeMeta.FrontendHash, "schemaVersion": s.runtimeMeta.DatabaseSchemaVersion, "checks": checks, "time": time.Now().UTC().Format(time.RFC3339Nano)})
}

// ready reports whether the V4 runtime dependencies needed by the formal
// HTTP/WS surface are configured and the backing database accepts a ping.
// Transport TLS is intentionally not part of readiness.
func (s *Server) ready(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	checks := map[string]bool{
		"database":                     s.services.Database != nil,
		"auth_session":                 s.services.Auth != nil && s.services.Database != nil,
		"agent":                        s.services.Agents != nil && s.services.AgentTunnel != nil && s.services.AgentSessions != nil,
		"monitoring":                   s.services.Monitor != nil,
		"transfer":                     s.services.Transfers != nil,
		"remote_desktop":               s.services.RemoteDesktop != nil,
		"frontend_manifest":            s.frontendManifestOK && s.runtimeMeta.FrontendHash != "",
		"contract_hash":                s.runtimeMeta.APIContractHash != "",
		"backend_version":              strings.TrimSpace(s.runtimeMeta.ServerVersion) != "",
		"frontend_version":             strings.TrimSpace(s.runtimeMeta.FrontendVersion) != "" && s.runtimeMeta.FrontendVersion == s.runtimeMeta.ServerVersion,
		"feature_manifest":             strings.TrimSpace(s.runtimeMeta.FeatureManifestHash) != "",
		"agent_protocol":               strings.TrimSpace(s.runtimeMeta.AgentProtocolVersion) != "",
		"schema_compatible":            s.runtimeMeta.DatabaseSchemaVersion == runtimecontract.CurrentSchemaVersion,
		"mcp":                          s.services.MCPRegistry != nil && s.services.MCP != nil && s.services.MCPRegistry.InitializationError() == nil,
		"ai":                           s.services.AI == nil || s.services.AI.Ready() == nil,
		"backup":                       s.services.BackupCenter == nil || s.services.BackupCenter.Ready() == nil,
		"provider_capability_contract": s.services.AI == nil || strings.TrimSpace(s.currentProviderCapabilityHash()) != "",
	}
	if checks["database"] {
		ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
		checks["database"] = s.services.Database.PingContext(ctx) == nil
		cancel()
		checks["auth_session"] = checks["database"] && s.services.Auth != nil
	}
	ready := true
	for _, ok := range checks {
		ready = ready && ok
	}
	status := http.StatusOK
	state := "ready"
	if !ready {
		status = http.StatusServiceUnavailable
		state = "not_ready"
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(map[string]any{"status": state, "version": s.runtimeMeta.ServerVersion, "commit": s.runtimeMeta.BuildCommit, "contract": s.runtimeMeta.APIContractHash, "apiVersionHash": s.runtimeMeta.APIVersionHash, "schemaHash": s.runtimeMeta.SchemaHash, "pluginHash": s.runtimeMeta.PluginHash, "v8ContractHash": s.runtimeMeta.V8ContractHash, "mcpContract": s.currentMCPContractHash(), "providerCapabilityHash": s.currentProviderCapabilityHash(), "frontend": s.runtimeMeta.FrontendHash, "schemaVersion": s.runtimeMeta.DatabaseSchemaVersion, "checks": checks, "time": time.Now().UTC().Format(time.RFC3339Nano)})
}

func (s *Server) transferAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.Transfers == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "transfer unavailable")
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
	if request.Method == http.MethodPost && (strings.HasSuffix(request.URL.Path, "/start") || strings.HasSuffix(request.URL.Path, "/resume") || strings.HasSuffix(request.URL.Path, "/cancel")) {
		parts := strings.Split(strings.Trim(request.URL.Path, "/"), "/")
		if len(parts) < 4 {
			writeAPIError(writer, http.StatusBadRequest, "transfer id required")
			return
		}
		id, action := transferPathID(request.URL.Path), parts[len(parts)-1]
		if id == "" {
			writeAPIError(writer, http.StatusBadRequest, "transfer id required")
			return
		}
		task, readErr := s.services.Transfers.Get(request.Context(), id)
		if readErr != nil || task.UserID != user.ID {
			writeAPIError(writer, http.StatusNotFound, "transfer not found")
			return
		}
		if action == "cancel" {
			if s.services.TransferCoordinator != nil {
				s.services.TransferCoordinator.Cancel(id)
			}
			updated, updateErr := s.services.Transfers.Update(id, transfer.Cancelled, task.Transferred, "")
			if updateErr != nil {
				s.recordAudit(request.Context(), user, "transfer.cancel", task.SourceHostID, id, "failed", "transfer cancellation failed")
				writeAPIError(writer, http.StatusConflict, "transfer cannot be cancelled")
				return
			}
			s.recordAudit(request.Context(), user, "transfer.cancel", updated.SourceHostID, updated.ID, "success", "transfer cancelled")
			_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": updated})
			return
		}
		if s.services.TransferCoordinator == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "transfer coordinator unavailable")
			return
		}
		var updated transfer.Task
		var updateErr error
		if action == "resume" {
			updated, updateErr = s.services.Transfers.Resume(id)
		} else {
			updated, updateErr = s.services.Transfers.Start(id)
		}
		if updateErr != nil {
			s.recordAudit(request.Context(), user, "transfer."+action, task.SourceHostID, id, "failed", "transfer could not be started")
			writeAPIError(writer, http.StatusConflict, "transfer cannot be started")
			return
		}
		s.recordAudit(request.Context(), user, "transfer."+action, updated.SourceHostID, updated.ID, "success", "transfer started")
		go s.services.TransferCoordinator.Run(context.Background(), hosts.User{ID: user.ID, Role: user.Role}, id)
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": updated})
		return
	}
	if request.Method == http.MethodPatch && strings.HasSuffix(request.URL.Path, "/progress") {
		id := transferPathID(request.URL.Path)
		task, readErr := s.services.Transfers.Get(request.Context(), id)
		if readErr != nil || task.UserID != user.ID {
			writeAPIError(writer, http.StatusNotFound, "transfer not found")
			return
		}
		var payload struct {
			Transferred int64  `json:"transferredBytes"`
			Checksum    string `json:"checksum"`
		}
		if !decodeAgentRequest(writer, request, &payload) {
			return
		}
		updated, updateErr := s.services.Transfers.Progress(id, payload.Transferred)
		if updateErr != nil {
			writeAPIError(writer, http.StatusConflict, updateErr.Error())
			return
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": updated})
		return
	}
	if request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/complete") {
		id := transferPathID(request.URL.Path)
		task, readErr := s.services.Transfers.Get(request.Context(), id)
		if readErr != nil || task.UserID != user.ID {
			writeAPIError(writer, http.StatusNotFound, "transfer not found")
			return
		}
		var payload struct {
			Status      string `json:"status"`
			Transferred int64  `json:"transferredBytes"`
			Checksum    string `json:"checksum"`
		}
		if !decodeAgentRequest(writer, request, &payload) {
			return
		}
		if payload.Transferred >= 0 && payload.Transferred != task.Transferred {
			_, _ = s.services.Transfers.Progress(id, payload.Transferred)
		}
		var updated transfer.Task
		var updateErr error
		if strings.EqualFold(payload.Status, string(transfer.Success)) {
			updated, updateErr = s.services.Transfers.Finalize(id, payload.Checksum)
		} else if strings.EqualFold(payload.Status, string(transfer.Cancelled)) {
			updated, updateErr = s.services.Transfers.Cancel(id)
		} else {
			updated, updateErr = s.services.Transfers.Fail(id)
		}
		if updateErr != nil {
			s.recordAudit(request.Context(), user, "transfer.complete", task.SourceHostID, id, "failed", "transfer completion failed")
			writeAPIError(writer, http.StatusConflict, updateErr.Error())
			return
		}
		outcome := "success"
		message := "transfer completed"
		if updated.Status != transfer.Success {
			outcome = "failed"
			message = "transfer did not complete"
		}
		s.recordAudit(request.Context(), user, "transfer.complete", updated.SourceHostID, updated.ID, outcome, message)
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": updated})
		return
	}
	if request.Method == http.MethodPost {
		var task transfer.Task
		if !decodeAgentRequest(writer, request, &task) {
			return
		}
		task.UserID = user.ID
		if task.SourceHostID != "" {
			if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, task.SourceHostID); err != nil {
				writeAPIError(writer, http.StatusForbidden, "source host access denied")
				return
			}
		}
		if task.DestinationHostID != "" {
			if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, task.DestinationHostID); err != nil {
				writeAPIError(writer, http.StatusForbidden, "destination host access denied")
				return
			}
		}
		created, err := s.services.Transfers.Create(request.Context(), task)
		if err != nil {
			s.recordAudit(request.Context(), user, "transfer.create", task.SourceHostID, "", "failed", "transfer creation failed")
			writeAPIError(writer, http.StatusForbidden, "host access denied")
			return
		}
		s.recordAudit(request.Context(), user, "transfer.create", created.SourceHostID, created.ID, "success", "transfer created")
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": created})
		return
	}
	if request.Method == http.MethodGet {
		id := transferPathID(request.URL.Path)
		if id == "" {
			items, listErr := s.services.Transfers.List(request.Context(), user.ID, transfer.Status(request.URL.Query().Get("status")))
			if listErr != nil {
				writeAPIError(writer, http.StatusInternalServerError, "transfer list failed")
				return
			}
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "tasks": items})
			return
		}
		task, err := s.services.Transfers.Get(request.Context(), id)
		if err != nil || task.UserID != user.ID {
			writeAPIError(writer, http.StatusNotFound, "transfer not found")
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "task": task})
		return
	}
	writer.WriteHeader(http.StatusMethodNotAllowed)
}

func transferPathID(path string) string {
	trimmed := strings.Trim(path, "/")
	parts := strings.Split(trimmed, "/")
	for i, part := range parts {
		if part == "transfers" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	return ""
}

type monitoringHistorian interface {
	History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
}

func (s *Server) monitorAPIPhase21(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	const prefix = "/api/v4/hosts/"
	remainder := strings.TrimPrefix(request.URL.Path, prefix)
	endpoint := ""
	switch {
	case strings.HasSuffix(remainder, "/agent/registration-token"):
		s.agentRegistrationToken(writer, request, strings.TrimSuffix(remainder, "/agent/registration-token"))
		return
	case strings.HasSuffix(remainder, "/monitor/current"):
		endpoint, remainder = "current", strings.TrimSuffix(remainder, "/monitor/current")
	case strings.HasSuffix(remainder, "/monitor/history"):
		endpoint, remainder = "history", strings.TrimSuffix(remainder, "/monitor/history")
	default:
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	hostID := strings.TrimSuffix(remainder, "/")
	if hostID == "" || strings.Contains(hostID, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid host")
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
	hostUser := hosts.User{ID: user.ID, Role: user.Role}
	if _, err := s.services.Hosts.AuthorizeHost(hostUser, hostID); err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	if s.services.Monitor == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "monitoring unavailable")
		return
	}
	if endpoint == "history" {
		history, ok := s.services.Monitor.(monitoringHistorian)
		if !ok {
			writeAPIError(writer, http.StatusServiceUnavailable, "monitoring history unavailable")
			return
		}
		points, err := history.History(request.Context(), hostID, request.URL.Query().Get("range"))
		if err != nil {
			writeAPIError(writer, http.StatusBadGateway, "monitoring history unavailable")
			return
		}
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "range": monitoring.ParseHistoryRange(request.URL.Query().Get("range")).Name, "points": points})
		return
	}
	sample, err := s.services.Monitor.Collect(request.Context(), hostUser, hostID)
	if err != nil {
		status, message := monitorErrorStatus(err)
		writeAPIError(writer, status, message)
		return
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "sample": sample})
}

func (s *Server) agentRegistrationToken(writer http.ResponseWriter, request *http.Request, hostID string) {
	if request.Method != http.MethodPost || strings.Trim(hostID, "/") == "" {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil || user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, strings.Trim(hostID, "/"))
	if err != nil || s.services.Agents == nil {
		writeAPIError(writer, http.StatusBadRequest, "agent host is unavailable")
		return
	}
	record, id, token, err := s.services.Agents.Issue(request.Context(), host, 15*time.Minute)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "could not issue registration token")
		return
	}
	_ = record
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "agentId": id, "hostId": host.ID, "registrationToken": token, "expiresInSeconds": 900, "installCommand": s.windowsInstallCommand(request, token)})
}

// agentEnrollmentToken issues a one-time capability without requiring a pre-created Host.
func (s *Server) agentEnrollmentToken(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.Agents == nil {
		writer.WriteHeader(http.StatusNotFound)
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
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	token, enrollment, err := s.services.Agents.IssueEnrollment(request.Context(), user.ID, 15*time.Minute)
	if err != nil {
		writeAPIError(writer, http.StatusInternalServerError, "could not issue enrollment token")
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "registrationToken": token, "expiresAt": enrollment.ExpiresAt, "installCommand": s.windowsInstallCommand(request, token)})
}

func (s *Server) windowsInstallCommand(request *http.Request, token string) string {
	panelScheme := "http"
	if s.services.ProxyPolicy.IsHTTPS(request) {
		panelScheme = "https"
	}
	panelURL := panelScheme + "://" + request.Host
	agentURI, agentSHA := strings.TrimSpace(os.Getenv("PANEL_V4_WINDOWS_AGENT_URI")), strings.TrimSpace(os.Getenv("PANEL_V4_WINDOWS_AGENT_SHA256"))
	if !validArtifactURL(agentURI) || !validSHA256(agentSHA) {
		return ""
	}
	bootstrapURL := panelURL + "/api/v8/agent/windows/bootstrap.ps1"
	return "$p=Join-Path $env:TEMP ('server-panel-v4-bootstrap-'+[guid]::NewGuid().ToString('N')+'.ps1'); Invoke-WebRequest -UseBasicParsing " + powerShellSingleQuote(bootstrapURL) + " -OutFile $p; & $p -PanelUrl " + powerShellSingleQuote(panelURL) + " -AgentUri " + powerShellSingleQuote(agentURI) + " -AgentSha256 " + powerShellSingleQuote(agentSHA) + " -RegistrationToken " + powerShellSingleQuote(token)
}

func powerShellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func validArtifactURL(raw string) bool {
	value, err := url.Parse(raw)
	return err == nil && (value.Scheme == "http" || value.Scheme == "https") && value.Host != "" && value.User == nil && value.Fragment == ""
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, character := range value {
		if !(character >= '0' && character <= '9') && !(character >= 'a' && character <= 'f') && !(character >= 'A' && character <= 'F') {
			return false
		}
	}
	return true
}

func (s *Server) windowsBootstrapScript(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := os.ReadFile(filepath.Join("deploy", "agent", "install-windows.ps1"))
	if err != nil {
		writeAPIError(writer, http.StatusNotFound, "Windows bootstrap is unavailable")
		return
	}
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	_, _ = writer.Write(body)
}
func decodeAgentRequest(writer http.ResponseWriter, request *http.Request, destination any) bool {
	request.Body = http.MaxBytesReader(writer, request.Body, 1<<20)
	if request.Header.Get("Content-Type") != "" && !strings.Contains(request.Header.Get("Content-Type"), "application/json") {
		writeAPIError(writer, http.StatusUnsupportedMediaType, "JSON is required")
		return false
	}
	if json.NewDecoder(request.Body).Decode(destination) != nil {
		writeAPIError(writer, http.StatusBadRequest, "invalid agent payload")
		return false
	}
	return true
}
func validEnvelope(value protocol.Envelope) bool {
	if value.ProtocolVersion != protocol.Version || value.AgentID == "" || value.HostID == "" || value.AgentVersion == "" || value.Timestamp == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value.Timestamp)
	return err == nil
}
func validEnrollmentEnvelope(value protocol.Envelope) bool {
	if value.ProtocolVersion != protocol.Version || value.AgentID == "" || value.AgentVersion == "" || value.HostID != "" || value.Timestamp == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value.Timestamp)
	return err == nil
}
func observedRemoteAddress(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err == nil {
		return host
	}
	return strings.TrimSpace(request.RemoteAddr)
}
func agentCredential(request *http.Request) string {
	value := request.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Agent ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(value, "Agent "))
}
func (s *Server) agentRegister(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.Agents == nil {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	var payload protocol.RegisterRequest
	if !decodeAgentRequest(writer, request, &payload) || (!validEnvelope(payload.Envelope) && !validEnrollmentEnvelope(payload.Envelope)) {
		writeAPIError(writer, http.StatusBadRequest, "invalid registration envelope")
		return
	}
	if s.services.Database != nil {
		var agentCount int
		if countErr := s.services.Database.QueryRowContext(request.Context(), "SELECT COUNT(*) FROM agents").Scan(&agentCount); countErr == nil {
			if licenseErr := s.validateLicenseCapacity(request.Context(), agentCount+1, 0); licenseErr != nil {
				writeAPIError(writer, http.StatusForbidden, "license agent limit exceeded")
				return
			}
		}
	}
	if payload.HostID == "" {
		result, host, err := s.services.Agents.RegisterEnrollment(request.Context(), payload, s.services.ProxyPolicy.ClientAddress(request))
		if err != nil {
			writeAPIError(writer, http.StatusUnauthorized, "agent enrollment rejected")
			return
		}
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "agentId": result.AgentID, "hostId": result.HostID, "credential": result.Credential, "host": map[string]any{"name": host.Name, "address": host.Address, "connectionMode": "agent"}})
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: "agent", Role: "admin"}, payload.HostID)
	if err != nil {
		writeAPIError(writer, http.StatusForbidden, "agent host is unavailable")
		return
	}
	result, err := s.services.Agents.Register(request.Context(), payload, host)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "agent registration rejected")
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "agentId": result.AgentID, "hostId": result.HostID, "credential": result.Credential})
}
func (s *Server) authenticatedAgent(request *http.Request, envelope protocol.Envelope) (hosts.Host, bool) {
	host, _, ok := s.authenticatedAgentRecord(request, envelope)
	return host, ok
}

func (s *Server) authenticatedAgentRecord(request *http.Request, envelope protocol.Envelope) (hosts.Host, agent.Record, bool) {
	if !validEnvelope(envelope) || s.services.Agents == nil {
		return hosts.Host{}, agent.Record{}, false
	}
	record, err := s.services.Agents.Authenticate(request.Context(), envelope.AgentID, agentCredential(request), envelope.HostID)
	if err != nil || record.HostID != envelope.HostID {
		return hosts.Host{}, agent.Record{}, false
	}
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: "agent", Role: "admin"}, envelope.HostID)
	if err != nil || host.ConnectionMode != "agent" || !host.Enabled {
		return hosts.Host{}, agent.Record{}, false
	}
	return host, record, true
}

func hasAgentCapability(capabilities []string, wanted string) bool {
	for _, capability := range capabilities {
		if strings.EqualFold(strings.TrimSpace(capability), wanted) {
			return true
		}
	}
	return false
}
func (s *Server) agentHeartbeat(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload protocol.HeartbeatRequest
	if !decodeAgentRequest(writer, request, &payload) || !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid heartbeat envelope")
		return
	}
	if _, ok := s.authenticatedAgent(request, payload.Envelope); !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	}
	previousStatus := ""
	if previous, readErr := s.services.Agents.ByHost(request.Context(), payload.HostID); readErr == nil {
		previousStatus = previous.Status
	}
	record, err := s.services.Agents.Heartbeat(request.Context(), payload)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "heartbeat failed")
		return
	}
	if s.services.Alerts != nil {
		// A successful authenticated heartbeat is the authoritative recovery
		// signal for Agent-offline rules; no browser timer is involved.
		_ = s.services.Alerts.EvaluateAvailability(request.Context(), hosts.User{ID: "agent", Role: "admin"}, payload.HostID, "agent_offline", true)
	}
	if s.services.LogCenter != nil {
		_ = s.services.LogCenter.Record(request.Context(), logcenter.Entry{Source: "agent", Level: "info", HostID: payload.HostID, Message: "agent heartbeat received"})
	}
	s.PublishRuntimeEvent("agent.changed")
	if previousStatus != "online" {
		s.PublishHostRuntimeEvent(payload.HostID, runtimecontract.RuntimeEventHostOnline)
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "status": record.Status, "agentVersion": record.Version, "protocolVersion": protocol.Version, "protocolCompatible": agentVersionCompatible(record.Version)})
}
func (s *Server) agentMetrics(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload protocol.MetricsRequest
	if !decodeAgentRequest(writer, request, &payload) || !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid metrics envelope")
		return
	}
	if _, ok := s.authenticatedAgent(request, payload.Envelope); !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	}
	previousStatus := ""
	if previous, readErr := s.services.Agents.ByHost(request.Context(), payload.HostID); readErr == nil {
		previousStatus = previous.Status
	}
	record, err := s.services.Agents.SaveMetrics(request.Context(), payload)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "metrics failed")
		return
	}
	if s.services.LogCenter != nil {
		_ = s.services.LogCenter.Record(request.Context(), logcenter.Entry{Source: "agent", Level: "info", HostID: payload.HostID, Message: "agent metrics received"})
	}
	s.PublishRuntimeEvent("agent.changed")
	s.PublishHostRuntimeEvent(payload.HostID, runtimecontract.RuntimeEventHostMetricsChanged)
	if previousStatus != "online" {
		s.PublishHostRuntimeEvent(payload.HostID, runtimecontract.RuntimeEventHostOnline)
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "status": record.Status, "agentVersion": record.Version, "protocolVersion": protocol.Version, "protocolCompatible": agentVersionCompatible(record.Version)})
}

func (s *Server) agentInventory(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.Inventory == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host inventory unavailable")
		return
	}
	var payload protocol.InventoryRequest
	if !decodeAgentRequest(writer, request, &payload) || !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid inventory envelope")
		return
	}
	if _, record, ok := s.authenticatedAgentRecord(request, payload.Envelope); !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	} else if !hasAgentCapability(record.Identity.Capabilities, "inventory") {
		writeAPIError(writer, http.StatusForbidden, "agent inventory capability is not registered")
		return
	}
	items := make([]inventory.Item, 0, len(payload.Inventory))
	for _, item := range payload.Inventory {
		items = append(items, inventory.Item{Category: item.Category, Key: item.Key, Value: item.Value})
	}
	if err := s.persistInventory(request.Context(), payload.HostID, items); err != nil {
		writeAPIError(writer, http.StatusBadRequest, "agent inventory is invalid")
		return
	}
	s.PublishRuntimeEvent("host.capabilities_changed")
	_ = json.NewEncoder(writer).Encode(protocol.InventoryResponse{Success: true, Accepted: len(items)})
}

func monitorErrorStatus(err error) (int, string) {
	if errors.Is(err, hosts.ErrDenied) {
		return http.StatusForbidden, "host access denied"
	}
	if errors.Is(err, remote.ErrAgentChannelRequired) {
		return http.StatusConflict, "host requires agent channel"
	}
	if errors.Is(err, remote.ErrTimeout) {
		return http.StatusGatewayTimeout, "monitoring timed out"
	}
	return http.StatusBadGateway, "monitoring unavailable"
}

func (s *Server) pagePhase21(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Path == "/ai" || request.URL.Path == "/agents" {
		http.Redirect(writer, request, "/servers#/connect", http.StatusFound)
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	if (request.URL.Path == "/settings" || request.URL.Path == "/backups" || request.URL.Path == "/license" || request.URL.Path == "/diagnostics" || request.URL.Path == "/updates") && user.Role != "admin" {
		http.Error(writer, "admin access required", http.StatusForbidden)
		return
	}
	session, err := s.services.Auth.Session(request.Context(), cookie.Value)
	if err != nil {
		http.Redirect(writer, request, "/login", http.StatusFound)
		return
	}
	visible, err := s.services.Hosts.AccessibleHosts(hosts.User{ID: user.ID, Role: user.Role})
	if err != nil {
		http.Error(writer, "host list is unavailable", http.StatusInternalServerError)
		return
	}
	requestedHost := request.URL.Query().Get("host")
	selection := hosts.ResolveSelected(visible, requestedHost, session.SelectedHostID)
	if requestedHost != "" && selection.Host == nil {
		_ = s.services.Auth.SetSelectedHost(request.Context(), cookie.Value, "")
		http.Error(writer, "host access denied", http.StatusForbidden)
		return
	}
	if selection.PersistID != "" || (selection.Host == nil && session.SelectedHostID != "") {
		if err := s.services.Auth.SetSelectedHost(request.Context(), cookie.Value, selection.PersistID); err != nil {
			http.Error(writer, "unable to save the selected host", http.StatusInternalServerError)
			return
		}
	}
	var currentSample *monitoring.Sample
	monitorError := ""
	var dashboardSnapshot *dashboard.Snapshot
	dashboardError := ""
	inventoryEnabled := false
	dockerEnabled := false
	if selection.Host != nil && selection.Host.ConnectionMode == "agent" && s.services.Agents != nil {
		if record, agentErr := s.services.Agents.ByHost(request.Context(), selection.Host.ID); agentErr == nil {
			linuxAgent := strings.Contains(strings.ToLower(selection.Host.OS), "linux") || strings.Contains(strings.ToLower(record.Identity.OS), "linux")
			inventoryEnabled = linuxAgent && hasAgentCapability(record.Identity.Capabilities, "inventory")
			dockerEnabled = linuxAgent && record.Status == "online" && hasAgentCapability(record.Identity.Capabilities, dockerservice.Capability)
		}
	}
	if selection.Host != nil && selection.Host.ConnectionMode == "direct" && strings.Contains(strings.ToLower(selection.Host.OS), "linux") && s.services.DockerController != nil && s.services.DockerController.Direct != nil && s.services.DockerController.SSH != nil && s.services.DockerController.HostKey != nil {
		dockerEnabled = true
	}
	if request.URL.Path == "/dashboard" && s.services.Dashboard != nil {
		snapshot, dashboardErr := s.services.Dashboard.Snapshot(request.Context(), hosts.User{ID: user.ID, Role: user.Role})
		if dashboardErr != nil {
			dashboardError = "当前聚合数据暂不可用"
		} else {
			dashboardSnapshot = &snapshot
		}
	}
	if request.URL.Path == "/monitor" && selection.Host != nil && s.services.Monitor != nil {
		sample, collectErr := s.services.Monitor.Collect(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, selection.Host.ID)
		if collectErr != nil {
			monitorError = "当前监控暂不可用"
		} else {
			currentSample = &sample
		}
	}
	view := s.serversPage
	if request.URL.Path == "/servers" {
		view = s.serversPage
	} else if request.URL.Path == "/dashboard" {
		view = s.dashboardShell
	} else if request.URL.Path == "/host-operations" || request.URL.Path == "/services" || request.URL.Path == "/processes" || request.URL.Path == "/ports" {
		view = s.operationsShell
	} else if request.URL.Path == "/software" {
		view = s.softwareShell
	} else if request.URL.Path == "/docker" {
		view = s.dockerShell
	} else if request.URL.Path == "/cron" || request.URL.Path == "/network" || request.URL.Path == "/security" || request.URL.Path == "/database" {
		view = s.linuxToolsShell
	} else if request.URL.Path == "/apps" {
		view = s.appCenterShell
	} else if request.URL.Path == "/websites" {
		view = s.websiteShell
	} else if request.URL.Path == "/plugins" {
		view = s.pluginsShell
	} else if request.URL.Path == "/host-groups" {
		view = s.hostGroupsShell
	} else if request.URL.Path == "/automation" {
		view = s.automationShell
	} else if request.URL.Path == "/diagnostics" {
		view = s.diagnosticsShell
	} else if request.URL.Path == "/updates" {
		view = s.updatesShell
	} else if request.URL.Path == "/alerts" {
		view = s.alertsShell
	} else if request.URL.Path == "/settings" {
		view = s.settingsShell
	} else if request.URL.Path == "/audit" {
		view = s.auditShell
	} else if request.URL.Path == "/tasks" {
		view = s.taskCenterShell
	} else if request.URL.Path == "/system-logs" {
		view = s.systemLogsShell
	} else if request.URL.Path == "/health-checks" {
		view = s.healthChecksShell
	} else if request.URL.Path == "/backups" {
		view = s.backupsShell
	} else if request.URL.Path == "/license" {
		view = s.licenseShell
	}
	terminalURL, terminalTransport, filesURL := "", "", ""
	if selection.Host != nil {
		if selection.Host.ConnectionMode == "agent" {
			filesURL = "/ws/v8/agent?hostId=" + url.QueryEscape(selection.Host.ID) + "&purpose=file"
			purpose := "shell"
			if s.services.Agents != nil {
				if record, readErr := s.services.Agents.ByHost(request.Context(), selection.Host.ID); readErr == nil && strings.Contains(strings.ToLower(record.Identity.OS), "windows") {
					purpose = "powershell"
				}
			}
			terminalURL = "/ws/v8/agent?hostId=" + url.QueryEscape(selection.Host.ID) + "&purpose=" + purpose
			terminalTransport = "agent"
		} else if selection.Host.ConnectionMode == "direct" || selection.Host.ConnectionMode == "" {
			terminalURL = "/ws/v8/terminal?hostId=" + url.QueryEscape(selection.Host.ID)
			terminalTransport = "direct"
			if directFiles, ok := s.services.DirectFiles.(interface{ Available(string) bool }); ok && directFiles.Available(selection.Host.ID) {
				filesURL = "/ws/v8/files?hostId=" + url.QueryEscape(selection.Host.ID)
			}
		}
	}
	if request.URL.Path == "/monitor" {
		view = s.monitorShell
	} else if request.URL.Path == "/terminal" {
		view = s.terminalShell
	} else if request.URL.Path == "/files" {
		view = s.filesShell
	} else if request.URL.Path == "/transfers" {
		if filesURL == "" {
			view = s.uploadUnavailableShell
		} else {
			view = s.uploadShell
		}
	} else if request.URL.Path == "/remote-desktop" {
		view = s.desktopShell
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	data := map[string]any{"User": user, "Hosts": visible, "Selected": selection.Host, "InventoryEnabled": inventoryEnabled, "DockerEnabled": dockerEnabled, "SelectionNotice": selection.Notice, "Page": request.URL.Path, "Now": time.Now().Format("2006-01-02 15:04"), "Monitor": currentSample, "MonitorError": monitorError, "Dashboard": dashboardSnapshot, "DashboardError": dashboardError, "OperationArea": operationArea(request.URL.Path), "LinuxTool": strings.TrimPrefix(request.URL.Path, "/"), "TerminalURL": terminalURL, "TerminalTransport": terminalTransport, "FilesURL": filesURL, "Title": request.URL.Path, "Route": productionRoute(request.URL.Path), "Navigation": productionNavigation()}
	if err := s.renderUnifiedPage(writer, request.URL.Path, data, view); err != nil {
		http.Error(writer, "page rendering failed", http.StatusInternalServerError)
	}
}

func operationArea(path string) string {
	switch path {
	case "/services":
		return "services"
	case "/processes":
		return "processes"
	case "/ports":
		return "ports"
	default:
		return "overview"
	}
}

// hostWorkspace adapts the legacy host-detail URLs to the same Go-rendered
// pages. The selected host remains session-owned; the URL is only a request
// for a host and is checked by pagePhase21 through AccessibleHosts.
func (s *Server) hostWorkspace(writer http.ResponseWriter, request *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(request.URL.Path, "/hosts/"), "/"), "/")
	if len(parts) != 2 || parts[0] == "" {
		http.NotFound(writer, request)
		return
	}
	routes := map[string]string{"overview": "/dashboard", "monitoring": "/monitor", "terminal": "/terminal", "files": "/files", "transfers": "/transfers", "software": "/software", "docker": "/docker", "operations": "/host-operations", "remote-desktop": "/remote-desktop"}
	if parts[1] == "overview" {
		s.hostWorkspaceOverview(writer, request, parts[0])
		return
	}
	page, ok := routes[parts[1]]
	if !ok {
		http.NotFound(writer, request)
		return
	}
	clone := request.Clone(request.Context())
	clone.URL.Path = page
	clone.URL.RawPath = ""
	clone.URL.RawQuery = "host=" + url.QueryEscape(parts[0])
	s.pagePhase21(writer, clone)
}

func (s *Server) monitorCurrent(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	const prefix = "/api/v4/hosts/"
	remainder := strings.TrimPrefix(request.URL.Path, prefix)
	if !strings.HasSuffix(remainder, "/monitor/current") {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	hostID := strings.TrimSuffix(remainder, "/monitor/current")
	hostID = strings.TrimSuffix(hostID, "/")
	if hostID == "" || strings.Contains(hostID, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid host")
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
	if s.services.Monitor == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "monitoring unavailable")
		return
	}
	sample, err := s.services.Monitor.Collect(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID)
	if err != nil {
		status := http.StatusBadGateway
		message := "monitoring unavailable"
		if errors.Is(err, hosts.ErrDenied) {
			status, message = http.StatusForbidden, "host access denied"
		} else if errors.Is(err, remote.ErrAgentChannelRequired) {
			status, message = http.StatusConflict, "host requires agent channel"
		} else if errors.Is(err, remote.ErrTimeout) {
			status, message = http.StatusGatewayTimeout, "monitoring timed out"
		}
		writeAPIError(writer, status, message)
		return
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "sample": sample})
}

func writeAPIError(writer http.ResponseWriter, status int, message string) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": false, "message": message})
}
func (s *Server) home(writer http.ResponseWriter, request *http.Request) {
	http.Redirect(writer, request, "/servers", http.StatusFound)
}
func (s *Server) login(writer http.ResponseWriter, request *http.Request) {
	if request.Method == http.MethodGet {
		renderLogin(writer, "")
		return
	}
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 8<<10)
	if err := request.ParseForm(); err != nil {
		http.Error(writer, "登录请求无效", http.StatusBadRequest)
		return
	}
	session, _, err := s.services.Auth.Login(request.Context(), request.FormValue("username"), request.FormValue("password"))
	if err != nil {
		s.recordAudit(request.Context(), auth.User{ID: "unknown", Username: request.FormValue("username"), Role: "unknown"}, "auth.login", "", "", "failed", "authentication failed")
		renderLogin(writer, "用户名或密码错误")
		return
	}
	if user, userErr := s.services.Auth.CurrentUser(request.Context(), session.Token); userErr == nil {
		s.recordAudit(request.Context(), user, "auth.login", "", "", "success", "login succeeded")
	}
	http.SetCookie(writer, &http.Cookie{Name: sessionCookie, Value: session.Token, Path: "/", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, Expires: session.ExpiresAt})
	http.Redirect(writer, request, "/servers", http.StatusFound)
}
func (s *Server) logout(writer http.ResponseWriter, request *http.Request) {
	if cookie, err := request.Cookie(sessionCookie); err == nil {
		if user, userErr := s.services.Auth.CurrentUser(request.Context(), cookie.Value); userErr == nil {
			s.recordAudit(request.Context(), user, "auth.logout", "", "", "success", "logout succeeded")
		}
		if err := s.services.Auth.Logout(request.Context(), cookie.Value); err != nil {
			http.Error(writer, "退出登录失败，请重试", http.StatusInternalServerError)
			return
		}
	}
	http.SetCookie(writer, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, MaxAge: -1})
	http.Redirect(writer, request, "/login", http.StatusFound)
}

func (s *Server) secureCookie(request *http.Request) bool {
	return s.services.ProxyPolicy.IsHTTPS(request)
}

// revalidatingFileServer serves a directory but forces browsers to revalidate
// every request (Cache-Control: no-cache) so a redeploy never leaves clients on
// stale JS/CSS. ETag/Last-Modified still make revalidation cheap.
func revalidatingFileServer(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Cache-Control", "no-cache")
		fs.ServeHTTP(writer, request)
	})
}

func revalidatingFSFileServer(filesystem fs.FS) http.Handler {
	fsHandler := http.FileServer(http.FS(filesystem))
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Cache-Control", "no-cache")
		fsHandler.ServeHTTP(writer, request)
	})
}

func ValidateStaticDir(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("static directory is not a directory")
	}
	return nil
}
func renderLogin(writer http.ResponseWriter, message string) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	_ = template.Must(template.New("login").Parse(productionLoginTemplate)).Execute(writer, map[string]string{"Message": message})
}
