// Package web renders the V8 application from server-owned authentication and Host state.
package web

import (
	"context"
	"crypto/sha1"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/autopilot"
	"github.com/dapenginfo/server-panel-v4/internal/dbpitr"
	"github.com/dapenginfo/server-panel-v4/internal/guard"
	"github.com/dapenginfo/server-panel-v4/internal/remedy"
	"github.com/dapenginfo/server-panel-v4/internal/restoredrill"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/aieval"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/aireadiness"
	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/apitoken"
	"github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auditcase"
	"github.com/dapenginfo/server-panel-v4/internal/auditexport"
	"github.com/dapenginfo/server-panel-v4/internal/auditholds"
	"github.com/dapenginfo/server-panel-v4/internal/auditrules"
	"github.com/dapenginfo/server-panel-v4/internal/auditseal"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/backup"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/batchexec"
	"github.com/dapenginfo/server-panel-v4/internal/blueprint"
	"github.com/dapenginfo/server-panel-v4/internal/changetrack"
	"github.com/dapenginfo/server-panel-v4/internal/clientdiag"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/cronlog"
	"github.com/dapenginfo/server-panel-v4/internal/dashboard"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	deploymentruntime "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/desktopaccounts"
	"github.com/dapenginfo/server-panel-v4/internal/directfile"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/dockerops"
	"github.com/dapenginfo/server-panel-v4/internal/dockerstats"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	"github.com/dapenginfo/server-panel-v4/internal/fileops"
	"github.com/dapenginfo/server-panel-v4/internal/gitdeploy"
	"github.com/dapenginfo/server-panel-v4/internal/healthcheck"
	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hostmeta"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/insight"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/license"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/logcenter"
	"github.com/dapenginfo/server-panel-v4/internal/marketrun"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
	"github.com/dapenginfo/server-panel-v4/internal/mcpserver"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"github.com/dapenginfo/server-panel-v4/internal/panellog"
	"github.com/dapenginfo/server-panel-v4/internal/panelmigrate"
	"github.com/dapenginfo/server-panel-v4/internal/paneltls"
	"github.com/dapenginfo/server-panel-v4/internal/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/portmap"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/dapenginfo/server-panel-v4/internal/runbook"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	"github.com/dapenginfo/server-panel-v4/internal/secnotice"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
	agentv8service "github.com/dapenginfo/server-panel-v4/internal/service/agent"
	appcenterv8service "github.com/dapenginfo/server-panel-v4/internal/service/appcenter"
	deploymentv8service "github.com/dapenginfo/server-panel-v4/internal/service/deployment"
	dockerv8service "github.com/dapenginfo/server-panel-v4/internal/service/docker"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/sitessl"
	"github.com/dapenginfo/server-panel-v4/internal/smoke"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/dapenginfo/server-panel-v4/internal/termrec"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"golang.org/x/crypto/ssh"
)

const sessionCookie = "panel_v4_session"

type Services struct {
	Database     *sql.DB
	DatabasePath string
	Auth         *auth.Service
	Credentials  *credentials.Resolver
	SSH          *remote.SSHClient
	HostKey      ssh.HostKeyCallback
	// DirectFileRoots bounds Direct SSH file access and directory backups.
	DirectFileRoots map[string][]string
	// DirectDesktopDial reaches a Direct SSH host's loopback VNC port.
	DirectDesktopDial func(ctx context.Context, user hosts.User, hostID string, port int) (net.Conn, error)
	Hosts             *hosts.AccessResolver
	HostManager       *hosts.Service
	Dashboard         *dashboard.Service
	Operations        *hostoperations.Service
	Audit             *audit.Service
	StaticDir         string
	StaticFS          fs.FS
	ProxyPolicy       TrustedProxyPolicy
	Monitor           monitoringCollector
	// Metrics is the bounded Prometheus scrape registry. It is separate from
	// the user-facing monitoring service so an unavailable Prometheus backend
	// cannot block login, hosts, terminal or task operations.
	Metrics             *monitoring.MetricRegistry
	Prometheus          *monitoring.PrometheusManager
	Terminal            http.Handler
	DirectFiles         http.Handler
	DirectFileAccess    interface{ Available(hostID string) bool }
	Agents              *agent.Repository
	AgentTunnel         *agenttunnel.Manager
	AgentSessions       *agentsession.Manager
	HostConnections     *hostconnection.Manager
	Transfers           *transfer.Service
	TransferCoordinator *transfer.Coordinator
	RemoteDesktop       *remote.RemoteDesktopService
	// BrowserRDP renders RDP sessions in the browser through guacd.
	BrowserRDP *agenttunnel.RDPBridge
	Software   *software.Service
	Market     *marketrun.Service
	K8s        *k8s.Service
	PortMap    *portmap.Service
	Security   *security.Service
	Probe      *probe.Service
	// PanelTLS serves the panel over HTTPS; AgentTransports records which
	// Agents still report over plain HTTP.
	PanelTLS        *paneltls.Manager
	AgentTransports *paneltls.Transports
	// Smoke is the post-upgrade gate upgrade.sh calls on loopback.
	Smoke           *smoke.Runner
	SiteSSL         *sitessl.Service
	CronLogs        *cronlog.Service
	GitDeploy       *gitdeploy.Service
	DockerStats     *dockerstats.Service
	TopHistory      *monitoring.TopHistory
	Rollup          *monitoring.Rollup
	DesktopAccounts *desktopaccounts.Service
	AIAutomation    *aiauto.Service
	MCPClient       *mcpserver.Client
	// AIEvals runs model evaluations (plan A8).
	AIEvals   *aieval.Runner
	MCPServer *mcpserver.Server
	Alerts    *alerts.Service
	// AlertHub is the one path every alert takes to the channels and the AI.
	AlertHub *alerthub.Hub
	// APITokens are personal bearer tokens for scripts and tools.
	APITokens *apitoken.Service
	// TermRec records web terminal sessions (output only).
	TermRec *termrec.Store
	// ClientDiagnostics keeps diagnostics uploaded by the Windows client (C10).
	ClientDiagnostics *clientdiag.Store
	// PanelMigration moves the panel to another server.
	PanelMigration *panelmigrate.Service
	// PanelLog holds the panel's recent log lines for the settings page.
	PanelLog *panellog.Ring
	// HostExec runs one command on a host (shared with the AI tools).
	HostExec *hostexec.Executor
	// AIWorkspaceFiles reads AI workspaces for the workspace window (AG3).
	AIWorkspaceFiles api.AIWorkspaceFiles
	// AIPreviews serves workspace previews at /ai-preview/{token}/ (AG6).
	AIPreviews AIPreviews
	// Runbooks runs runbooks' executable steps as tasks.
	Runbooks *runbook.Runner
	// Batches runs one command on several hosts as a task.
	Batches *batchexec.Service
	// Files is the file manager's recycle bin, search, permissions,
	// archive jobs and edit history.
	Files *fileops.Service
	// DockerOps is volumes, live limits, cleanup, events and container
	// files through the host command channel.
	DockerOps *dockerops.Service
	// Remedies suggests and runs fixes for alerts; Autopilot is the daily
	// brief, quiet hours and the autonomy settings.
	Remedies  *remedy.Service
	Autopilot *autopilot.Service
	// Duty is the dashboard's duty card and the daily handover (design D).
	Duty *duty.Service
	// Trials put a change on probation and revert it when it gets worse (F2).
	Trials *trial.Service
	// LogAudit keeps the host events Agents ship (log audit LA1).
	LogAudit *logaudit.Service
	// OpLogs keeps the operational logs Agents ship (log audit LA3).
	OpLogs *oplog.Store
	// AuditRules runs the detection rules; AuditCases keeps investigations
	// (log audit LA4).
	AuditRules *auditrules.Engine
	AuditCases *auditcase.Store
	// AuditHolds, AuditSeals, AuditArchive and AuditExport protect the audit
	// records themselves (log audit LA5).
	AuditHolds   *auditholds.Store
	AuditSeals   *auditseal.Sealer
	AuditArchive *auditseal.Archiver
	AuditExport  *auditexport.Exporter
	// Recovery is the unified recycle bin: a point before every delete (LA7).
	Recovery *recovery.Service
	// Guard snapshots guarded directories and reports bulk deletes (LA8).
	Guard *guard.Service
	// PITR is database point-in-time recovery (LA8b).
	PITR *dbpitr.Service
	// Blueprints runs the launch recipes (design B).
	Blueprints *blueprint.Runner
	// Drills restores backups into throwaway machines (design V).
	Drills *restoredrill.Runner
	// ChangeRules are the "stop asking about these" rules for outside changes.
	ChangeRules changetrack.RuleStore
	// Insight: disk forecasts and anomalies against each host's normal.
	Insight        *insight.Analyzer
	Settings       *settings.Service
	AI             *ai.Service
	AIOps          *aiops.Service
	AIKnowledge    *aiops.KnowledgeStore
	TaskCenter     *taskcenter.Service
	VMLab          *vmlab.Service
	Notifications  *notification.Service
	NotifyChannels *notification.Channels
	// SystemMail sends account mail (verification, resets, notices).
	SystemMail *sysmail.Mailer
	// SecurityNotices mails owners about security events (account plan A5).
	SecurityNotices      *secnotice.Notifier
	LogCenter            *logcenter.Service
	HealthChecks         *healthcheck.Service
	Inventory            *inventory.Service
	Backups              *backup.Service
	BackupCenter         *backupcenter.Service
	BackupPolicies       *backup.PolicyStore
	License              *license.Service
	Docker               *dockerservice.Service
	DockerController     *dockerservice.Controller
	DockerComposeRoots   []string
	DatabaseService      *databaseservice.Service
	DatabaseBackups      databaseservice.BackupStore
	HostMeta             *hostmeta.Service
	HostPlans            *monitoring.HostPlanStore
	Plugins              *plugin.Service
	RelayRegisterURL     string
	RelayPanelCredential string
	RelayTrustedCAPEM    string
	Deployment           *deploymentv8service.Service
	AppCenter            *appcenterv8service.Service
	MCPRegistry          *mcp.Registry
	MCP                  *mcp.Gateway
	V8Only               bool
}

type monitoringCollector interface {
	Collect(context.Context, hosts.User, string) (monitoring.Sample, error)
}

type appCenterDockerAdapter struct{ service *dockerv8service.Service }

type appCenterDataAdapter struct {
	workspace interface {
		RemoveTree(context.Context, hosts.User, string, string) error
		Mkdir(context.Context, hosts.User, string, string) error
		ManagedRoots(context.Context, hosts.User, string) (deploymentruntime.HostManagedRoots, error)
	}
	// recovery moves the data into the recycle bin instead (LA7).
	recovery *recovery.Service
}

func (a *appCenterDataAdapter) RemoveData(ctx context.Context, actor hosts.User, hostID, path string) error {
	if a == nil || a.workspace == nil {
		return deploymentruntime.ErrExecutorUnavailable
	}
	if a.recovery != nil {
		if handled, err := trashAppData(ctx, a.recovery, actor, hostID, path); handled || err != nil {
			return err
		}
	}
	return a.workspace.RemoveTree(ctx, actor, hostID, path)
}

func (a *appCenterDataAdapter) EnsureDirectory(ctx context.Context, actor hosts.User, hostID, path string) error {
	if a == nil || a.workspace == nil {
		return deploymentruntime.ErrExecutorUnavailable
	}
	return a.workspace.Mkdir(ctx, actor, hostID, path)
}

func (a *appCenterDataAdapter) ManagedRoots(ctx context.Context, actor hosts.User, hostID string) (deploymentruntime.HostManagedRoots, error) {
	if a == nil || a.workspace == nil {
		return deploymentruntime.HostManagedRoots{}, deploymentruntime.ErrExecutorUnavailable
	}
	return a.workspace.ManagedRoots(ctx, actor, hostID)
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

func appCenterTask(task taskcenter.Task) appcenterv8service.DockerMutationTask {
	return appcenterv8service.DockerMutationTask{
		ID: task.ID, UserID: task.UserID, HostID: task.HostID,
		Source: string(task.Source), Status: string(task.Status), Error: task.ErrorMessage,
	}
}

func (a *appCenterDockerAdapter) SubmitDockerMutation(ctx context.Context, actor hosts.User, hostID string, request protocol.DockerRequest, accepted func(appcenterv8service.DockerMutationTask) error) (appcenterv8service.DockerMutationTask, error) {
	if a == nil || a.service == nil {
		return appcenterv8service.DockerMutationTask{}, dockerservice.ErrUnavailable
	}
	task, err := a.service.SubmitMutationWithAccepted(ctx, actor, hostID, request, func(task taskcenter.Task) error {
		if accepted == nil {
			return nil
		}
		return accepted(appCenterTask(task))
	})
	return appCenterTask(task), err
}

func (a *appCenterDockerAdapter) GetDockerTask(ctx context.Context, actor hosts.User, id string) (appcenterv8service.DockerMutationTask, error) {
	if a == nil || a.service == nil {
		return appcenterv8service.DockerMutationTask{}, dockerservice.ErrUnavailable
	}
	task, err := a.service.GetTask(ctx, actor, id)
	if err != nil {
		return appcenterv8service.DockerMutationTask{}, err
	}
	return appCenterTask(task), nil
}

type Server struct {
	// panelHTTPS serves the HTTPS settings and checks the panel certificate.
	panelHTTPS          *api.PanelHTTPSHandler
	services            Services
	mux                 *http.ServeMux
	staticFS            fs.FS
	runtimeMeta         runtimecontract.Metadata
	runtimeEvents       *runtimecontract.Broker
	runtimeShutdown     chan struct{}
	runtimeShutdownOnce sync.Once
	frontendManifestOK  bool
	v8Gateway           *v8server.Gateway
	loginRateLimit      *v8server.RateLimiter
	v8WSRateLimit       *v8server.RateLimiter
	v8AgentRateLimit    *v8server.RateLimiter
	moduleReadiness     *aireadiness.Registry
	agentCapabilities   *agentv8service.Service
	notificationSlots   chan struct{}
	qrLogins            qrLoginStore
}

func newAgentCapabilitiesService(services Services) *agentv8service.Service {
	directCapabilities := directCapabilityNames(services)
	var agents agentv8service.AgentReader
	if services.Agents != nil {
		agents = services.Agents
	}
	var inventoryReader agentv8service.InventoryReader
	if services.Inventory != nil {
		inventoryReader = services.Inventory
	}
	var softwareReader agentv8service.SoftwareInventoryReader
	if services.Software != nil {
		softwareReader = services.Software
	}
	var auditRecorder audit.Recorder
	if services.Audit != nil {
		auditRecorder = services.Audit
	}
	return agentv8service.NewService(services.Hosts, agents, inventoryReader, agentv8service.Options{
		Operations: services.Operations, Monitor: services.Monitor, Software: softwareReader,
		Audit: auditRecorder, DirectCapabilities: directCapabilities, DirectFileAccess: services.DirectFileAccess,
	})
}

// directCapabilityNames reports which structured V8 subsystems are wired into
// this server process. Per-host authorization and live connection errors are
// still enforced by those services when an operation runs; a capability must
// not be hidden merely because its executor is not an Operations service.
func directCapabilityNames(services Services) []string {
	capabilities := make([]string, 0, 10)
	if services.Monitor != nil {
		capabilities = append(capabilities, "monitoring")
	}
	if services.Terminal != nil {
		capabilities = append(capabilities, "terminal")
	}
	if services.Software != nil {
		capabilities = append(capabilities, "software")
	}
	if services.Operations != nil {
		capabilities = append(capabilities, "services", "processes", "ports", "network", "cron", "websites", "databases")
	}
	return capabilities
}

func NewServer(services Services) *Server {
	if services.VMLab == nil && services.Database != nil {
		services.VMLab = newVMLabService(services.Database, services.TaskCenter, services.Audit)
	}
	if services.VMLab != nil {
		services.VMLab.Credentials = services.Credentials
		services.VMLab.HostManager = services.HostManager
		services.VMLab.HostGrants = services.Auth
		services.VMLab.GuestVerifier = vmlabGuestVerifier{client: services.SSH, hostKey: services.HostKey}
		if handler, ok := services.DirectFiles.(*directfile.Handler); ok {
			handler.RootProvider = services.VMLab
		}
	}
	if services.VMLab != nil && services.TaskCenter != nil {
		services.TaskCenter.RegisterSourceAdapter(taskcenter.SourceVMLab, vmlab.TaskAdapter{Service: services.VMLab})
	}
	if services.Metrics == nil {
		services.Metrics = monitoring.NewMetricRegistry()
	}
	if services.Prometheus == nil {
		prometheusURL := strings.TrimSpace(os.Getenv("PANEL_PROMETHEUS_URL"))
		if prometheusURL == "" {
			prometheusURL = "http://127.0.0.1:9090"
		}
		prometheusMode := monitoring.PrometheusMode(strings.ToUpper(strings.TrimSpace(os.Getenv("PANEL_PROMETHEUS_MODE"))))
		if prometheusMode == "" {
			prometheusMode = monitoring.PrometheusManaged
		}
		if client, err := monitoring.NewPrometheusClient(prometheusURL, nil); err == nil {
			services.Prometheus, _ = monitoring.NewPrometheusManager(prometheusMode, prometheusURL, client)
		}
	}
	appTemplates := appcenter.NewOfficialTemplateRepository()
	var appInstances appcenter.InstanceRepository = appcenter.NewMemoryInstanceRepository()
	var appVault appcenter.SecretVault = appcenter.NewMemorySecretVault()
	if services.Database != nil {
		appInstances = appcenter.NewPostgresInstanceRepository(services.Database)
		// A durable database without the configured encryption resolver must
		// fail closed for secret-bearing templates; never silently downgrade to
		// an in-memory vault that loses credentials on restart.
		appVault = nil
		if services.Credentials != nil {
			appVault = appcenter.NewPostgresSecretVault(services.Database, services.Credentials)
		}
	}
	if services.AppCenter == nil {
		services.AppCenter = appcenterv8service.NewService(appTemplates, appInstances, appVault, services.Hosts, nil, nil, services.Audit)
	}
	if services.AppCenter.ResolveUser == nil && services.Auth != nil {
		authService := services.Auth
		services.AppCenter.ResolveUser = func(ctx context.Context, id string) (hosts.User, error) {
			user, err := authService.User(ctx, id)
			if err != nil {
				return hosts.User{}, err
			}
			if user.MustChangePassword || user.MFASetupRequired {
				return hosts.User{}, auth.ErrUnauthorized
			}
			return hosts.User{ID: user.ID, Role: user.Role}, nil
		}
	}
	fileWorkspace := &deploymentruntime.AgentFileWorkspace{Sessions: services.AgentSessions, Tunnel: services.AgentTunnel}
	composeRoots := append([]string(nil), services.DockerComposeRoots...)
	if len(composeRoots) == 0 {
		composeRoots = append(composeRoots, dockerservice.DefaultComposeRoots...)
	}
	applicationRoots := append(append([]string(nil), composeRoots...), "/opt/server-panel/apps")
	applicationFiles := &deploymentruntime.RoutedFileWorkspace{
		Hosts: services.Hosts,
		Agent: fileWorkspace,
		Direct: &deploymentruntime.DirectFileWorkspace{
			Connections: services.HostConnections,
			HostKey:     services.HostKey,
			Roots:       applicationRoots,
		},
	}
	if services.DockerController != nil && services.DockerController.ComposeRootResolver == nil {
		services.DockerController.ComposeRootResolver = func(ctx context.Context, actor hosts.User, hostID string) (string, error) {
			roots, err := applicationFiles.ManagedRoots(ctx, actor, hostID)
			return roots.Compose, err
		}
	}
	if services.HostMeta == nil {
		services.HostMeta = hostmeta.NewPostgresService(services.Database)
	}
	if services.NotifyChannels == nil && services.Settings != nil && services.Settings.Store != nil {
		sealer := notification.Sealer{}
		if services.Credentials != nil {
			sealer = notification.Sealer{Seal: services.Credentials.EncryptSecret, Open: services.Credentials.DecryptSecret}
		}
		services.NotifyChannels = notification.NewChannels(services.Settings.Store, sealer)
	}
	if services.SystemMail == nil && services.Settings != nil && services.NotifyChannels != nil {
		services.SystemMail = sysmail.New(services.Settings, services.NotifyChannels)
		services.SystemMail.Record = api.RecordMail(services.Audit)
	}
	if services.SecurityNotices == nil && services.SystemMail != nil && services.Auth != nil {
		services.SecurityNotices = secnotice.New(services.SystemMail, services.Auth)
	}
	if services.SiteSSL != nil && services.Credentials != nil && services.SiteSSL.Seal == nil {
		services.SiteSSL.Seal, services.SiteSSL.Open = services.Credentials.EncryptSecret, services.Credentials.DecryptSecret
	}
	if services.AlertHub == nil {
		services.AlertHub = newAlertHub(services)
	}
	hub := services.AlertHub
	if services.K8s != nil && services.K8s.Notify == nil {
		services.K8s.Notify = func(level, title, text string, resolved bool) {
			hub.Fire(context.Background(), alerthub.Signal{Source: "k8s", Key: title, Level: level, Title: title, Text: stamped(text), Resolved: resolved, NoAI: true})
		}
		services.K8s.Alerts = func(key, hostID, level, title, text string, resolved bool) {
			hub.Fire(context.Background(), alerthub.Signal{Source: "k8s", Key: key, HostID: hostID, Level: level, Title: title, Text: stamped(text), Resolved: resolved})
		}
	}
	// Sites the K8s module publishes through the panel's Nginx get their
	// certificates from the website module (callers are administrators).
	if services.K8s != nil && services.SiteSSL != nil && services.K8s.RequestCert == nil {
		siteSSL := services.SiteSSL
		services.K8s.RequestCert = func(ctx context.Context, _ hosts.User, hostID, domain string, forceHTTPS bool) error {
			_, err := siteSSL.Request(ctx, hostID, domain, sitessl.Options{ForceHTTPS: forceHTTPS, AutoRenew: true})
			return err
		}
		services.K8s.RemoveCert = func(ctx context.Context, _ hosts.User, hostID, domain string) error {
			certs, err := siteSSL.List(ctx, hostID)
			if err != nil {
				return err
			}
			for _, cert := range certs {
				if cert.Domain == domain {
					return siteSSL.Remove(ctx, cert.ID)
				}
			}
			return nil
		}
		services.K8s.CertStates = func(ctx context.Context, hostID string) map[string]string {
			out := map[string]string{}
			certs, _ := siteSSL.List(ctx, hostID)
			for _, cert := range certs {
				out[cert.Domain] = cert.State
			}
			return out
		}
	}
	if services.SiteSSL != nil && services.SiteSSL.Notify == nil {
		automation := services.AIAutomation
		services.SiteSSL.Notify = func(level, title, text string) {
			hub.Fire(context.Background(), alerthub.Signal{Source: "site", Key: title, Kind: notification.EventSecurity, Level: level, Title: title, Text: stamped(text), NoAI: true, Repeat: true})
			// Expiring or failed renewals start the AI tasks waiting for them.
			if automation != nil && level != "info" && strings.Contains(title, "证书") {
				automation.OnEvent(aiauto.Event{Kind: aiauto.TriggerCertExpiring, Title: title, Text: text})
			}
		}
	}
	if services.Probe != nil && services.Credentials != nil && services.Probe.Seal == nil {
		services.Probe.Seal, services.Probe.Open = services.Credentials.EncryptSecret, services.Credentials.DecryptSecret
	}
	if services.GitDeploy != nil && services.Credentials != nil && services.GitDeploy.Sealer.Seal == nil {
		services.GitDeploy.Sealer = gitdeploy.Sealer{Seal: services.Credentials.EncryptSecret, Open: services.Credentials.DecryptSecret}
	}
	if services.GitDeploy != nil && services.GitDeploy.Finished == nil {
		auditService := services.Audit
		services.GitDeploy.Finished = func(ctx context.Context, app gitdeploy.App, run gitdeploy.Run) {
			outcome := "success"
			if run.Status != "success" {
				outcome = "failure"
			}
			audit.RecordBestEffort(ctx, auditService, audit.Event{UserID: app.Owner, Username: run.User, Role: "admin", Action: "gitdeploy.run", HostID: app.HostID, Target: app.Name + " " + run.Trigger + " " + run.Status, Outcome: outcome, Message: run.Error})
			// A failed run raises an alert; the next successful one clears it.
			key := "deploy:" + app.ID
			if run.Status == "success" {
				hub.Fire(ctx, alerthub.Signal{Source: "deploy", Key: key, Level: "warning", HostID: app.HostID, Resolved: true, NoAI: true})
				return
			}
			title := "部署失败：" + app.Name
			if run.Status == "rolled_back" {
				title = "部署失败并已回滚：" + app.Name
			}
			hub.Fire(ctx, alerthub.Signal{Source: "deploy", Key: key, Level: "warning", Title: title, Text: stamped(run.Error + " · " + run.Commit + " " + run.Message), HostID: app.HostID, NoAI: true})
		}
	}
	if services.Alerts != nil && services.Alerts.OnTransition == nil {
		channels := services.NotifyChannels
		services.Alerts.OnTransition = func(item alerts.Instance, state alerts.State) {
			if state != alerts.Firing && state != alerts.Resolved {
				return
			}
			message := alertMessage(item, state)
			signal := alerthub.Signal{Source: "monitor", Key: monitorAlertKey(item), Kind: message.Kind, Level: message.Level, Title: message.Title, Text: message.Text, HostID: item.HostID, Resolved: state == alerts.Resolved, HostDown: item.Metric == "agent_offline"}
			if signal.HostDown {
				// Hosts that go offline together become one incident.
				signal.Group = alerthub.GroupHostDown
			}
			hub.Fire(context.Background(), signal)
		}
		services.Alerts.OnReminder = func(item alerts.Instance, count int, firing time.Duration) {
			message := alertReminderMessage(item, count, firing)
			hub.Remind(context.Background(), alerthub.Signal{Source: "monitor", Key: monitorAlertKey(item), Kind: message.Kind, Level: message.Level, Title: message.Title, Text: message.Text, HostID: item.HostID, HostDown: item.Metric == "agent_offline"})
		}
		if channels != nil {
			services.Alerts.OnDigest = func(items []alerts.Instance) {
				channels.Notify(alertDigestMessage(items, time.Now()))
			}
		}
	}
	if services.AppCenter != nil && services.Database != nil {
		go services.AppCenter.RunHealthChecks(context.Background(), time.Minute)
	}
	if services.Security == nil && services.Database != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if store, err := security.NewStore(ctx, services.Database); err == nil {
			services.Security = security.NewService(store, nil)
			services.Security.StartMaintenance(context.Background())
		} else {
			log.Printf("security center storage is unavailable: %v", err)
		}
		cancel()
	}
	startCronWatcher(services, hub)
	if recordings := services.TermRec; recordings != nil {
		go func() {
			ticker := time.NewTicker(24 * time.Hour)
			defer ticker.Stop()
			for range ticker.C {
				recordings.Prune()
			}
		}()
	}
	if services.TermRec != nil && services.TermRec.Enabled == nil && services.Settings != nil && services.Settings.Store != nil {
		store := services.Settings.Store
		services.TermRec.Enabled = func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			value, _, err := store.Get(ctx, termRecSettingKey)
			return err == nil && value != "off"
		}
	}
	if services.TermRec != nil && services.TermRec.DesktopEnabled == nil && services.Settings != nil && services.Settings.Store != nil {
		store := services.Settings.Store
		services.TermRec.DesktopEnabled = func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			value, _, err := store.Get(ctx, desktopRecSettingKey)
			return err == nil && value == "on"
		}
	}
	if services.APITokens == nil && services.Settings != nil && services.Settings.Store != nil {
		services.APITokens = &apitoken.Service{Store: services.Settings.Store}
	}
	if services.Insight == nil {
		services.Insight = startInsight(services, hub)
	}
	if services.Security != nil && services.Security.Notify == nil {
		services.Security.Notify = func(level, key, hostID, title, text string) {
			hub.Fire(context.Background(), alerthub.Signal{Source: "security", Key: key, HostID: hostID, Kind: notification.EventSecurity, Level: level, Title: title, Text: stamped(text), Repeat: true})
		}
	}
	if services.Security != nil && services.Security.ChangeWindow == nil {
		services.Security.ChangeWindow = func(hostID, operation string, started bool) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if started {
				if _, err := hub.Maintain(ctx, hostID, alerthub.KindChange, operation, time.Now().Add(25*time.Minute), "panel"); err != nil {
					log.Printf("alert hub: change window for %s: %v", hostID, err)
				}
				return
			}
			// The restarted Agent needs a moment to report in again.
			_ = hub.EndMaintenance(ctx, hostID, alerthub.KindChange, 3*time.Minute)
		}
	}
	if services.Probe != nil && services.Probe.Notify == nil {
		services.Probe.Notify = func(alert probe.Alert) int {
			decision := hub.Fire(context.Background(), alerthub.Signal{Source: "probe", Key: alert.Key, Kind: notification.EventProbe, Level: alert.Level, Title: alert.Title, Text: stamped(alert.Text), Channels: alert.Channels, Done: alert.Done, Resolved: alert.Resolved, Repeat: true})
			return decision.Sent
		}
	}
	if services.AIAutomation != nil && services.Credentials != nil && services.AIAutomation.Seal == nil {
		services.AIAutomation.Seal, services.AIAutomation.Open = services.Credentials.EncryptSecret, services.Credentials.DecryptSecret
	}
	if services.AIAutomation != nil && services.NotifyChannels != nil && services.AIAutomation.Notify == nil {
		channels := services.NotifyChannels
		services.AIAutomation.Notify = func(level, title, text string, chosen []string) int {
			return channels.Notify(notification.Message{Kind: notification.EventAI, Level: level, Title: title, Text: text, Channels: chosen})
		}
	}
	if services.Settings != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if value, err := services.Settings.AISettings(ctx); err == nil {
			ai.SetToolRounds(value.ToolRounds)
			ai.SetMaxRuns(value.MaxRuns)
			api.ApplyAIPermissions(value)
			ai.SetLightModel(value.LightProviderID, value.LightModel)
			ai.SetDefaultModel(value.DefaultProviderID, value.DefaultModel)
		}
		if value, err := services.Settings.SystemSettings(ctx); err == nil && services.PortMap != nil && value.PortRangeMin > 0 && value.PortRangeMax >= value.PortRangeMin {
			services.PortMap.SetPortRange(value.PortRangeMin, value.PortRangeMax)
		}
		cancel()
	}
	if services.Auth != nil && services.Settings != nil {
		settingsService := services.Settings
		services.Auth.SetPolicySource(func(ctx context.Context) auth.Policy {
			policy, err := settingsService.SecurityPolicy(ctx)
			if err != nil {
				return auth.DefaultPolicy()
			}
			return policy
		})
	}
	if services.Plugins == nil {
		services.Plugins = plugin.NewPostgresService(services.Database)
	}
	if services.Deployment == nil {
		var native software.Executor
		if services.Software != nil {
			native = services.Software.Executor
		}
		var store deploymentruntime.Store = deploymentruntime.NewMemoryStore()
		if services.Database != nil {
			store = deploymentruntime.NewPostgresStore(services.Database)
		}
		composeRoots := append([]string(nil), services.DockerComposeRoots...)
		if len(composeRoots) == 0 {
			composeRoots = append([]string(nil), dockerservice.DefaultComposeRoots...)
		}
		runtime := deploymentruntime.NewService(services.Hosts, plugin.StableReader{Registry: services.Plugins}, store, deploymentruntime.AgentEnvironmentDetector{Agents: services.Agents, Docker: services.DockerController, Resources: applicationResourceProbe(services.Monitor, applicationFiles)}, &deploymentruntime.AgentExecutor{Native: native, Operations: services.Operations, Docker: services.DockerController, Files: applicationFiles, ComposeRoots: composeRoots, ComposeProvider: services.AppCenter}, services.Audit)
		services.Deployment = deploymentv8service.NewService(runtime, services.TaskCenter)
		if services.TaskCenter != nil {
			services.TaskCenter.RegisterSourceAdapter(taskcenter.SourceDeployment, deploymentv8service.TaskCenterAdapter{Runtime: services.Deployment})
		}
		go func() {
			_, _ = runtime.RecoverInterrupted(context.Background(), hosts.User{ID: "system", Role: "admin"})
		}()
	}
	if services.AppCenter.Deployment == nil {
		services.AppCenter.Deployment = services.Deployment
	}
	if services.TaskCenter != nil && services.Deployment != nil {
		services.Deployment.SetTaskCenter(services.TaskCenter)
		services.TaskCenter.RegisterSourceAdapter(taskcenter.SourceDeployment, deploymentv8service.TaskCenterAdapter{Runtime: services.Deployment})
	}
	if services.AppCenter.Docker == nil {
		services.AppCenter.Docker = &appCenterDockerAdapter{service: dockerv8service.NewService(services.DockerController, services.Hosts, services.TaskCenter, services.Audit)}
	}
	if services.AppCenter.Data == nil {
		services.AppCenter.Data = &appCenterDataAdapter{workspace: applicationFiles}
	}
	if services.AIKnowledge == nil {
		if services.Database != nil {
			services.AIKnowledge = aiops.NewPostgresKnowledgeStore(services.Database)
		} else {
			services.AIKnowledge = aiops.NewKnowledgeStore()
		}
	}
	if services.BackupPolicies == nil {
		services.BackupPolicies = backup.NewPostgresPolicyStore(services.Database)
	}
	if services.BackupCenter == nil {
		backupRoot := strings.TrimSpace(os.Getenv("PANEL_V8_BACKUP_DIR"))
		if backupRoot == "" {
			// V8 shares the persistent backup volume with the existing panel
			// deployment when no V8-specific override is supplied. Falling back
			// to the release working directory makes ProtectSystem=full and
			// atomic release swaps turn every backup into a false unavailable
			// state.
			backupRoot = strings.TrimSpace(os.Getenv("PANEL_V4_BACKUP_DIR"))
		}
		if backupRoot == "" {
			backupRoot = filepath.Join("data", "v8-backups")
		}
		var backupRepository backupcenter.Repository
		if services.Database != nil {
			backupRepository = backupcenter.NewPostgresRepository(services.Database, backupRoot)
		} else {
			backupRepository = backupcenter.NewMemoryRepository(backupRoot)
		}
		// Local sources are restricted to the configured artifact directory and
		// the persistent data directory.
		allowedRoots := []string{backupRoot, filepath.Join("data")}
		services.BackupCenter = backupcenter.NewService(backupRepository, backupRoot, allowedRoots, services.TaskCenter)
	}
	// Local K8s backups live next to the backup center's artifacts.
	if services.K8s != nil && services.BackupCenter != nil && services.K8s.BackupRoot == "" && services.BackupCenter.StorageRoot != "" {
		services.K8s.BackupRoot = filepath.Join(services.BackupCenter.StorageRoot, "k8s")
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
	if services.BackupCenter.FilesExecutor == nil {
		files := &backupcenter.RemoteFilesExecutor{
			Hosts: services.Hosts, Direct: remote.NewDirectResolver(services.Hosts, services.Credentials),
			SSH: services.SSH, HostKey: services.HostKey, Roots: services.DirectFileRoots,
			AgentFiles: fileWorkspace,
		}
		// Agent hosts build directory archives in the Agent's staging area
		// through its shell and transfer them over the file channel.
		shell := &hostexec.Executor{Hosts: services.Hosts, Sessions: services.AgentSessions, Tunnel: services.AgentTunnel}
		files.Shell = func(ctx context.Context, actor hosts.User, hostID, command string, timeout time.Duration) (string, int, error) {
			result, err := shell.Run(ctx, actor, hostID, command, timeout)
			return result.Output, result.ExitCode, err
		}
		// Windows Agents have no POSIX shell: archives use tar.exe through
		// PowerShell.
		if services.Operations != nil {
			files.PowerShell = func(ctx context.Context, actor hosts.User, hostID, script string, timeout time.Duration) (string, int, error) {
				result, err := services.Operations.PowerShell(ctx, actor, hostID, script, timeout)
				return result.Output, result.ExitCode, err
			}
		}
		services.BackupCenter.FilesExecutor = files
	}
	if services.BackupCenter.ApplicationExecutor == nil {
		services.BackupCenter.ApplicationExecutor = backupcenter.NewRemoteApplicationExecutor(backupcenter.RemoteApplicationExecutorOptions{
			Applications: services.AppCenter, Files: fileWorkspace, Config: services.AppCenter,
			Health: services.AppCenter, Quiescer: services.AppCenter,
		})
	}
	services.BackupCenter.Audit = services.Audit
	// Offsite copies: finished backups and the panel's own bundles go to an
	// S3-compatible bucket or an SFTP folder, so the panel host is not the
	// only place they exist.
	if services.BackupCenter.Offsite == nil {
		store := backupcenter.NewMemoryOffsiteStore()
		if services.Database != nil {
			store = backupcenter.NewPostgresOffsiteStore(services.Database)
		}
		offsite := &backupcenter.Offsite{Center: services.BackupCenter, Store: store, Panel: panelbackup.Store{Dir: os.Getenv("PANEL_BACKUP_DIR")}}
		if services.Credentials != nil {
			offsite.Sealer = services.Credentials
		}
		if hub := services.AlertHub; hub != nil {
			offsite.Notify = func(ctx context.Context, title, message string) {
				hub.Fire(ctx, alerthub.Signal{Source: "backup", Key: "offsite:" + message, Kind: notification.EventTaskFailed, Level: "warning", Title: title, Text: stamped(message), NoAI: true})
			}
		}
		services.BackupCenter.Offsite = offsite
		if services.Database != nil {
			offsite.Start(context.Background())
			services.BackupCenter.StartPolicyScheduler(context.Background(), func(ctx context.Context, policy backupcenter.Policy, message string, resolved bool) {
				if automation := services.AIAutomation; automation != nil && !resolved {
					automation.OnEvent(aiauto.Event{Kind: aiauto.TriggerBackupFailed, Title: "备份没有按计划完成 / A scheduled backup did not finish: " + policy.Name, Text: message, HostID: policy.Source.HostID})
				}
				if hub := services.AlertHub; hub != nil {
					hub.Fire(ctx, alerthub.Signal{Source: "backup", Key: "policy:" + policy.ID, Kind: notification.EventTaskFailed, Level: "warning", Title: "备份没有按计划完成 / A scheduled backup did not finish", Text: stamped(message), NoAI: true, Resolved: resolved})
				}
			})
			if services.Settings != nil && services.Settings.Store != nil && services.BackupCenter.Settings == nil {
				services.BackupCenter.Settings = services.Settings.Store
				// Weekly restore drills: a failed one alerts, the next pass clears it.
				services.BackupCenter.StartDrills(context.Background(), func(ctx context.Context, policy backupcenter.Policy, drill backupcenter.Drill) {
					hub := services.AlertHub
					if hub == nil {
						return
					}
					if drill.OK {
						hub.Fire(ctx, alerthub.Signal{Source: "backup", Key: "drill:" + policy.ID, Level: "warning", Resolved: true, NoAI: true})
						return
					}
					reasons := []string{}
					for _, step := range drill.Steps {
						if !step.OK {
							reasons = append(reasons, step.Name+"："+step.Detail)
						}
					}
					hub.Fire(ctx, alerthub.Signal{Source: "backup", Key: "drill:" + policy.ID, Kind: notification.EventTaskFailed, Level: "warning", Title: "恢复演练未通过 / Restore drill failed: " + policy.Name, Text: stamped(strings.Join(reasons, "\n")), NoAI: true})
				})
			}
		}
	}
	if services.HostExec != nil && services.Batches == nil {
		// Registered before recovery so a run cut off by a restart is marked
		// by its own adapter.
		services.Batches = newBatchExec(services)
		services.Batches.Register()
	}
	if services.HostExec != nil && services.Files == nil {
		services.Files = &fileops.Service{Exec: services.HostExec.Run, Stoppable: services.HostExec.RunStoppable, Hosts: services.Hosts, Versions: fileops.NewVersionStore(services.Database), Trash: fileops.NewTrashStore(services.Database), Tasks: services.TaskCenter}
		services.Files.Register()
		if services.Database != nil {
			go runTrashPurge(services.Files, services.Hosts)
		}
	}
	if services.Auth != nil && services.Database != nil {
		var recorder audit.Recorder
		if services.Audit != nil {
			recorder = services.Audit
		}
		go runUserExpiry(services.Auth, recorder)
	}
	if services.HostExec != nil && services.DockerOps == nil {
		services.DockerOps = newDockerOps(services)
	}
	wireAutopilot(&services, services.AlertHub)
	if services.TaskCenter != nil && services.Database != nil {
		go func() {
			if _, err := services.TaskCenter.RecoverInterrupted(context.Background()); err != nil {
				log.Printf("task center recovery failed: %v", err)
			}
		}()
	}
	if services.MCPRegistry == nil {
		services.MCPRegistry = mcp.NewPostgresRegistry(services.Database)
		linuxConnector := mcp.NewLinuxConnector(services.Operations)
		if monitor, ok := services.Monitor.(interface {
			Current(context.Context, hosts.User, string) (monitoring.Sample, error)
			History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
		}); ok {
			linuxConnector.MonitoringCurrent = func(ctx context.Context, actor mcp.User, hostID string) (any, error) {
				return monitor.Current(ctx, hosts.User{ID: actor.ID, Role: actor.Role}, hostID)
			}
			linuxConnector.MonitoringHistory = func(ctx context.Context, actor mcp.User, hostID, rawRange string) (any, error) {
				return monitor.History(ctx, hostID, rawRange)
			}
		}
		if services.Alerts != nil {
			linuxConnector.AlertsList = func(ctx context.Context, actor mcp.User, hostID, state string, limit, offset int) (any, int, error) {
				return services.Alerts.List(ctx, hosts.User{ID: actor.ID, Role: actor.Role}, alerts.Filter{HostID: hostID, State: state, Limit: limit, Offset: offset})
			}
		}
		if services.Prometheus != nil {
			linuxConnector.PrometheusStatus = func(ctx context.Context) (any, error) {
				return services.Prometheus.Status(ctx), nil
			}
		}
		if err := services.MCPRegistry.Register(linuxConnector); err != nil {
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
	if services.MCP != nil {
		services.MCP.Metrics = services.Metrics
	}
	// The readiness registry is the single server-side source for AI module
	// availability. It is intentionally built from typed service bindings and
	// the Agent capability read model; the browser cache never participates in
	// this decision.
	// Direct hosts use the same closed Operations vocabulary as Agent-backed
	// hosts. Advertise only the families that are actually implemented by the
	// Operations runner so readiness and AI Ops do not reject a safe service
	// mutation merely because no Agent capability row exists.
	agentCapabilities := newAgentCapabilitiesService(services)
	serviceBindings := map[string]bool{
		"host":           services.Hosts != nil,
		"terminal":       services.Terminal != nil || services.Operations != nil,
		"files":          services.DirectFiles != nil || (services.AgentSessions != nil && services.AgentTunnel != nil),
		"system":         services.Operations != nil,
		"docker":         services.Docker != nil || services.DockerController != nil,
		"compose":        services.Docker != nil || services.DockerController != nil,
		"website":        services.Deployment != nil,
		"database":       services.DatabaseService != nil,
		"backup":         services.BackupCenter != nil,
		"software":       services.Software != nil,
		"monitoring":     services.Monitor != nil || services.Prometheus != nil,
		"alerts":         services.Alerts != nil,
		"task":           services.TaskCenter != nil,
		"applications":   services.AppCenter != nil,
		"blueprint":      services.AppCenter != nil || services.Software != nil,
		"remote_desktop": services.RemoteDesktop != nil,
		"ai_mcp":         services.MCPRegistry != nil && services.MCP != nil,
	}
	readiness := aireadiness.NewRegistry(services.MCPRegistry, aireadiness.Options{
		Services: serviceBindings,
		Audit:    services.Audit != nil,
		Runtime:  services.MCPRegistry != nil && services.MCP != nil,
		Probe: func(ctx context.Context, userID, role, hostID string) (aireadiness.HostSnapshot, error) {
			capabilities, err := agentCapabilities.Capabilities(ctx, hosts.User{ID: userID, Role: role}, hostID)
			if err != nil {
				return aireadiness.HostSnapshot{Present: true, Online: false, Reason: "HOST_OFFLINE"}, err
			}
			available := map[string]bool{}
			for _, capability := range capabilities.CapabilityMatrix {
				name := strings.ToLower(strings.TrimSpace(capability.Name))
				if strings.EqualFold(strings.TrimSpace(capability.Status), "SUPPORTED") && name != "docker" && name != "compose" {
					available[name] = true
				}
			}
			applyDockerReadiness(ctx, services.DockerController, hosts.User{ID: userID, Role: role}, hostID, available)
			return aireadiness.HostSnapshot{Present: true, Online: strings.EqualFold(capabilities.Agent.Status, "online"), Capabilities: available}, nil
		},
	})
	var opsService *aiops.Service
	if services.Database != nil && services.MCPRegistry != nil && services.MCP != nil {
		var err error
		opsService, err = aiops.NewServiceWithPlanStore(context.Background(), services.Database, aiops.Config{Registry: services.MCPRegistry, Gateway: services.MCP, Readiness: readiness, Tasks: services.TaskCenter, Audit: services.Audit})
		if err != nil {
			log.Printf("AI Ops plan schema unavailable: %v", err)
			opsService = nil
		}
		services.AIOps = opsService
	}
	if services.AI != nil {
		services.AI.RecoverMCPApprovals(context.Background())
	}
	if services.AI != nil && services.MCP != nil {
		aiService := services.AI
		services.MCP.PlanGuard = func(ctx context.Context, hostID string) error {
			return aiService.CheckHostAccess(ctx, []string{hostID}, true)
		}
	}
	if services.AI != nil && services.MCPRegistry != nil && services.MCP != nil {
		gateway := services.MCP
		bridge := ai.MCPBridge{
			Tools: func(ctx context.Context) []ai.MCPTool {
				definitions := services.MCPRegistry.Tools(ctx)
				result := make([]ai.MCPTool, 0, len(definitions))
				for _, definition := range definitions {
					status := services.MCPRegistry.ToolStatus(definition.Name)
					if status != "AVAILABLE" {
						continue
					}
					result = append(result, ai.MCPTool{Name: definition.Name, Description: definition.Description, Parameters: definition.InputSchema, ReadOnly: definition.ReadOnly, Risk: definition.Risk, Confirmation: definition.Confirmation, Status: status})
				}
				return result
			},
			ToolsFor: func(ctx context.Context, userID, role, hostID, contextType string) []ai.MCPTool {
				definitions := services.MCPRegistry.Tools(ctx)
				result := make([]ai.MCPTool, 0, len(definitions))
				for _, definition := range definitions {
					if !readiness.ToolAvailable(ctx, userID, role, hostID, definition) {
						continue
					}
					if !definition.ReadOnly && !strings.EqualFold(strings.TrimSpace(role), "admin") {
						continue
					}
					if requiresHostPermission(definition.Permission) {
						if gateway == nil || gateway.Hosts == nil || strings.TrimSpace(hostID) == "" {
							continue
						}
						if _, err := gateway.Hosts.AuthorizeHost(hosts.User{ID: userID, Role: role}, hostID); err != nil {
							continue
						}
					}
					// Keep the provider payload focused on the current module while
					// retaining common host/monitor/task evidence tools.
					if !aiToolRelevant(contextType, definition.Name) {
						continue
					}
					result = append(result, ai.MCPTool{Name: definition.Name, Description: definition.Description, Parameters: definition.InputSchema, ReadOnly: definition.ReadOnly, Risk: definition.Risk, Confirmation: definition.Confirmation, Status: "AVAILABLE"})
				}
				return result
			},
			Invoke: func(ctx context.Context, userID, role, hostID, tool string, arguments map[string]any) (any, error) {
				return services.MCP.Invoke(ctx, mcp.User{ID: userID, Role: role}, hostID, tool, arguments)
			},
		}
		if gateway != nil {
			bridge.Plan = func(ctx context.Context, userID, role, hostID, tool string, arguments map[string]any) (ai.MCPConfirmation, error) {
				plan, err := gateway.Plan(ctx, mcp.User{ID: userID, Role: role}, hostID, tool, arguments)
				return ai.MCPConfirmation{Token: plan.Token, Tool: plan.Tool, HostID: plan.HostID, Risk: plan.Risk, ExpiresAt: plan.ExpiresAt}, err
			}
		}
		services.AI.SetMCPBridge(bridge)
		services.AI.SetInspectionEngine(ai.NewInspectionEngine(bridge))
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
		var persistedVersion sql.NullInt64
		if err := services.Database.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&persistedVersion); err == nil && persistedVersion.Valid {
			schemaVersion = int(persistedVersion.Int64)
		}
	}
	meta := runtimecontract.NewMetadata(frontendHash, feature.Hash(), schemaVersion)
	meta.ProviderCapabilityHash = ai.EmptyProviderCapabilityContractHash()
	if services.AI != nil {
		meta.ProviderCapabilityHash = services.AI.ProviderCapabilityContractHash(context.Background())
	}
	wireChangeTracking(&services)
	wireBlueprints(&services)
	wireDrills(&services)
	wireTrials(&services)
	wireLogAudit(&services)
	wireLogSearch(&services)
	wireAuditDetect(&services)
	wireRecovery(&services)
	wireGuard(&services)
	wirePITR(&services)
	wireAuditKeep(&services)
	wireReleases(&services)
	if services.Duty == nil {
		services.Duty = newDuty(&services)
		if services.Database != nil {
			services.Duty.Start(context.Background(), dutyHooks(&services))
		}
	}
	manifestFS := staticFS
	if manifestFS == nil && strings.TrimSpace(services.StaticDir) != "" {
		manifestFS = os.DirFS(services.StaticDir)
	}
	server := &Server{services: services, mux: http.NewServeMux(), staticFS: staticFS, runtimeMeta: meta, runtimeEvents: runtimecontract.NewBroker(), runtimeShutdown: make(chan struct{}), loginRateLimit: v8server.NewRateLimiter(15, 10*time.Minute), v8WSRateLimit: v8server.NewRateLimiter(120, time.Minute), v8AgentRateLimit: v8server.NewRateLimiter(240, time.Minute), frontendManifestOK: validateFrontendManifest(manifestFS, meta), moduleReadiness: readiness, agentCapabilities: agentCapabilities, notificationSlots: make(chan struct{}, 8)}
	if services.TaskCenter != nil {
		services.TaskCenter.OnEvent = func(ctx context.Context, event taskcenter.LifecycleEvent) {
			eventType := runtimecontract.RuntimeEventTaskProgress
			if event.Created {
				eventType = runtimecontract.RuntimeEventTaskCreated
			} else {
				switch event.Status {
				case taskcenter.Success:
					eventType = runtimecontract.RuntimeEventTaskCompleted
				case taskcenter.Failed, taskcenter.Interrupted:
					eventType = runtimecontract.RuntimeEventTaskFailed
				case taskcenter.Cancelled:
					eventType = runtimecontract.RuntimeEventTaskCancelled
				}
			}
			server.publishRuntimeEventDetailed(runtimecontract.Event{UserID: event.UserID, Type: eventType, Resource: string(event.Source), HostID: event.HostID, TaskID: event.TaskID, Data: map[string]any{"status": event.Status, "progress": event.Progress}})
			if !event.Created && server.services.NotifyChannels != nil && (event.Status == taskcenter.Success || event.Status == taskcenter.Failed || event.Status == taskcenter.Interrupted) {
				server.services.NotifyChannels.Notify(server.taskMessage(event))
			}
			server.taskTriggers(event)
			if !event.Created && (event.Status == taskcenter.Success || event.Status == taskcenter.Failed || event.Status == taskcenter.Cancelled || event.Status == taskcenter.Interrupted) && server.services.Notifications != nil {
				select {
				case server.notificationSlots <- struct{}{}:
					go func(event taskcenter.LifecycleEvent) {
						defer func() { <-server.notificationSlots }()
						ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
						defer cancel()
						delivery := notification.WebhookTaskEvent{TaskID: event.TaskID, HostID: event.HostID, Source: string(event.Source), Status: string(event.Status), Progress: event.Progress, CreatedAt: time.Now().UTC()}
						err := server.services.Notifications.DeliverTaskEvent(ctx, delivery)
						if errors.Is(err, notification.ErrWebhookDisabled) {
							return
						}
						outcome := "success"
						if err != nil {
							outcome = "failed"
						}
						audit.RecordBestEffort(ctx, server.services.Audit, audit.Event{UserID: event.UserID, Username: "system", Role: "system", Action: "notification.webhook.delivery", Target: "task:" + event.TaskID, Outcome: outcome, Message: "task event webhook delivery " + outcome})
					}(event)
				default:
					log.Printf("notification webhook delivery skipped: bounded worker capacity exhausted")
				}
			}
		}
	}
	server.routes()
	server.v8Gateway = server.newV8Gateway()
	return server
}

func newVMLabService(db *sql.DB, tasks *taskcenter.Service, recorder audit.Recorder) *vmlab.Service {
	var schemaVersion sql.NullInt64
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&schemaVersion); err != nil || !schemaVersion.Valid || schemaVersion.Int64 < 21 {
		return nil
	}
	projectRoot, _ := os.Getwd()
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/dev/kvm"); err != nil {
			log.Printf("VM Lab is off: this server has no KVM hardware virtualization (/dev/kvm)")
			return nil
		}
	}
	dataRoot, err := vmlab.ResolveDataRoot(os.Getenv("VM_DATA_DIR"), projectRoot)
	if err != nil {
		log.Printf("VM Lab data root is unavailable: %v", err)
		return nil
	}
	releaseDir := ""
	if runtime.GOOS != "windows" {
		staticDir := strings.TrimSpace(os.Getenv("PANEL_V4_STATIC_DIR"))
		if staticDir != "" {
			releaseDir = filepath.Dir(filepath.Dir(staticDir))
		}
	}
	layout, err := vmlab.NewDataLayout(dataRoot, releaseDir)
	if err != nil {
		log.Printf("VM Lab data layout is unavailable: %v", err)
		return nil
	}
	if err := layout.Ensure(releaseDir); err != nil {
		log.Printf("VM Lab persistent storage is unavailable: %v", err)
		return nil
	}
	service := &vmlab.Service{Repository: vmlab.NewPostgresRepository(db), Images: vmlab.NewImageStore(layout, nil), Tasks: tasks, Audit: recorder, Executor: vmlab.ExecutorClient{Socket: strings.TrimSpace(os.Getenv("VMLAB_EXECUTOR_SOCKET"))}}
	if err := service.Initialize(context.Background()); err != nil {
		log.Printf("VM Lab catalogue state is unavailable: %v", err)
	}
	return service
}

type vmlabGuestVerifier struct {
	client  *remote.SSHClient
	hostKey ssh.HostKeyCallback
}

func (v vmlabGuestVerifier) VerifyGuest(ctx context.Context, address string, port int, username, privateKey string) error {
	if v.client == nil || v.hostKey == nil {
		return vmlab.ErrGuestHostKeyUnverified
	}
	err := v.client.VerifyCloudInit(ctx, address, port, username, privateKey, v.hostKey)
	return classifyVMLabGuestReadinessError(err)
}

func classifyVMLabGuestReadinessError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, remote.ErrSSHHostKey):
		return vmlab.ErrGuestHostKeyUnverified
	case errors.Is(err, remote.ErrSSHAuth):
		return vmlab.ErrGuestAuthenticationFailed
	case errors.Is(err, remote.ErrCloudInit):
		count, known := remote.CloudInitFailureCount(err)
		return vmlab.NewGuestCloudInitFailure(remote.CloudInitFailureState(err), remote.CloudInitFailureModule(err), count, known)
	case errors.Is(err, remote.ErrSSHRemoteCommand):
		return vmlab.NewGuestCloudInitFailure("unknown", "", 0, false)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, remote.ErrTimeout):
		return vmlab.ErrGuestVerifyTimeout
	case errors.Is(err, remote.ErrSSHConnect):
		return vmlab.ErrGuestSSHUnavailable
	default:
		return vmlab.ErrGuestSSHUnavailable
	}
}

func aiToolRelevant(contextType, tool string) bool {
	contextType = strings.ToLower(strings.TrimSpace(contextType))
	tool = strings.ToLower(strings.TrimSpace(tool))
	if contextType == "" || contextType == "dashboard" || contextType == "ai" || contextType == "diagnostic" || strings.HasPrefix(contextType, "ai-diagnostic.") {
		return true
	}
	if strings.HasPrefix(tool, "host.") || strings.HasPrefix(tool, "monitor.") || strings.HasPrefix(tool, "task.") {
		return true
	}
	prefixes := map[string][]string{
		"docker": {"docker."}, "compose": {"docker.compose", "compose."},
		"software": {"software."}, "services": {"service."},
		"processes": {"process."}, "ports": {"port."}, "network": {"network."},
		"websites": {"website."}, "database": {"database."}, "backups": {"backup."},
		"apps": {"app."}, "files": {"file."}, "terminal": {"terminal."},
	}
	for _, prefix := range prefixes[contextType] {
		if strings.HasPrefix(tool, prefix) {
			return true
		}
	}
	return false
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

func (s *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	request = s.sessionRequest(request)
	s.setRuntimeHeaders(writer)
	// The panel never frames itself; refusing frames everywhere stops another
	// site from overlaying its confirm buttons (clickjacking).
	header := writer.Header()
	header.Set("X-Frame-Options", "DENY")
	header.Set("Content-Security-Policy", "frame-ancestors 'none'")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "same-origin")
	// A status page on its own domain answers before anything else (aliases,
	// the security entrance): that host shows the page and nothing of the panel.
	if s.statusDomain(writer, request) {
		return
	}
	if s.services.V8Only {
		if target, ok := v8PageAlias(request.URL.Path); ok && (request.Method == http.MethodGet || request.Method == http.MethodHead) {
			if request.URL.RawQuery != "" {
				target += "?" + request.URL.RawQuery
			}
			http.Redirect(writer, request, target, http.StatusTemporaryRedirect)
			return
		}
	}
	if s.openEntrance(writer, request) {
		return
	}
	if s.services.V8Only && isDeprecatedPanelRoute(request.URL.Path) {
		// V8 is the only supported runtime. Return an explicit Gone response so
		// clients and operators can distinguish a retired transport from a
		// transient routing error and remove stale integrations.
		writeRetiredEndpoint(writer, request)
		return
	}
	if s.services.V8Only && isDeprecatedStaticAsset(request.URL.Path) {
		writeRetiredEndpoint(writer, request)
		return
	}
	if request.URL.Path == mcpserver.ServerPath && s.services.MCPServer != nil {
		// MCP clients authenticate with a bearer token, not a session.
		s.services.MCPServer.ServeHTTP(writer, request)
		return
	}
	if s.v8Gateway != nil {
		s.v8Gateway.ServeHTTP(writer, request)
		return
	}
	s.mux.ServeHTTP(writer, request)
}

func writeRetiredEndpoint(writer http.ResponseWriter, request *http.Request) {
	if strings.HasPrefix(request.URL.Path, "/api/") {
		writeAPIError(writer, http.StatusGone, "V8 endpoint retired")
		return
	}
	http.Error(writer, http.StatusText(http.StatusGone), http.StatusGone)
}

func isDeprecatedPanelRoute(path string) bool {
	for _, prefix := range runtimecontract.DeprecatedTransportPrefixes() {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// isDeprecatedStaticAsset is the old pages' static files; the React bundle
// and the theme sets' photographs (web/static/backdrops) are current.
func isDeprecatedStaticAsset(path string) bool {
	return strings.HasPrefix(path, "/static/") && !strings.HasPrefix(path, "/static/react/") && !strings.HasPrefix(path, "/static/backdrops/")
}

// v8PageAlias keeps bookmarked page URLs usable without rendering a second
// shell. Redirecting to the React application also guarantees the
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
	for _, route := range []string{"/search", "/notifications", "/monitor", "/terminal", "/files", "/transfers", "/services", "/processes", "/ports", "/software", "/cron", "/network", "/docker", "/compose", "/websites", "/database", "/backups", "/probe", "/deployments", "/apps", "/plugins", "/ai", "/diagnostic", "/mcp", "/tasks", "/audit", "/users"} {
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
	} else if strings.TrimSpace(s.services.StaticDir) != "" {
		s.mux.Handle("/static/", http.StripPrefix("/static/", revalidatingFileServer(s.services.StaticDir)))
	}
	s.mux.Handle(versionedReactPrefix, s.versionedReactAssets())
	s.mux.HandleFunc("/app", s.reactApp)
	s.mux.HandleFunc("/app/", s.reactApp)
	s.mux.HandleFunc("/", s.home)
	s.mux.HandleFunc("/health", s.health)
	s.mux.HandleFunc(cspReportPath, s.cspReport)
	s.mux.HandleFunc("/preview-frame", s.previewFrame)
	// Workspace previews: the token in the path is the key (AG6).
	s.mux.HandleFunc("/ai-preview/", s.aiPreview)
	// Probe status pages are public by design: an unguessable token in the
	// path, read-only, nothing but the checks the page was given.
	s.mux.HandleFunc("/status/", s.probeStatusPage)
	// Push webhooks for Git deploys are public too: each request must carry
	// the app's secret (a signature or a token) before anything runs.
	s.mux.HandleFunc("/hooks/deploy/", s.deployWebhook)
	s.mux.HandleFunc("/hooks/k8s-build/", s.buildWebhook)
	s.mux.HandleFunc("/hooks/ai/", s.aiTaskWebhook)
	s.mux.HandleFunc("/ready", s.ready)
	s.mux.HandleFunc("/migration-proof", s.migrationProof)
	if s.services.Smoke != nil {
		s.mux.Handle("/internal/smoke", s.services.Smoke.Handler())
	}
	// Prometheus scrapes this bounded, secret-free endpoint directly. It is
	// intentionally outside the browser API gateway because a Prometheus
	// server cannot present a panel session cookie.
	if s.services.Metrics != nil {
		s.mux.Handle("/metrics", metricsAccessGuard(s.services.Metrics.Handler(), os.Getenv("PANEL_V8_METRICS_TOKEN")))
	}
	s.mux.HandleFunc("/login", s.signInGate(s.login))
	s.mux.HandleFunc(backdropPhotoPath, s.backdropPhotos)
	s.mux.HandleFunc("/login/qrcode.js", s.qrLoginScript)
	s.mux.HandleFunc("/login/qr/start", s.signInGate(s.qrLoginStart))
	s.mux.HandleFunc("/login/qr/status", s.signInGate(s.qrLoginStatus))
	s.mux.HandleFunc("/login/qr/approve", s.qrLoginApprove)
	s.mux.HandleFunc(api.VerifyEmailPath, s.verifyEmail)
	s.mux.HandleFunc(forgotPasswordPath, s.signInGate(s.forgotPassword))
	s.mux.HandleFunc(resetPasswordPath, s.resetPassword)
	s.mux.HandleFunc(api.InvitePath, s.acceptInvite)
	s.mux.HandleFunc("/login/passkey.js", s.passkeyLoginScript)
	s.mux.HandleFunc("/login/passkey/begin", s.signInGate(s.passkeyLoginBegin))
	s.mux.HandleFunc("/login/passkey/finish", s.signInGate(s.passkeyLoginFinish))
	s.mux.HandleFunc("/logout", s.logout)
	s.mux.HandleFunc("/api/v8/agent/enrollment-token", s.agentEnrollmentToken)
	s.mux.HandleFunc("/api/v8/agent/windows/bootstrap.ps1", s.windowsBootstrapScript)
	// Bootstrap scripts are fetched by a host's shell, which has no panel
	// session, so they live outside the authenticated /api/v8 gateway.
	s.mux.HandleFunc("/agent/windows/bootstrap.ps1", s.windowsBootstrapScript)
	s.mux.HandleFunc("/agent/windows/server-panel-agent.exe", s.windowsAgentArtifact)
	s.mux.HandleFunc("/agent/linux/", s.linuxAgentArtifact)
	s.mux.HandleFunc("/desktop/", s.desktopClientArtifact)
	s.mux.Handle("/agent/v8/register", s.v8AgentGuard(http.HandlerFunc(s.agentRegister)))
	s.mux.Handle("/agent/v8/heartbeat", s.v8AgentGuard(http.HandlerFunc(s.agentHeartbeat)))
	s.mux.Handle("/agent/v8/relay-credential", s.v8AgentGuard(http.HandlerFunc(s.agentRelayCredential)))
	s.mux.Handle("/agent/v8/metrics", s.v8AgentGuard(http.HandlerFunc(s.agentMetrics)))
	s.mux.Handle("/agent/v8/inventory", s.v8AgentGuard(http.HandlerFunc(s.agentInventory)))
	s.mux.Handle("/agent/v8/logs", s.v8AgentGuard(http.HandlerFunc(s.agentLogs)))
	s.mux.Handle("/agent/v8/oplogs", s.v8AgentGuard(http.HandlerFunc(s.agentOpsLogs)))
	if s.services.AgentTunnel != nil {
		s.mux.Handle("/agent/v8/tunnel", s.v8AgentGuard(s.services.AgentTunnel))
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

// hostAPI keeps every host mutation on the Go control plane. It deliberately
// accepts credential references only; secrets have their own encrypted service.

func writeHostJSON(writer http.ResponseWriter, status int, body any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(body)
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
	// B7-01: anyone on the internet could read the commit, version and
	// every contract hash. Outside callers (the client, agents, the connection
	// banner) only look at the status code; the full build identity stays
	// available on this machine for the watchdog and deploy checks.
	if host, _, err := net.SplitHostPort(request.RemoteAddr); err != nil || !net.ParseIP(host).IsLoopback() {
		status := "ok"
		if !checks["database"] {
			status = "degraded"
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"status": status, "time": time.Now().UTC().Format(time.RFC3339Nano)})
		return
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"status": "ok", "version": s.runtimeMeta.ServerVersion, "productVersion": s.runtimeMeta.ProductVersion, "commit": s.runtimeMeta.BuildCommit, "contract": s.runtimeMeta.APIContractHash, "apiVersionHash": s.runtimeMeta.APIVersionHash, "schemaHash": s.runtimeMeta.SchemaHash, "pluginHash": s.runtimeMeta.PluginHash, "v8ContractHash": s.runtimeMeta.V8ContractHash, "mcpContract": s.currentMCPContractHash(), "providerCapabilityHash": s.currentProviderCapabilityHash(), "frontend": s.runtimeMeta.FrontendHash, "schemaVersion": s.runtimeMeta.DatabaseSchemaVersion, "checks": checks, "time": time.Now().UTC().Format(time.RFC3339Nano)})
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

// migrationProof answers a migration watcher's nonce, only on a panel that
// was restored from the migration backup on another machine.
func (s *Server) migrationProof(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.PanelMigration == nil {
		http.NotFound(writer, request)
		return
	}
	proof, ok := s.services.PanelMigration.Answer(request.Context(), request.URL.Query().Get("nonce"))
	if !ok {
		http.NotFound(writer, request)
		return
	}
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	_, _ = writer.Write([]byte(proof))
}

type monitoringHistorian interface {
	History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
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

func writeAPIError(writer http.ResponseWriter, status int, message string) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": false, "message": message})
}
func (s *Server) home(writer http.ResponseWriter, request *http.Request) {
	http.Redirect(writer, request, "/servers", http.StatusFound)
}

// revalidatingFileServer serves a directory but forces browsers to revalidate
// every request (Cache-Control: no-cache) so a redeploy never leaves clients on
// stale JS/CSS. ETag/Last-Modified still make revalidation cheap.
func revalidatingFileServer(dir string) http.Handler {
	files := http.Dir(dir)
	fs := withGzip(files, http.FileServer(files))
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Cache-Control", "no-cache")
		fs.ServeHTTP(writer, request)
	})
}

func revalidatingFSFileServer(filesystem fs.FS) http.Handler {
	files := http.FS(filesystem)
	fsHandler := withGzip(files, http.FileServer(files))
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

// metricsAccessGuard exposes host inventory metrics only to a local scraper
// (the managed Prometheus) or to a caller presenting PANEL_V8_METRICS_TOKEN.
// The socket peer is used, never forwarded headers, so a proxy cannot widen it.
// A loopback peer that carries forwarding headers is a local reverse proxy
// (nginx on the plain HTTP port) relaying an outside caller, so it needs the
// token like any remote caller.
func metricsAccessGuard(next http.Handler, token string) http.Handler {
	token = strings.TrimSpace(token)
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		host, _, err := net.SplitHostPort(request.RemoteAddr)
		if err != nil {
			host = request.RemoteAddr
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() && !proxied(request) {
			next.ServeHTTP(writer, request)
			return
		}
		presented := strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
		if token != "" && subtle.ConstantTimeCompare([]byte(presented), []byte(token)) == 1 {
			next.ServeHTTP(writer, request)
			return
		}
		writer.Header().Set("WWW-Authenticate", `Bearer realm="server-panel-metrics"`)
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
	})
}

// BackupCenter exposes the backup service the server built, for the AI tools.
func (s *Server) BackupCenter() *backupcenter.Service {
	if s == nil {
		return nil
	}
	return s.services.BackupCenter
}

// probeStatusPage serves a public probe status page (/status/<token>).
func (s *Server) probeStatusPage(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.services.Probe == nil {
		http.NotFound(writer, request)
		return
	}
	s.renderStatusPage(writer, request, strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, "/status/"), "/"))
}

// statusDomain serves a status page on its own domain at "/"; any other path
// on that host is not found, so the domain never reaches the panel.
func (s *Server) statusDomain(writer http.ResponseWriter, request *http.Request) bool {
	if s.services.Probe == nil {
		return false
	}
	token, ok := s.services.Probe.TokenForHost(request.Context(), request.Host)
	if !ok {
		return false
	}
	switch {
	case request.URL.Path != "/" && request.URL.Path != "/index.html":
		http.NotFound(writer, request)
	case request.Method != http.MethodGet && request.Method != http.MethodHead:
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
	default:
		s.renderStatusPage(writer, request, token)
	}
	return true
}

func (s *Server) renderStatusPage(writer http.ResponseWriter, request *http.Request, token string) {
	page, err := s.services.Probe.RenderStatus(request.Context(), token)
	if err != nil {
		if errors.Is(err, probe.ErrNotFound) {
			http.NotFound(writer, request)
			return
		}
		log.Printf("probe status page: %v", err)
		http.Error(writer, "status page unavailable", http.StatusInternalServerError)
		return
	}
	header := writer.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	_, _ = writer.Write(page)
}

// deployWebhook starts a Git deploy for a verified push notification.
func (s *Server) deployWebhook(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	appID := strings.Trim(strings.TrimPrefix(request.URL.Path, "/hooks/deploy/"), "/")
	if s.services.GitDeploy == nil || appID == "" || strings.Contains(appID, "/") {
		http.NotFound(writer, request)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, 1<<20))
	if err != nil {
		http.Error(writer, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	run, started, err := s.services.GitDeploy.Webhook(request.Context(), appID, request.Header.Get, request.URL.Query().Get, body)
	writer.Header().Set("Content-Type", "application/json")
	switch {
	case errors.Is(err, gitdeploy.ErrNotFound), errors.Is(err, gitdeploy.ErrDenied):
		// The same answer for both, so app ids cannot be probed.
		writer.WriteHeader(http.StatusForbidden)
		_, _ = writer.Write([]byte(`{"success":false,"message":"forbidden"}` + "\n"))
	case errors.Is(err, gitdeploy.ErrBusy):
		writer.WriteHeader(http.StatusConflict)
		_, _ = writer.Write([]byte(`{"success":false,"message":"a deploy is already running"}` + "\n"))
	case err != nil:
		log.Printf("deploy webhook %s: %v", appID, err)
		writer.WriteHeader(http.StatusInternalServerError)
		_, _ = writer.Write([]byte(`{"success":false,"message":"deploy failed to start"}` + "\n"))
	case !started:
		_, _ = writer.Write([]byte(`{"success":true,"started":false,"message":"ignored: not a push to the deploy branch"}` + "\n"))
	default:
		_, _ = writer.Write([]byte(`{"success":true,"started":true,"runId":"` + run.ID + `"}` + "\n"))
	}
}

// certificateSHA1 is the Windows thumbprint of the first certificate in pem.
func certificateSHA1(pemText string) string {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return ""
	}
	sum := sha1.Sum(block.Bytes) //nolint:gosec // Windows certificate thumbprints are SHA-1 by definition
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// StartNotificationDelivery binds persistent notification delivery to the process lifecycle.
func (s *Server) StartNotificationDelivery(ctx context.Context) {
	if s != nil && s.services.NotifyChannels != nil {
		s.services.NotifyChannels.Start(ctx)
	}
	if s != nil && s.panelHTTPS != nil {
		s.panelHTTPS.StartCertificateCheck(ctx)
	}
	s.startAuditChainCheck(ctx)
}

// proxied reports whether a request was relayed by a reverse proxy.
func proxied(request *http.Request) bool {
	for _, name := range []string{"X-Forwarded-For", "X-Real-Ip", "Forwarded", "X-Forwarded-Host", "X-Forwarded-Proto"} {
		if request.Header.Get(name) != "" {
			return true
		}
	}
	return false
}
