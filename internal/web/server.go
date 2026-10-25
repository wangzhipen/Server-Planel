// Package web renders the V8 application from server-owned authentication and Host state.
package web

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/aireadiness"
	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	v8generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/backup"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/contract"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/cronlog"
	"github.com/dapenginfo/server-panel-v4/internal/dashboard"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	deploymentruntime "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/desktopaccounts"
	"github.com/dapenginfo/server-panel-v4/internal/directfile"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/dockerstats"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	"github.com/dapenginfo/server-panel-v4/internal/healthcheck"
	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hostmeta"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/insight"
	"github.com/dapenginfo/server-panel-v4/internal/apitoken"
	"github.com/dapenginfo/server-panel-v4/internal/panellog"
	"github.com/dapenginfo/server-panel-v4/internal/redisadmin"
	"github.com/dapenginfo/server-panel-v4/internal/runbook"
	"github.com/dapenginfo/server-panel-v4/internal/termrec"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/license"
	"github.com/dapenginfo/server-panel-v4/internal/logcenter"
	"github.com/dapenginfo/server-panel-v4/internal/marketrun"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
	"github.com/dapenginfo/server-panel-v4/internal/mcpserver"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"github.com/dapenginfo/server-panel-v4/internal/paneltls"
	"github.com/dapenginfo/server-panel-v4/internal/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/portmap"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	hostrepository "github.com/dapenginfo/server-panel-v4/internal/repository/host"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	"github.com/dapenginfo/server-panel-v4/internal/security"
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
	"github.com/dapenginfo/server-panel-v4/internal/sitessl"
	"github.com/dapenginfo/server-panel-v4/internal/smoke"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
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
	Smoke                *smoke.Runner
	SiteSSL              *sitessl.Service
	CronLogs             *cronlog.Service
	DockerStats          *dockerstats.Service
	DesktopAccounts      *desktopaccounts.Service
	AIAutomation         *aiauto.Service
	MCPClient            *mcpserver.Client
	MCPServer            *mcpserver.Server
	Alerts               *alerts.Service
	// AlertHub is the one path every alert takes to the channels and the AI.
	AlertHub *alerthub.Hub
	// APITokens are personal bearer tokens for scripts and tools.
	APITokens *apitoken.Service
	// TermRec records web terminal sessions (output only).
	TermRec *termrec.Store
	// PanelLog holds the panel's recent log lines for the settings page.
	PanelLog *panellog.Ring
	// HostExec runs one command on a host (shared with the AI tools).
	HostExec *hostexec.Executor
	// Runbooks runs runbooks' executable steps as tasks.
	Runbooks *runbook.Runner
	// Insight: disk forecasts and anomalies against each host's normal.
	Insight  *insight.Analyzer
	Settings             *settings.Service
	AI                   *ai.Service
	AIOps                *aiops.Service
	AIKnowledge          *aiops.KnowledgeStore
	TaskCenter           *taskcenter.Service
	VMLab                *vmlab.Service
	Notifications        *notification.Service
	NotifyChannels       *notification.Channels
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
}

func (a *appCenterDataAdapter) RemoveData(ctx context.Context, actor hosts.User, hostID, path string) error {
	if a == nil || a.workspace == nil {
		return deploymentruntime.ErrExecutorUnavailable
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
		services.K8s.Alerts = func(key, level, title, text string, resolved bool) {
			hub.Fire(context.Background(), alerthub.Signal{Source: "k8s", Key: key, Level: level, Title: title, Text: stamped(text), Resolved: resolved})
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
		services.SiteSSL.Notify = func(level, title, text string) {
			hub.Fire(context.Background(), alerthub.Signal{Source: "site", Key: title, Kind: notification.EventSecurity, Level: level, Title: title, Text: stamped(text), NoAI: true, Repeat: true})
		}
	}
	if services.Probe != nil && services.Credentials != nil && services.Probe.Seal == nil {
		services.Probe.Seal, services.Probe.Open = services.Credentials.EncryptSecret, services.Credentials.DecryptSecret
	}
	if services.Alerts != nil && services.Alerts.OnTransition == nil {
		channels := services.NotifyChannels
		services.Alerts.OnTransition = func(item alerts.Instance, state alerts.State) {
			if state != alerts.Firing && state != alerts.Resolved {
				return
			}
			message := alertMessage(item, state)
			hub.Fire(context.Background(), alerthub.Signal{Source: "monitor", Key: monitorAlertKey(item), Kind: message.Kind, Level: message.Level, Title: message.Title, Text: message.Text, HostID: item.HostID, Resolved: state == alerts.Resolved, HostDown: item.Metric == "agent_offline"})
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
	if services.TermRec != nil && services.TermRec.Enabled == nil && services.Settings != nil && services.Settings.Store != nil {
		store := services.Settings.Store
		services.TermRec.Enabled = func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			value, _, err := store.Get(ctx, termRecSettingKey)
			return err == nil && value != "off"
		}
	}
	if services.APITokens == nil && services.Settings != nil && services.Settings.Store != nil {
		services.APITokens = &apitoken.Service{Store: services.Settings.Store}
	}
	if services.Insight == nil {
		services.Insight = startInsight(services, hub)
	}
	if services.Security != nil && services.Security.Notify == nil {
		services.Security.Notify = func(level, title, text string) {
			hub.Fire(context.Background(), alerthub.Signal{Source: "security", Key: title, Kind: notification.EventSecurity, Level: level, Title: title, Text: stamped(text), Repeat: true})
		}
	}
	if services.Probe != nil && services.Probe.Notify == nil {
		services.Probe.Notify = func(alert probe.Alert) int {
			decision := hub.Fire(context.Background(), alerthub.Signal{Source: "probe", Key: alert.Key, Kind: notification.EventProbe, Level: alert.Level, Title: alert.Title, Text: stamped(alert.Text), Channels: alert.Channels, Done: alert.Done, Resolved: alert.Resolved, Repeat: true})
			return decision.Sent
		}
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
		runtime := deploymentruntime.NewService(services.Hosts, services.Plugins, store, deploymentruntime.AgentEnvironmentDetector{Agents: services.Agents, Docker: services.DockerController, Resources: applicationResourceProbe(services.Monitor, applicationFiles)}, &deploymentruntime.AgentExecutor{Native: native, Operations: services.Operations, Docker: services.DockerController, Files: applicationFiles, ComposeRoots: composeRoots, ComposeProvider: services.AppCenter}, services.Audit)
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
		}
	}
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

func requiresHostPermission(permission string) bool {
	permission = strings.ToLower(strings.TrimSpace(permission))
	return permission == "host.read" || permission == "host.write" || strings.HasPrefix(permission, "host.")
}

func (s *Server) newV8Gateway() *v8server.Gateway {
	var authenticate v8server.Authenticator
	if s.services.Auth != nil {
		authenticate = func(ctx context.Context, request *http.Request) (v8server.Principal, error) {
			// The AI's panel_api tools call the gateway in-process as the
			// user they act for (see CallAPIAs); remote clients cannot set
			// a request context value.
			if principal, ok := aiCaller(request); ok {
				return principal, nil
			}
			// Personal API tokens act as their owner; a read-only token
			// only reads.
			if bearer := strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")); strings.HasPrefix(bearer, apitoken.Prefix) && s.services.APITokens != nil {
				token, err := s.services.APITokens.Verify(ctx, bearer)
				if err != nil {
					return v8server.Principal{}, err
				}
				if token.ReadOnly && request.Method != http.MethodGet && request.Method != http.MethodHead && request.Method != http.MethodOptions {
					return v8server.Principal{}, errors.New("read-only API token")
				}
				user, err := s.services.Auth.User(ctx, token.UserID)
				if err != nil {
					return v8server.Principal{}, err
				}
				restricted := ""
				if user.MustChangePassword {
					restricted = "password"
				}
				return v8server.Principal{ID: user.ID, Username: user.Username, Role: user.Role, Restricted: restricted}, nil
			}
			cookie, err := request.Cookie(sessionCookie)
			if err != nil {
				return v8server.Principal{}, err
			}
			user, err := s.services.Auth.CurrentUser(ctx, cookie.Value)
			if err != nil {
				return v8server.Principal{}, err
			}
			restricted := ""
			if user.MustChangePassword {
				restricted = "password"
			} else if user.MFASetupRequired {
				restricted = "mfa"
			}
			return v8server.Principal{ID: user.ID, Username: user.Username, Role: user.Role, Restricted: restricted}, nil
		}
	}
	authorize := func(ctx context.Context, principal v8server.Principal, request *http.Request) error {
		path := request.URL.Path
		actor := hosts.User{ID: principal.ID, Role: principal.Role}
		permission, covered := v8RoutePermission(path, request.Method)
		if !covered {
			return errors.New("V8 route permission is not configured")
		}
		if principal.Restricted != "" && !restrictedAccountAllowed(path) {
			if principal.Restricted == "mfa" {
				return errors.New("two-factor authentication must be enabled first")
			}
			return errors.New("password change required")
		}
		if principal.Role == auth.RoleReadOnly && !readOnlyAllowed(path, request.Method) {
			return errors.New("read-only account")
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
			if _, err := s.services.Hosts.AuthorizeHost(actor, hostID); err != nil {
				return err
			}
			// The user's level on this host (role cap and grants) must cover
			// the route: reads need view, changes operate, deletes and the
			// root terminal manage. Routes that mix reads and writes in one
			// POST check the action in their service.
			if need := hostRouteLevel(path, request.Method); need > hosts.LevelView {
				level, err := s.services.Hosts.HostLevel(actor, hostID)
				if err != nil {
					return err
				}
				if level < need {
					return fmt.Errorf("this needs %s permission on the host; yours is %s", need, level)
				}
			}
			return nil
		default:
			return errors.New("V8 route permission is not configured")
		}
	}
	auditRequest := func(ctx context.Context, principal v8server.Principal, request *http.Request, status int) {
		if s.services.Audit == nil {
			return
		}
		// Successful reads (page loads, polling) are not audited: they would
		// add two database writes to every response and bury the changes and
		// failures the audit log is for.
		if (request.Method == http.MethodGet || request.Method == http.MethodHead) && status < http.StatusBadRequest {
			return
		}
		hostID := ""
		if strings.HasPrefix(request.URL.Path, "/api/v8/hosts/") || strings.HasPrefix(request.URL.Path, "/api/v8/software/") || request.URL.Path == "/api/v8/ai/diagnostics" || request.URL.Path == "/api/v8/ai/diagnostics/stream" || request.URL.Path == "/api/v8/mcp/invoke" {
			hostID = v8RequestHostID(request)
		}
		if hostID == "" {
			hostID = strings.TrimSpace(request.Header.Get("X-V8-Host-ID"))
		}
		outcome := "success"
		message := request.Method + " " + request.URL.Path
		if status >= http.StatusBadRequest {
			outcome = "failed"
			message += fmt.Sprintf(" → %d", status)
			if reason := v8server.FailureMessage(ctx); reason != "" {
				message += " " + reason
			}
		}
		s.recordAudit(ctx, auth.User{ID: principal.ID, Username: principal.Username, Role: principal.Role}, "api.v8.request", hostID, request.URL.Path, outcome, message)
	}
	gateway := v8server.NewGateway(v8server.Config{
		Public:              s.mux,
		Authenticate:        authenticate,
		Authorize:           authorize,
		Audit:               auditRequest,
		APIContractHash:     contract.Hash(),
		APIVersion:          "v8",
		APIVersionHash:      runtimecontract.APIVersionHash(),
		RateLimit:           v8server.NewRateLimiter(apiRateLimit(), time.Minute),
		TrustContractHeader: true,
	})
	service := hostservice.NewHostService(hostrepository.NewAccessAdapter(s.services.Hosts), s.services.HostManager)
	if s.services.Credentials != nil {
		service.SetCredentialResolver(s.services.Credentials)
	}
	service.SetAudit(func(ctx context.Context, actor hosts.User, action, target, outcome, message string) {
		s.recordAudit(ctx, auth.User{ID: actor.ID, Role: actor.Role}, action, target, target, outcome, message)
	})
	hostHandler := v8api.NewHostHandler(service, s.agentCapabilities)
	hostHandler.SetTunnelObserver(s.services.AgentTunnel)
	hostHandler.SetPlatformSnapshotStore(software.NewPostgresPlatformSnapshotStore(s.services.Database))
	v8api.RegisterHostRoutes(gateway.API(), hostHandler)
	v8api.RegisterHostOperationRoutes(gateway.API(), v8api.NewHostOperationHandler(s.services.Operations))
	v8api.RegisterMonitoringRoutes(gateway.API(), v8api.NewMonitoringHandler(s.services.Hosts, s.services.Monitor))
	var monitoringHistory interface {
		History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
	}
	if historian, ok := s.services.Monitor.(interface {
		History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
	}); ok {
		monitoringHistory = historian
	}
	var observability *monitoring.ObservabilityService
	if s.services.Hosts != nil {
		var prometheusClient *monitoring.PrometheusClient
		if s.services.Prometheus != nil {
			prometheusClient = s.services.Prometheus.Client
		}
		observability = monitoring.NewObservabilityService(s.services.Hosts, s.services.Monitor, prometheusClient)
		if history, ok := s.services.Monitor.(*monitoring.Service); ok {
			observability.History = history
		}
	}
	v8api.RegisterMonitoringV8Routes(gateway.API(), &v8api.MonitoringV8Handler{Access: s.services.Hosts, Monitor: s.services.Monitor, History: monitoringHistory, Observability: observability, Prometheus: s.services.Prometheus, Alerts: s.services.Alerts})
	v8api.RegisterDashboardRoutes(gateway.API(), v8api.NewDashboardHandler(dashboardv8service.NewService(s.services.Dashboard)))
	v8api.RegisterDockerRoutes(gateway.API(), v8api.NewDockerHandler(dockerv8service.NewService(s.services.DockerController, s.services.Hosts, s.services.TaskCenter, s.services.Audit)))
	mcpService := mcpv8service.NewService(s.services.MCPRegistry, s.services.MCP)
	v8api.RegisterMCPRoutes(gateway.API(), v8api.NewMCPHandler(mcpService))
	v8api.RegisterPluginRoutes(gateway.API(), v8api.NewPluginHandler(pluginv8service.NewService(s.services.Plugins, mcpService, s.services.Audit)))
	v8api.RegisterDeploymentRoutes(gateway.API(), v8api.NewDeploymentHandler(s.services.Deployment))
	v8api.RegisterAppCenterRoutes(gateway.API(), v8api.NewAppCenterHandler(s.services.AppCenter))
	v8api.RegisterBackupRoutes(gateway.API(), v8api.NewBackupHandler(s.services.BackupCenter))
	v8api.RegisterVMLabRoutes(gateway.API(), v8api.NewVMLabHandler(s.services.VMLab))
	v8api.RegisterCredentialRoutes(gateway.API(), v8api.NewCredentialHandler(s.services.Credentials, s.services.Credentials))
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
	v8api.RegisterAIRoutes(gateway.API(), v8api.NewAIHandler(aiv8service.NewService(s.services.AI, aiProviders, s.services.Hosts, s.services.Audit), s.services.AIOps))
	sessionHandler := v8api.NewSessionHandler()
	sessionHandler.Theme = func(ctx context.Context) string {
		if s.services.Settings == nil {
			return ""
		}
		value, _ := s.services.Settings.LoginPageSettings(ctx)
		return value.Theme
	}
	v8api.RegisterSessionRoutes(gateway.API(), sessionHandler)
	fileDownloads := v8api.NewFileDownloadHandler(func(ctx context.Context, actor hosts.User, hostID, remotePath, destination string) (int64, string, error) {
		if s.services.HostConnections == nil {
			return 0, "", errors.New("host connection service unavailable")
		}
		selected, err := s.services.HostConnections.Select(ctx, actor, hostID)
		if err != nil {
			return 0, "", err
		}
		if selected.ConnectionMode == "agent" {
			workspace := &deploymentruntime.AgentFileWorkspace{Sessions: s.services.AgentSessions, Tunnel: s.services.AgentTunnel}
			return workspace.DownloadVerified(ctx, actor, hostID, remotePath, destination)
		}
		if direct, ok := s.services.DirectFiles.(*directfile.Handler); ok {
			return direct.Download(ctx, actor, hostID, remotePath, destination)
		}
		return 0, "", errors.New("file download transport unavailable")
	})
	gateway.API().GET("/hosts/:hostId/files/download", fileDownloads.Serve)

	v8api.RegisterWorkflowRoutes(gateway.API(), v8api.NewWorkflowHandler(s.services.TaskCenter, s.services.Transfers, s.services.TransferCoordinator, s.services.Auth, s.services.Hosts, s.services.Audit, s.services.Settings))
	systemHandler := v8api.NewSystemHandler(s.services.Settings, s.services.Auth, s.services.AI, s.services.NotifyChannels, s.services.PortMap, s.services.Audit, func() map[string]any {
		return map[string]any{"version": s.runtimeMeta.ServerVersion, "commit": s.runtimeMeta.BuildCommit, "schemaVersion": s.runtimeMeta.DatabaseSchemaVersion, "relayEndpoints": splitList(os.Getenv("PANEL_V8_RELAY_ENDPOINTS")), "bind": os.Getenv("PANEL_V4_BIND"), "trustedProxies": splitList(os.Getenv("PANEL_V4_TRUSTED_PROXY_CIDRS"))}
	})
	systemHandler.ClientAddress = s.services.ProxyPolicy.ClientAddress
	v8api.RegisterSystemRoutes(gateway.API(), systemHandler)
	v8api.RegisterAccountRoutes(gateway.API(), v8api.NewAccountHandler(s.services.Auth, s.services.HostMeta, s.services.Hosts, s.services.Settings, s.services.Audit, s.services.ProxyPolicy.ClientAddress, func(request *http.Request) string {
		if cookie, err := request.Cookie(sessionCookie); err == nil {
			return cookie.Value
		}
		return ""
	}))
	v8api.RegisterDiagnosticsRoutes(gateway.API(), v8api.NewDiagnosticsHandler(s.services.Database, s.services.DatabasePath))
	v8api.RegisterNotificationRoutes(gateway.API(), v8api.NewNotificationHandler(s.services.Notifications, s.services.Audit))
	v8api.RegisterSoftwareRoutes(gateway.API(), v8api.NewSoftwareHandler(s.services.Software))
	v8api.RegisterMarketRoutes(gateway.API(), v8api.NewMarketHandler(s.services.Market))
	k8sHandler := v8api.NewK8sHandler(s.services.K8s)
	v8api.RegisterK8sRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sChangeRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sStreamRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sMonitoringRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sOpsRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sNetworkRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sHelmRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sConvertRoutes(gateway.API())
	v8api.RegisterK8sBackupRoutes(gateway.API(), k8sHandler)
	v8api.RegisterPortMapRoutes(gateway.API(), v8api.NewPortMapHandler(s.services.PortMap, s.services.Audit, s.services.ProxyPolicy.ClientAddress))
	v8api.RegisterSecurityRoutes(gateway.API(), v8api.NewSecurityHandler(s.services.Security, s.services.Audit))
	v8api.RegisterProbeRoutes(gateway.API(), v8api.NewProbeHandler(s.services.Probe, s.services.Audit))
	v8api.RegisterPanelHTTPSRoutes(gateway.API(), &v8api.PanelHTTPSHandler{TLS: s.services.PanelTLS, Transports: s.services.AgentTransports, Audit: s.services.Audit})
	v8api.RegisterPanelBackupRoutes(gateway.API(), &v8api.PanelBackupHandler{Store: panelbackup.Store{Dir: os.Getenv("PANEL_BACKUP_DIR")}, Smoke: s.services.Smoke, Audit: s.services.Audit, Logs: s.services.PanelLog})
	v8api.RegisterDesktopAccountRoutes(gateway.API(), v8api.NewDesktopAccountsHandler(s.services.DesktopAccounts, s.services.Audit))
	v8api.RegisterSiteSSLRoutes(gateway.API(), v8api.NewSiteSSLHandler(s.services.SiteSSL, s.services.Audit))
	v8api.RegisterCronLogRoutes(gateway.API(), v8api.NewCronLogHandler(s.services.CronLogs, s.services.Audit, s.services.DockerStats))
	if s.services.HostExec != nil {
		v8api.RegisterBatchExecRoutes(gateway.API(), &v8api.BatchExecHandler{Batches: s.batchExec()})
		v8api.RegisterRedisRoutes(gateway.API(), &v8api.RedisHandler{Redis: &redisadmin.Service{Run: s.services.HostExec.Run}, Credentials: s.services.Credentials, Audit: s.services.Audit})
	}
	v8api.RegisterTermRecRoutes(gateway.API(), &v8api.TermRecHandler{Store: s.services.TermRec, Audit: s.services.Audit, SetEnabled: func(c *gin.Context, enabled bool) error {
		if s.services.Settings == nil || s.services.Settings.Store == nil {
			return errors.New("settings are unavailable")
		}
		return s.services.Settings.Store.SetMany(c.Request.Context(), map[string]string{termRecSettingKey: map[bool]string{true: "on", false: "off"}[enabled]})
	}})
	v8api.RegisterAPITokenRoutes(gateway.API(), &v8api.APITokenHandler{Tokens: s.services.APITokens, Audit: s.services.Audit})
	v8api.RegisterAlertCenterRoutes(gateway.API(), &v8api.AlertCenterHandler{Hub: s.services.AlertHub, Alerts: s.services.Alerts, Hosts: s.services.Hosts, Insight: s.services.Insight, Audit: s.services.Audit, Exec: s.hostExec()})
	v8api.RegisterAIExtraRoutes(gateway.API(), &v8api.AIExtraHandler{Core: s.services.AI, Diagnostics: aiv8service.NewService(s.services.AI, aiProviders, s.services.Hosts, s.services.Audit), Automation: s.services.AIAutomation, Knowledge: s.services.AIKnowledge, MCPClient: s.services.MCPClient, RunbookRunner: s.services.Runbooks, Audit: s.services.Audit})
	databaseHandler := v8api.NewDatabaseHandler(s.services.DatabaseService, s.services.Credentials, s.services.DatabaseBackups, s.services.TaskCenter)
	if s.services.Settings != nil {
		databaseHandler.WithConnectionStore(s.services.Settings.Store)
	}
	v8api.RegisterDatabaseRoutes(gateway.API(), databaseHandler)
	desktopHandler := v8api.NewDesktopHandler(s.services.RemoteDesktop)
	if s.services.BrowserRDP != nil {
		desktopHandler.WithRDPRenderer(s.services.BrowserRDP.Available)
	}
	v8api.RegisterDesktopRoutes(gateway.API(), desktopHandler)
	// Browser WebSockets use the same protected V8 gateway as HTTP requests.
	// The protocol guard still owns the upgrade and host admission details,
	// while Gateway supplies request IDs, contract headers and rate limiting.
	browserHandler := &agenttunnel.BrowserHandler{Auth: s.services.Auth, Sessions: s.services.AgentSessions, Tunnel: s.services.AgentTunnel, HostConnections: s.services.HostConnections, Agents: s.services.Agents, Desktop: s.services.RemoteDesktop, Audit: s.services.Audit}
	if s.services.AgentTunnel != nil && s.services.AgentSessions != nil {
		gateway.WebSocket("/agent", s.v8WebSocketGuard(browserHandler))
	}
	// Keep the desktop path registered even in a reduced test/development
	// server; the handler then returns an explicit unavailable response rather
	// than a misleading 404 for a valid V8 contract route.
	gateway.WebSocket("/desktop/:sessionId", s.v8WebSocketGuard(&agenttunnel.DesktopPathHandler{Browser: browserHandler, Auth: s.services.Auth, Desktop: s.services.RemoteDesktop, Direct: s.services.DirectDesktopDial, RDP: s.services.BrowserRDP}))
	// The VM console is a separate serial channel from desktop sessions. It is
	// authorized against the VM record itself so Host workspace unlinking does
	// not change instance ownership.
	gateway.WebSocket("/vmlab/instances/:instanceId/console", s.v8WebSocketGuard(&vmlabConsoleHandler{Service: s.services.VMLab, Audit: s.services.Audit, Sessions: newVMLabConsoleLimiter(4, 32)}))
	// Container terminals are authorized per cluster by the K8s service and
	// the cluster's RBAC, not by host.
	gateway.WebSocket("/k8s/clusters/:clusterId/terminal", s.v8WebSocketGuard(&k8sTerminalHandler{Service: s.services.K8s}))
	if s.services.Terminal != nil && s.services.HostConnections != nil && s.services.AgentTunnel != nil && s.services.AgentSessions != nil {
		gateway.WebSocket("/terminal", s.v8WebSocketGuard(&hostWebSocket{Auth: s.services.Auth, Connections: s.services.HostConnections, Direct: s.services.Terminal, Agent: browserHandler, Purpose: string(agentsession.Shell)}))
	} else if s.services.Terminal != nil {
		// Reduced fixture servers retain the direct handler, while the real
		// runtime always installs the unified connection entrypoint above.
		gateway.WebSocket("/terminal", s.v8WebSocketGuard(s.services.Terminal))
	}
	if s.services.DirectFiles != nil && s.services.HostConnections != nil && s.services.AgentTunnel != nil && s.services.AgentSessions != nil {
		gateway.WebSocket("/files", s.v8WebSocketGuard(&hostWebSocket{Auth: s.services.Auth, Connections: s.services.HostConnections, Direct: s.services.DirectFiles, Agent: browserHandler, Purpose: string(agentsession.File)}))
	} else if s.services.DirectFiles != nil {
		gateway.WebSocket("/files", s.v8WebSocketGuard(s.services.DirectFiles))
	}
	// Runtime metadata is part of the protected V8 surface. Keeping it behind
	// the same gateway ensures the frontend never needs an unversioned endpoint.
	gateway.API().GET("/runtime", func(c *gin.Context) { s.runtimeAPI(c.Writer, c.Request) })
	gateway.API().GET("/runtime/modules", func(c *gin.Context) { s.moduleReadinessAPI(c.Writer, c.Request) })
	gateway.API().GET("/runtime/events", func(c *gin.Context) { s.runtimeEventsAPI(c.Writer, c.Request) })
	// Agent enrollment and bootstrap are protected V8 operations too. Register
	// them on the gateway so they share the same V8 admission policy;
	// otherwise the V8-only router would return a misleading 404.
	gateway.API().POST("/agent/enrollment-token", func(c *gin.Context) { s.agentEnrollmentToken(c.Writer, c.Request) })
	// Re-enrollment is host-bound so an administrator can upgrade an existing
	// legacy Agent without allowing a generic enrollment token to claim a
	// machine identity already present in the inventory.
	gateway.API().POST("/hosts/:hostId/agent/enrollment-token", func(c *gin.Context) { s.agentRegistrationToken(c.Writer, c.Request, c.Param("hostId")) })
	gateway.API().GET("/agent/windows/bootstrap.ps1", func(c *gin.Context) { s.windowsBootstrapScript(c.Writer, c.Request) })
	return gateway
}

// defaultAPIRateLimit is per client per minute. A single host page issues
// 15-20 reads plus background polling, so a few quick route changes used to
// exhaust a 120/min budget and turn ordinary browsing into 429 errors.
// Sign-in keeps its own much stricter limiter.
const defaultAPIRateLimit = 1200

// apiRateLimit keeps the gateway safe by default while allowing a controlled
// acceptance or reverse-proxy deployment to tune the budget. Invalid values
// fail closed to the default rather than silently disabling admission control.
func apiRateLimit() int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv("PANEL_V8_API_RATE_LIMIT")))
	if err != nil || value < 1 || value > 10000 {
		return defaultAPIRateLimit
	}
	return value
}

// v8RoutePermission is the single Gateway policy table. It is intentionally
// independent from Gin route registration so the contract coverage test can
// verify every generated V8 route is fail-closed and authorized.
func v8RoutePermission(path, method string) (string, bool) {
	if rest, ok := strings.CutPrefix(path, "/api/v8/hosts/"); ok && strings.HasSuffix(rest, "/redis") && strings.Count(rest, "/") == 1 && rest != "/redis" && method == http.MethodPost {
		return "host-access", true
	}
	if path == "/api/v8/vmlab/images" || path == "/api/v8/vmlab/capacity" || path == "/api/v8/vmlab/instances" || path == "/api/v8/vmlab/networks" {
		if method == http.MethodGet {
			return "authenticated", true
		}
		if method == http.MethodPost && path == "/api/v8/vmlab/networks" {
			return "admin", true
		}
		if method == http.MethodPost && path == "/api/v8/vmlab/instances" {
			return "authenticated", true
		}
		return "authenticated", false
	}
	if strings.HasPrefix(path, "/api/v8/vmlab/images/") && strings.HasSuffix(path, "/download") && method == http.MethodPost {
		return "authenticated", strings.TrimSuffix(strings.TrimPrefix(path, "/api/v8/vmlab/images/"), "/download") != ""
	}
	if strings.HasPrefix(path, "/api/v8/vmlab/instances/") && method == http.MethodPost {
		rest := strings.TrimPrefix(path, "/api/v8/vmlab/instances/")
		parts := strings.Split(rest, "/")
		if len(parts) == 2 && parts[0] != "" && (parts[1] == "start" || parts[1] == "stop" || parts[1] == "restart" || parts[1] == "reconcile" || parts[1] == "delete" || parts[1] == "workspace-host") {
			return "authenticated", true
		}
		return "authenticated", false
	}
	if path == "/api/v8/runtime/modules" && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/api/v8/monitoring/") && method == http.MethodGet {
		if strings.HasSuffix(path, "/current") || strings.HasSuffix(path, "/range") {
			return "host-access", true
		}
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/ws/v8/desktop/") && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/ws/v8/k8s/clusters/") && strings.HasSuffix(path, "/terminal") && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/ws/v8/vmlab/instances/") && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/ws/v8/") && method == http.MethodGet {
		return "host-access", true
	}
	if strings.HasPrefix(path, "/api/v8/hosts/") && strings.HasSuffix(path, "/desktop/provision") && method == http.MethodPost {
		return "admin", true
	}
	if strings.HasPrefix(path, "/api/v8/hosts/") && (strings.HasSuffix(path, "/desktop/capabilities") || strings.HasSuffix(path, "/desktop/status") || strings.HasSuffix(path, "/desktop/sessions")) {
		if method == http.MethodGet || method == http.MethodPost {
			return "host-access", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/desktop/sessions/") {
		if method == http.MethodGet || method == http.MethodDelete {
			return "authenticated", true
		}
	}
	if path == "/api/v8/tasks" && method == http.MethodGet || path == "/api/v8/audit" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/diagnostics/sqlite" && method == http.MethodGet {
		return "admin", true
	}
	if (path == "/api/v8/audit/retention" && method == http.MethodGet) || (path == "/api/v8/audit/retention/prune" && method == http.MethodPost) {
		return "admin", true
	}
	if path == "/api/v8/notifications/read-state" && method == http.MethodGet || path == "/api/v8/notifications/read" && method == http.MethodPost || path == "/api/v8/notifications/read-all" && method == http.MethodPost {
		return "authenticated", true
	}
	if (path == "/api/v8/notifications/webhook" && (method == http.MethodGet || method == http.MethodPut)) || (path == "/api/v8/notifications/webhook/test" && method == http.MethodPost) {
		return "admin", true
	}
	if strings.HasPrefix(path, "/api/v8/notifications/read/") && method == http.MethodDelete {
		return "authenticated", strings.TrimPrefix(path, "/api/v8/notifications/read/") != ""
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
		if len(parts) == 1 && (method == http.MethodPut || method == http.MethodDelete) || len(parts) == 2 && parts[1] == "password" && method == http.MethodPut || len(parts) == 2 && parts[1] == "hosts" && (method == http.MethodGet || method == http.MethodPost) || len(parts) == 3 && parts[1] == "hosts" && method == http.MethodDelete || len(parts) == 2 && parts[1] == "access" && method == http.MethodGet {
			return "admin", parts[0] != ""
		}
	}
	if path == "/api/v8/settings/panel" && (method == http.MethodGet || method == http.MethodPut) {
		return "admin", true
	}
	if path == "/api/v8/market/catalog" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/k8s/monitoring/grafana" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/k8s/yaml" && method == http.MethodPost {
		return "authenticated", true
	}
	if (path == "/api/v8/k8s/convert/apps" && method == http.MethodGet) || (path == "/api/v8/k8s/convert" && method == http.MethodPost) {
		return "authenticated", true
	}
	// Backups hold Secrets: administrators only.
	if (path == "/api/v8/k8s/backups" && method == http.MethodGet) || (method == http.MethodPost && (path == "/api/v8/k8s/backups/delete" || path == "/api/v8/k8s/backup-schedules/delete" || path == "/api/v8/k8s/backup-targets" || path == "/api/v8/k8s/backup-targets/delete")) {
		return "admin", true
	}
	if path == "/api/v8/k8s/clusters" {
		switch method {
		case http.MethodGet:
			return "authenticated", true
		case http.MethodPost:
			return "admin", true
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/k8s/clusters/"); ok {
		// Reads are checked per cluster by the K8s service and then by the
		// cluster's own RBAC; cluster management is administrator-only.
		parts := strings.Split(rest, "/")
		if parts[0] != "" {
			switch {
			case len(parts) == 1 && (method == http.MethodPatch || method == http.MethodDelete):
				return "admin", true
			case len(parts) == 2 && (parts[1] == "reconnect" || parts[1] == "unlock" || parts[1] == "renew-certificates") && method == http.MethodPost:
				return "admin", true
			case len(parts) == 3 && parts[1] == "migrate" && parts[2] == "check" && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 2 && parts[1] == "mirrors" && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "images" && (parts[2] == "search" || parts[2] == "tags") && method == http.MethodGet:
				return "authenticated", true
			// Writes are open to every signed-in user here: the K8s policy
			// layer and then the cluster's RBAC decide per object.
			case len(parts) == 2 && (parts[1] == "plan" || parts[1] == "apply" || parts[1] == "action" || parts[1] == "delete" || parts[1] == "expand" || parts[1] == "migrate") && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 2 && (parts[1] == "tasks" || parts[1] == "config-users" || parts[1] == "projects") && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 4 && parts[1] == "tasks" && parts[2] != "" && parts[3] != "" && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 2 && parts[1] == "secret-value" && method == http.MethodPost:
				return "authenticated", true
			// Container files: the K8s service and the cluster's RBAC (pods/exec) decide.
			case len(parts) == 2 && parts[1] == "files" && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "files" && (parts[2] == "download" && method == http.MethodGet || (parts[2] == "upload" || parts[2] == "delete") && method == http.MethodPost):
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "config" && (parts[2] == "plan" || parts[2] == "apply") && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "projects" && (parts[2] == "plan" || parts[2] == "apply" || parts[2] == "delete") && method == http.MethodPost:
				return "admin", true
			case len(parts) == 2 && (parts[1] == "network" || parts[1] == "registries") && method == http.MethodGet:
				return "authenticated", true
			// Helm: the K8s policy layer and the cluster's RBAC decide per object.
			case len(parts) == 3 && parts[1] == "helm" && (parts[2] == "releases" || parts[2] == "release") && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "helm" && (parts[2] == "chart" || parts[2] == "plan" || parts[2] == "apply" || parts[2] == "uninstall") && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 4 && parts[1] == "helm" && parts[2] == "rollback" && (parts[3] == "plan" || parts[3] == "apply") && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "registries" && (parts[2] == "plan" || parts[2] == "apply") && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 2 && (parts[1] == "backups" || parts[1] == "restore" || parts[1] == "backup-schedules") && method == http.MethodPost:
				return "admin", true
			// Add-ons write cluster-wide objects; routes change the panel's Nginx.
			case len(parts) == 2 && (parts[1] == "addons" || parts[1] == "routes") && method == http.MethodPost:
				return "admin", true
			case len(parts) == 2 && parts[1] == "upgrade" && (method == http.MethodGet || method == http.MethodPost):
				return "admin", true
			case len(parts) == 3 && parts[1] == "nodes" && (parts[2] == "join" && (method == http.MethodGet || method == http.MethodPost) || parts[2] == "remove" && method == http.MethodPost):
				return "admin", true
			case len(parts) == 3 && parts[1] == "routes" && parts[2] == "remove" && method == http.MethodPost:
				return "admin", true
			case len(parts) == 2 && parts[1] == "monitoring" && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 2 && parts[1] == "monitoring" && method == http.MethodDelete:
				return "admin", true
			case len(parts) == 3 && parts[1] == "monitoring" && (parts[2] == "query" && method == http.MethodGet):
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "monitoring" && (parts[2] == "preflight" && method == http.MethodGet || (parts[2] == "plan" || parts[2] == "apply" || parts[2] == "connect" || parts[2] == "refresh") && method == http.MethodPost || parts[2] == "rules" && method == http.MethodPut):
				return "admin", true
			case len(parts) == 2 && (parts[1] == "history" || parts[1] == "storage" || parts[1] == "logs") && method == http.MethodGet:
				return "authenticated", true
			case method == http.MethodGet && len(parts) == 2 && (parts[1] == "overview" || parts[1] == "watch"):
				return "authenticated", true
			case method == http.MethodGet && (len(parts) == 3 || len(parts) == 4) && parts[1] == "resources" && parts[2] != "" && parts[len(parts)-1] != "":
				return "authenticated", true
			}
		}
	}
	if path == "/api/v8/port-mappings" {
		switch method {
		case http.MethodGet:
			return "authenticated", true
		case http.MethodPost:
			return "admin", true
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/port-mappings/"); ok && rest != "" {
		id, action, _ := strings.Cut(rest, "/")
		if id != "" && !strings.Contains(action, "/") && ((action == "" && (method == http.MethodPatch || method == http.MethodDelete)) || (action == "test" && method == http.MethodPost)) {
			return "admin", true
		}
	}
	if path == "/api/v8/settings/panel-backups" && (method == http.MethodGet || method == http.MethodPost) || path == "/api/v8/settings/panel-backups/download" && method == http.MethodPost || path == "/api/v8/settings/upgrade-check" && method == http.MethodGet || path == "/api/v8/settings/panel-release" && method == http.MethodGet || path == "/api/v8/settings/panel-release/rollback" && method == http.MethodPost || path == "/api/v8/settings/panel-logs" && method == http.MethodGet {
		return "admin", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/alert-center/events/"); ok && strings.HasSuffix(rest, "/context") && strings.Count(rest, "/") == 1 && rest != "/context" && method == http.MethodGet {
		return "authenticated", true
	}
	if (path == "/api/v8/alert-center/insights" || path == "/api/v8/alert-center/log-clusters") && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/batch-exec" && method == http.MethodPost || strings.HasPrefix(path, "/api/v8/batch-exec/") && strings.Count(path, "/") == 4 && method == http.MethodGet {
		return "admin", true
	}
	if path == "/api/v8/terminal/recordings" && method == http.MethodGet || path == "/api/v8/terminal/recording-settings" && method == http.MethodPut {
		return "admin", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/terminal/recordings/"); ok && rest != "" {
		id, tail, _ := strings.Cut(rest, "/")
		if id != "" && (tail == "" && method == http.MethodDelete || tail == "cast" && method == http.MethodGet) {
			return "admin", true
		}
	}
	if path == "/api/v8/account/api-tokens" && (method == http.MethodGet || method == http.MethodPost) || strings.HasPrefix(path, "/api/v8/account/api-tokens/") && strings.Count(path, "/") == 5 && method == http.MethodDelete {
		return "authenticated", true
	}
	if path == "/api/v8/settings/https" && (method == http.MethodGet || method == http.MethodPut) || path == "/api/v8/settings/https/certificate" && (method == http.MethodPost || method == http.MethodDelete) {
		return "admin", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/probe/"); ok {
		parts := strings.Split(rest, "/")
		switch {
		case rest == "nodes" && method == http.MethodGet,
			rest == "test" && method == http.MethodPost,
			rest == "settings" && (method == http.MethodGet || method == http.MethodPut),
			rest == "quota" && method == http.MethodGet,
			rest == "alerts" && method == http.MethodGet,
			rest == "block" && method == http.MethodPost,
			rest == "checks" && (method == http.MethodGet || method == http.MethodPost),
			len(parts) == 2 && parts[0] == "checks" && parts[1] != "" && (method == http.MethodGet || method == http.MethodPut || method == http.MethodDelete),
			len(parts) == 3 && parts[0] == "checks" && parts[1] != "" && parts[2] == "run" && method == http.MethodPost,
			rest == "status-pages" && (method == http.MethodGet || method == http.MethodPost),
			len(parts) == 2 && parts[0] == "status-pages" && parts[1] != "" && (method == http.MethodPut || method == http.MethodDelete),
			rest == "map" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "map" && parts[1] == "locations" && parts[2] != "" && method == http.MethodPut:
			return "admin", true
		}
	}
	if (path == "/api/v8/desktop/rdp-enable" || path == "/api/v8/desktop/desktop-install" || path == "/api/v8/desktop/accounts" || strings.HasPrefix(path, "/api/v8/desktop/accounts/") && strings.Count(path, "/") == 5) && method == http.MethodPost {
		return "admin", true
	}
	if (path == "/api/v8/docker/stats" || path == "/api/v8/cron/status" || path == "/api/v8/cron/log" || path == "/api/v8/cron/log/clear") && method == http.MethodPost {
		return "admin", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/site-ssl/"); ok {
		switch {
		case rest == "certs" && method == http.MethodGet,
			(rest == "inspect" || rest == "request" || rest == "upload" || rest == "options" || rest == "renew" || rest == "remove" || rest == "settings" || rest == "settings/save") && method == http.MethodPost:
			return "admin", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/security/") {
		rest := strings.TrimPrefix(path, "/api/v8/security/")
		parts := strings.Split(rest, "/")
		switch {
		case (rest == "overview" || rest == "events" || rest == "whitelist" || rest == "jobs" || rest == "settings" || rest == "components" || rest == "report") && method == http.MethodGet,
			rest == "batches" && method == http.MethodPost,
			len(parts) == 2 && parts[0] == "policies" && (parts[1] == "ssh" || parts[1] == "firewall" || parts[1] == "hardening") && (method == http.MethodGet || method == http.MethodPost),
			len(parts) == 3 && parts[0] == "policies" && (parts[1] == "ssh" || parts[1] == "firewall" || parts[1] == "hardening") && parts[2] == "preview" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "resources" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "tamper" && (method == http.MethodGet || method == http.MethodPost),
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "guard" && (method == http.MethodGet || method == http.MethodPost),
			(rest == "speedtest" || rest == "sites/optimize") && method == http.MethodPost,
			rest == "agents" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "precheck" && method == http.MethodGet,
			rest == "whitelist" && method == http.MethodPost,
			rest == "settings" && method == http.MethodPut,
			len(parts) == 2 && parts[0] == "jobs" && parts[1] != "" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "events" && parts[1] != "" && parts[2] == "file" && method == http.MethodPost,
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "tools" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "scans" && method == http.MethodPost,
			len(parts) == 5 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "tools" && parts[3] != "" && parts[4] == "install" && method == http.MethodPost,
			len(parts) == 4 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "reports" && parts[3] != "" && method == http.MethodGet,
			len(parts) == 4 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "fail2ban" && (parts[3] == "setup" || parts[3] == "refresh" || parts[3] == "ban") && method == http.MethodPost,
			len(parts) == 2 && parts[0] == "events" && parts[1] != "" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "events" && parts[1] != "" && parts[2] == "status" && method == http.MethodPost,
			len(parts) == 2 && parts[0] == "whitelist" && parts[1] != "" && method == http.MethodDelete:
			return "admin", true
		}
	}
	if path == "/api/v8/features" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/software/catalog" && method == http.MethodGet || path == "/api/v8/software/tasks" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/software/tasks" && method == http.MethodPost || path == "/api/v8/software/installed" && method == http.MethodGet || path == "/api/v8/software/preflight" && method == http.MethodPost || path == "/api/v8/software/compatibility" && method == http.MethodGet {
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
	if path == "/api/v8/credentials" {
		switch method {
		case http.MethodGet:
			return "authenticated", true
		case http.MethodPost:
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/credentials/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/credentials/"), "/")
		if len(parts) == 1 && parts[0] != "" && method == http.MethodPatch {
			return "admin", true
		}
		if len(parts) == 1 && parts[0] != "" && method == http.MethodDelete {
			return "authenticated", true
		}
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
			case len(parts) == 3 && parts[1] == "agent" && parts[2] == "enrollment-token" && method == http.MethodPost:
				return "admin", true
			case len(parts) == 3 && parts[1] == "operations" && method == http.MethodPost:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "market" && (parts[2] == "check" || parts[2] == "installed") && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "market" && (parts[2] == "install" || parts[2] == "uninstall") && method == http.MethodPost:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "docker" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "docker" && method == http.MethodPost:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "docker" && parts[2] == "logs" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "files" && parts[2] == "download" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "capabilities" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "workspace" && method == http.MethodGet:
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
				return "authenticated", true
			case http.MethodPatch, http.MethodDelete:
				return "admin", true
			}
		}
	}
	if strings.HasPrefix(path, "/api/v8/ai/") {
		switch path {
		case "/api/v8/ai/diagnostics/stream":
			return "host-access", method == http.MethodPost
		case "/api/v8/ai/usage", "/api/v8/ai/reports", "/api/v8/ai/traces":
			return "admin", method == http.MethodGet
		case "/api/v8/ai/budget":
			return "admin", method == http.MethodPut
		case "/api/v8/ai/automation", "/api/v8/ai/host-policy", "/api/v8/ai/runbooks", "/api/v8/ai/fallback", "/api/v8/ai/tasks":
			return "admin", method == http.MethodGet || method == http.MethodPut
		case "/api/v8/ai/automation/inspection":
			return "admin", method == http.MethodPost
		case "/api/v8/ai/knowledge":
			if method == http.MethodGet {
				return "authenticated", true
			}
			return "admin", method == http.MethodPost
		case "/api/v8/ai/models":
			// Everyone picks from the configured models; admins edit them.
			if method == http.MethodGet {
				return "authenticated", true
			}
			return "admin", method == http.MethodPut
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/conversations/"); ok && strings.HasSuffix(rest, "/case") && strings.Count(rest, "/") == 1 && rest != "/case" {
			return "admin", method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/reports/"); ok && strings.HasSuffix(rest, "/feedback") && strings.Count(rest, "/") == 1 && rest != "/feedback" {
			return "admin", method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/reports/"); ok && rest != "" && !strings.Contains(rest, "/") {
			return "admin", method == http.MethodGet || method == http.MethodDelete
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/traces/"); ok && rest != "" && !strings.Contains(rest, "/") {
			return "admin", method == http.MethodGet
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/runbooks/"); ok && strings.HasSuffix(rest, "/run") && strings.Count(rest, "/") == 1 && rest != "/run" {
			return "admin", method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/tasks/"); ok && strings.HasSuffix(rest, "/run") && strings.Count(rest, "/") == 1 {
			return "admin", method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/knowledge/"); ok && rest != "" && !strings.Contains(rest, "/") {
			return "admin", method == http.MethodDelete
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/knowledge/"); ok && strings.HasSuffix(rest, "/confirm") && strings.Count(rest, "/") == 1 {
			return "admin", method == http.MethodPost
		}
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
		case "/api/v8/ai/memory":
			if method == http.MethodGet || method == http.MethodPost {
				return "authenticated", true
			}
		case "/api/v8/ai/ops/plans":
			if method == http.MethodPost {
				return "authenticated", true
			}
		}
		if strings.HasPrefix(path, "/api/v8/ai/ops/plans/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/ai/ops/plans/"), "/")
			if len(parts) == 1 && parts[0] != "" && method == http.MethodGet {
				return "authenticated", true
			}
			if len(parts) == 2 && parts[0] != "" && (parts[1] == "execute" || parts[1] == "observe" || parts[1] == "cancel") && method == http.MethodPost {
				return "authenticated", true
			}
		}
		if strings.HasPrefix(path, "/api/v8/ai/conversations/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/ai/conversations/"), "/")
			if len(parts) == 1 && (method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete) {
				return "authenticated", true
			}
			if len(parts) == 2 && parts[0] != "" && parts[1] == "compression" && (method == http.MethodGet || method == http.MethodPost) {
				return "authenticated", true
			}
		}
		if strings.HasPrefix(path, "/api/v8/ai/actions/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/ai/actions/"), "/")
			if len(parts) == 2 && parts[0] != "" && (parts[1] == "confirm" || parts[1] == "reject") && method == http.MethodPost {
				return "authenticated", true
			}
		}
		if strings.HasPrefix(path, "/api/v8/ai/memory/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/ai/memory/"), "/")
			if len(parts) == 1 && parts[0] != "" && method == http.MethodDelete {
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
			case len(parts) == 2 && parts[1] == "models" && method == http.MethodGet:
				return "authenticated", true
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
		if path == "/api/v8/mcp/tokens" || path == "/api/v8/mcp/servers" {
			return "admin", method == http.MethodGet || method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/mcp/tokens/"); ok && rest != "" && !strings.Contains(rest, "/") {
			return "admin", method == http.MethodDelete || method == http.MethodPatch
		}
		if path == "/api/v8/mcp/calls" || path == "/api/v8/mcp/approvals" {
			return "admin", method == http.MethodGet
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/mcp/approvals/"); ok && rest != "" && !strings.Contains(rest, "/") {
			return "admin", method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/mcp/servers/"); ok && rest != "" {
			parts := strings.Split(rest, "/")
			if len(parts) == 1 {
				return "admin", method == http.MethodPut || method == http.MethodDelete
			}
			return "admin", len(parts) == 2 && parts[1] == "test" && method == http.MethodPost
		}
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
	return contractRoutePermission(path, method)
}

// contractRoutePermission resolves routes of contracts whose permission is
// taken verbatim from the YAML (account, user extras, host groups, security
// settings) instead of a hand-written branch above.
func contractRoutePermission(path, method string) (string, bool) {
	for _, route := range v8generated.Routes() {
		if route.Method != method || !contractDrivenRoute(route.Name) {
			continue
		}
		if contractPathMatches(route.Path, path) {
			return route.Permission, true
		}
	}
	return "", false
}

func contractDrivenRoute(name string) bool {
	for _, prefix := range []string{"account.", "users.batch", "users.profile", "users.unlock", "users.mfa.", "users.sessions", "users.session.", "users.logins", "users.groups", "hostgroups.", "hosttags.", "hostmeta.", "settings.security", "settings.system", "settings.ai", "settings.export", "settings.import", "notifications.channels", "backups.offsite.", "alerts.center."} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func contractPathMatches(template, path string) bool {
	want := strings.Split(strings.Trim(template, "/"), "/")
	got := strings.Split(strings.Trim(path, "/"), "/")
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if strings.HasPrefix(want[i], "{") && strings.HasSuffix(want[i], "}") {
			if got[i] == "" {
				return false
			}
			continue
		}
		if want[i] != got[i] {
			return false
		}
	}
	return true
}

// restrictedAccountAllowed lists what an account that must change its
// password (or enable MFA) may still reach.
func restrictedAccountAllowed(path string) bool {
	return path == "/api/v8/session" || path == "/api/v8/account" || strings.HasPrefix(path, "/api/v8/account/") || path == "/api/v8/runtime/modules" || path == "/api/v8/features"
}

// readOnlyAllowed: read-only accounts may read everything they can see, use
// their own account, and chat with the assistant (which then only gets
// read-only tools). Interactive channels (terminal, files, desktop, VM
// console) are refused because they can change the host.
// hostRouteLevel is the host permission a host route needs at the gateway.
func hostRouteLevel(path, method string) hosts.Level {
	switch {
	case path == "/ws/v8/terminal":
		return hosts.LevelManage
	case strings.HasPrefix(path, "/ws/"):
		return hosts.LevelOperate
	case method == http.MethodDelete:
		return hosts.LevelManage
	case method == http.MethodPost && strings.HasSuffix(path, "/market/uninstall"):
		return hosts.LevelManage
	}
	if strings.HasPrefix(path, "/api/v8/hosts/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/hosts/"), "/")
		// Operations and Docker carry reads and changes in one POST; the
		// operations and Docker services check each action's level.
		if len(parts) >= 2 && (parts[1] == "operations" || parts[1] == "docker") {
			return hosts.LevelView
		}
	}
	if readOnlyAllowed(path, method) {
		return hosts.LevelView
	}
	return hosts.LevelOperate
}

func readOnlyAllowed(path, method string) bool {
	if method == http.MethodPost && strings.HasPrefix(path, "/api/v8/hosts/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/hosts/"), "/")
		if len(parts) == 4 && parts[0] != "" && parts[1] == "database" && parts[2] == "data" && (parts[3] == "tables" || parts[3] == "columns" || parts[3] == "query") {
			return true
		}
	}
	if strings.HasPrefix(path, "/ws/") {
		return false
	}
	if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
		return true
	}
	for _, prefix := range []string{"/api/v8/account", "/api/v8/ai/chat", "/api/v8/ai/conversations", "/api/v8/ai/memory", "/api/v8/ai/diagnostics"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	// Marking notifications read/unread only changes the caller's own state.
	return strings.HasPrefix(path, "/api/v8/notifications/read") || strings.HasPrefix(path, "/api/v8/notifications/unread")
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
	case len(parts) == 3 && parts[2] == "connection" && (method == http.MethodGet || method == http.MethodPut):
		return "host-access", true
	case len(parts) == 4 && parts[2] == "data" && nonEmpty(parts[3]) && method == http.MethodPost:
		return "host-access", true
	case len(parts) == 3 && parts[2] == "test" && method == http.MethodPost:
		return "host-access", true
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
	case len(parts) == 4 && parts[2] == "ops" && nonEmpty(parts[3]) && (method == http.MethodGet || method == http.MethodPost):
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
		desktopPath := strings.HasPrefix(request.URL.Path, "/ws/v8/desktop/")
		vmConsolePath := strings.HasPrefix(request.URL.Path, "/ws/v8/vmlab/instances/")
		k8sPath := strings.HasPrefix(request.URL.Path, "/ws/v8/k8s/")
		if desktopPath {
			if s.services.RemoteDesktop == nil {
				writeAPIError(writer, http.StatusServiceUnavailable, "desktop gateway unavailable")
				return
			}
			session, sessionErr := s.services.RemoteDesktop.Get(user.ID, strings.TrimPrefix(request.URL.Path, "/ws/v8/desktop/"))
			if sessionErr != nil {
				writeAPIError(writer, http.StatusNotFound, "desktop session unavailable")
				return
			}
			hostID = session.HostID
		}
		var consoleInstance vmlab.Instance
		if vmConsolePath {
			instanceID := vmlabConsoleInstanceID(request.URL.Path)
			if instanceID == "" || s.services.VMLab == nil {
				writeAPIError(writer, http.StatusNotFound, "virtual machine console was not found")
				return
			}
			consoleInstance, err = s.services.VMLab.AuthorizeConsole(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, instanceID)
			if err != nil {
				status, message := http.StatusForbidden, "access to this virtual machine is denied"
				if errors.Is(err, vmlab.ErrNotFound) {
					status, message = http.StatusNotFound, "virtual machine console was not found"
				} else if errors.Is(err, vmlab.ErrConflict) {
					status, message = http.StatusConflict, "virtual machine is not running"
				} else if errors.Is(err, vmlab.ErrUnavailable) {
					status, message = http.StatusServiceUnavailable, "virtual machine console is unavailable"
				}
				s.recordAudit(request.Context(), user, "ws.v8.connect", instanceID, request.URL.Path, "failed", "VM console access denied or unavailable")
				writeAPIError(writer, status, message)
				return
			}
			hostID = consoleInstance.HostID
		}
		if hostID == "" && !desktopPath && !vmConsolePath && !k8sPath {
			s.recordAudit(request.Context(), user, "ws.v8.connect", hostID, request.URL.Path, "failed", "host id is required")
			writeAPIError(writer, http.StatusBadRequest, "host id is required")
			return
		}
		if s.services.Hosts == nil && !vmConsolePath && !k8sPath {
			writeAPIError(writer, http.StatusServiceUnavailable, "host authorization is unavailable")
			return
		}
		var authorizedHost hosts.Host
		if !vmConsolePath && !k8sPath {
			if authorizedHost, err = s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID); err != nil {
				s.recordAudit(request.Context(), user, "ws.v8.connect", hostID, request.URL.Path, "failed", "host access denied")
				writeAPIError(writer, http.StatusForbidden, "host access denied")
				return
			}
		}
		request = request.WithContext(context.WithValue(request.Context(), v8WebSocketUserKey{}, hosts.User{ID: user.ID, Role: user.Role}))
		target := hostID
		if vmConsolePath {
			target = consoleInstance.ID
		}
		s.recordAudit(request.Context(), user, "ws.v8.connect", target, request.URL.Path, "success", "V8 WebSocket admitted")
		if hostID != "" && !vmConsolePath {
			guard := &hostAccessWriter{ResponseWriter: writer, allowed: func() bool {
				current, authErr := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
				if authErr != nil || s.services.Hosts == nil {
					return false
				}
				_, accessErr := s.services.Hosts.AuthorizeHost(hosts.User{ID: current.ID, Role: current.Role}, hostID)
				return accessErr == nil
			}}
			defer func() {
				if guard.connection != nil {
					_ = guard.connection.Close()
				}
			}()
			// Terminal sessions are recorded (output only) when enabled.
			if request.URL.Path == "/ws/v8/terminal" && s.services.TermRec != nil {
				name := authorizedHost.Name
				if name == "" {
					name = authorizedHost.Address
				}
				guard.recorder = s.services.TermRec.Start(termrec.Meta{UserID: user.ID, Username: user.Username, HostID: hostID, HostName: name})
				defer guard.recorder.Close()
			}
			next.ServeHTTP(guard, request)
			return
		}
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
		rateKey := ""
		if agentID := strings.TrimSpace(request.Header.Get("X-V8-Agent-ID")); agentID != "" {
			rateKey = "agent:" + agentID
		} else if agentID := strings.TrimSpace(request.URL.Query().Get("agentId")); agentID != "" {
			rateKey = "agent:" + agentID
		}
		if s.v8AgentRateLimit != nil && !s.v8AgentRateLimit.AllowKey(request, rateKey) {
			writeAPIError(writer, http.StatusTooManyRequests, "rate limit exceeded")
			return
		}
		next.ServeHTTP(writer, request)
	})
}

func isDeprecatedPanelRoute(path string) bool {
	for _, prefix := range runtimecontract.DeprecatedTransportPrefixes() {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

func isDeprecatedStaticAsset(path string) bool {
	return strings.HasPrefix(path, "/static/") && !strings.HasPrefix(path, "/static/react/")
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
	// Probe status pages are public by design: an unguessable token in the
	// path, read-only, nothing but the checks the page was given.
	s.mux.HandleFunc("/status/", s.probeStatusPage)
	s.mux.HandleFunc("/ready", s.ready)
	if s.services.Smoke != nil {
		s.mux.Handle("/internal/smoke", s.services.Smoke.Handler())
	}
	// Prometheus scrapes this bounded, secret-free endpoint directly. It is
	// intentionally outside the browser API gateway because a Prometheus
	// server cannot present a panel session cookie.
	if s.services.Metrics != nil {
		s.mux.Handle("/metrics", metricsAccessGuard(s.services.Metrics.Handler(), os.Getenv("PANEL_V8_METRICS_TOKEN")))
	}
	s.mux.HandleFunc("/login", s.login)
	s.mux.HandleFunc("/login/qrcode.js", s.qrLoginScript)
	s.mux.HandleFunc("/login/qr/start", s.qrLoginStart)
	s.mux.HandleFunc("/login/qr/status", s.qrLoginStatus)
	s.mux.HandleFunc("/login/qr/approve", s.qrLoginApprove)
	s.mux.HandleFunc("/logout", s.logout)
	s.mux.HandleFunc("/api/v8/agent/enrollment-token", s.agentEnrollmentToken)
	s.mux.HandleFunc("/api/v8/agent/windows/bootstrap.ps1", s.windowsBootstrapScript)
	// Bootstrap scripts are fetched by a host's shell, which has no panel
	// session, so they live outside the authenticated /api/v8 gateway.
	s.mux.HandleFunc("/agent/windows/bootstrap.ps1", s.windowsBootstrapScript)
	s.mux.HandleFunc("/agent/windows/server-panel-agent.exe", s.windowsAgentArtifact)
	s.mux.HandleFunc("/agent/linux/", s.linuxAgentArtifact)
	s.mux.Handle("/agent/v8/register", s.v8AgentGuard(http.HandlerFunc(s.agentRegister)))
	s.mux.Handle("/agent/v8/heartbeat", s.v8AgentGuard(http.HandlerFunc(s.agentHeartbeat)))
	s.mux.Handle("/agent/v8/relay-credential", s.v8AgentGuard(http.HandlerFunc(s.agentRelayCredential)))
	s.mux.Handle("/agent/v8/metrics", s.v8AgentGuard(http.HandlerFunc(s.agentMetrics)))
	s.mux.Handle("/agent/v8/inventory", s.v8AgentGuard(http.HandlerFunc(s.agentInventory)))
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
	// Agents refresh their inventory every few seconds; only the first
	// discovery is an event worth keeping (refreshes were ~10k rows a day).
	if len(previous) > 0 {
		return nil
	}
	if s.services.Audit != nil {
		_ = s.services.Audit.Record(ctx, audit.Event{UserID: "agent", Username: "agent", Role: "agent", Action: "host.inventory.discover", HostID: hostID, Target: "source=agent", Outcome: "success", Message: "inventory discovered"})
	}
	if s.services.LogCenter != nil {
		_ = s.services.LogCenter.Record(ctx, logcenter.Entry{Source: "agent", Level: "info", HostID: hostID, Message: "agent inventory received"})
	}
	return nil
}

// credentialAPI is intentionally write-only from the browser's perspective:
// secrets are encrypted by the server and only the public reference is
// returned. Host records store the reference, never the credential material.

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

type monitoringHistorian interface {
	History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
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
	network := s.runtimeMetadataForRequest(request)
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "agentId": id, "hostId": host.ID, "registrationToken": token, "expiresInSeconds": 900, "installCommand": s.windowsInstallCommand(request, token, host.ID, id), "linuxInstallCommand": s.linuxInstallCommand(request, token, host.ID, id), "panelScheme": network.PanelScheme, "panelBaseURL": network.PanelBaseURL, "websocketScheme": network.WebsocketScheme, "agentEndpoint": network.AgentEndpoint})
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
	network := s.runtimeMetadataForRequest(request)
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "registrationToken": token, "expiresAt": enrollment.ExpiresAt, "installCommand": s.windowsInstallCommand(request, token, "", ""), "linuxInstallCommand": s.linuxInstallCommand(request, token, "", ""), "panelScheme": network.PanelScheme, "panelBaseURL": network.PanelBaseURL, "websocketScheme": network.WebsocketScheme, "agentEndpoint": network.AgentEndpoint})
}

// windowsInstallCommand is the PowerShell one-liner shown with a token. A
// host-bound token (re-registration) must be presented with its Host and
// Agent IDs; without them the panel treats it as a generic enrollment.
func (s *Server) windowsInstallCommand(request *http.Request, token, hostID, agentID string) string {
	network := s.runtimeMetadataForRequest(request)
	panelURL := network.PanelBaseURL
	if panelURL == "" {
		return ""
	}
	agentURI, agentSHA := strings.TrimSpace(os.Getenv("PANEL_V4_WINDOWS_AGENT_URI")), strings.TrimSpace(os.Getenv("PANEL_V4_WINDOWS_AGENT_SHA256"))
	if agentURI == "" && agentSHA == "" {
		// The release carries a Windows Agent built from the same commit.
		agentURI, agentSHA = panelURL+"/agent/windows/server-panel-agent.exe", artifactSHA256(filepath.Join(releaseRoot(), "server-panel-agent.exe"))
	}
	if !validArtifactURL(agentURI) || !validSHA256(agentSHA) {
		return ""
	}
	bootstrapURL := panelURL + "/agent/windows/bootstrap.ps1"
	ids := ""
	if hostID != "" {
		ids += " -HostId " + powerShellSingleQuote(hostID)
	}
	if agentID != "" {
		ids += " -AgentId " + powerShellSingleQuote(agentID)
	}
	// A self-signed HTTPS panel: pin its certificate for the downloads and
	// hand it to the Agent.
	pin := ""
	if pem := s.selfSignedPanelPEM(panelURL); pem != "" {
		if thumbprint := certificateSHA1(pem); thumbprint != "" {
			pin = "[Net.ServicePointManager]::SecurityProtocol=[Net.SecurityProtocolType]::Tls12; [Net.ServicePointManager]::ServerCertificateValidationCallback={param($a,$c) $c.GetCertHashString() -eq '" + thumbprint + "'}; "
			ids += " -PanelCaPem " + powerShellSingleQuote(base64.StdEncoding.EncodeToString([]byte(pem)))
		}
	}
	// Run from an administrator PowerShell; -ExecutionPolicy Bypass covers
	// machines whose policy blocks downloaded scripts.
	return pin + "$p=Join-Path $env:TEMP ('server-panel-agent-install-'+[guid]::NewGuid().ToString('N')+'.ps1'); Invoke-WebRequest -UseBasicParsing " + powerShellSingleQuote(bootstrapURL) + " -OutFile $p; powershell -NoProfile -ExecutionPolicy Bypass -File $p -PanelUrl " + powerShellSingleQuote(panelURL) + " -AgentUri " + powerShellSingleQuote(agentURI) + " -AgentSha256 " + powerShellSingleQuote(agentSHA) + " -RegistrationToken " + powerShellSingleQuote(token) + ids + "; Remove-Item $p"
}

// windowsAgentArtifact serves the release's Windows Agent executable.
func (s *Server) windowsAgentArtifact(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	path := filepath.Join(releaseRoot(), "server-panel-agent.exe")
	if _, err := os.Stat(path); err != nil {
		writeAPIError(writer, http.StatusNotFound, "the Windows Agent is not part of this release")
		return
	}
	writer.Header().Set("Content-Type", "application/octet-stream")
	writer.Header().Set("Cache-Control", "no-store")
	if digest := artifactSHA256(path); digest != "" {
		writer.Header().Set("X-Checksum-Sha256", digest)
	}
	http.ServeFile(writer, request, path)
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
	body, err := os.ReadFile(filepath.Join(releaseRoot(), "deploy", "agent", "install-windows.ps1"))
	if err != nil {
		body, err = os.ReadFile(filepath.Join("deploy", "agent", "install-windows.ps1"))
	}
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
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) && !validEnrollmentEnvelope(payload.Envelope) {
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
		relayCredential, relayErr := s.registerRelayAgent(request.Context(), result, payload.Identity)
		if relayErr != nil {
			writeAPIError(writer, http.StatusBadGateway, "relay registration failed")
			return
		}
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		response := map[string]any{"success": true, "agentId": result.AgentID, "hostId": result.HostID, "credential": result.Credential, "host": map[string]any{"name": host.Name, "address": host.Address, "connectionMode": "agent"}}
		if relayCredential != "" {
			s.addRelayEnrollment(response, relayCredential)
		}
		_ = json.NewEncoder(writer).Encode(response)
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
	relayCredential, relayErr := s.registerRelayAgent(request.Context(), result, payload.Identity)
	if relayErr != nil {
		writeAPIError(writer, http.StatusBadGateway, "relay registration failed")
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	response := map[string]any{"success": true, "agentId": result.AgentID, "hostId": result.HostID, "credential": result.Credential}
	if relayCredential != "" {
		s.addRelayEnrollment(response, relayCredential)
	}
	_ = json.NewEncoder(writer).Encode(response)
}

func (s *Server) registerRelayAgent(ctx context.Context, result protocol.RegisterResponse, identity protocol.Identity) (string, error) {
	if s == nil || strings.TrimSpace(s.services.RelayRegisterURL) == "" || strings.TrimSpace(s.services.RelayPanelCredential) == "" || result.AgentID == "" || result.HostID == "" || identity.MachineID == "" {
		if s != nil && (strings.TrimSpace(s.services.RelayRegisterURL) != "" || strings.TrimSpace(s.services.RelayPanelCredential) != "") {
			return "", errors.New("relay registration configuration is incomplete")
		}
		return "", nil
	}
	body, err := json.Marshal(map[string]string{"agentId": result.AgentID, "hostId": result.HostID, "machineId": identity.MachineID})
	if err != nil {
		return "", err
	}
	relayEndpoint, err := remote.ValidateRelayEndpoint(strings.TrimSpace(s.services.RelayRegisterURL))
	if err != nil {
		return "", err
	}
	// Registration is an HTTPS request even when the same Relay endpoint is
	// advertised as WSS for tunnel upgrades.
	relayEndpoint.Scheme = "https"
	relayEndpoint.Path = strings.TrimRight(relayEndpoint.Path, "/") + "/relay/v8/agent/register"
	relayEndpoint.RawQuery = ""
	relayEndpoint.Fragment = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, relayEndpoint.String(), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.services.RelayPanelCredential)
	req.Header.Set("X-V8-Actor", "panel")
	req.Header.Set("X-V8-Audience", "relay-panel")
	req.Header.Set("X-V8-Scope", "tunnel:panel")
	transport, err := remote.NewHTTPTransport(remote.ProxyConfig{TrustedCAPEM: s.services.RelayTrustedCAPEM})
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 15 * time.Second, Transport: transport}
	response, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", fmt.Errorf("relay registration rejected: %s", response.Status)
	}
	var decoded struct {
		RelayCredential string `json:"relayCredential"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&decoded) != nil {
		return "", errors.New("relay registration response is invalid")
	}
	if strings.TrimSpace(decoded.RelayCredential) == "" {
		return "", errors.New("relay registration returned no credential")
	}
	return strings.TrimSpace(decoded.RelayCredential), nil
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
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) {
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
	// The probe map places hosts behind NAT where their heartbeats come from.
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	probe.ObserveNodeAddress(payload.HostID, clientAddress)
	secure := s.services.ProxyPolicy.IsHTTPS(request)
	if ip := net.ParseIP(clientAddress); ip != nil && ip.IsLoopback() {
		secure = true // the panel's own server
	}
	if s.services.AgentTransports != nil {
		s.services.AgentTransports.Observe(payload.HostID, secure)
	}
	if s.services.HostConnections != nil {
		s.services.HostConnections.ObserveAgent(payload.HostID, payload.AgentID, true, 0, nil)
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
	answer := map[string]any{"success": true, "status": record.Status, "agentVersion": record.Version, "protocolVersion": protocol.Version, "protocolCompatible": agentVersionCompatible(record.Version)}
	// An Agent on plain HTTP is told where the HTTPS panel is and which
	// certificate it presents; current Agents verify it and switch.
	if !secure && s.services.PanelTLS != nil {
		// The certificate served at the address this Agent already uses.
		pemText, _ := s.services.PanelTLS.PinFor(s.services.PanelTLS.HTTPSURL(request.Host))
		answer["httpsPort"], answer["httpsCaPem"] = s.services.PanelTLS.Port, pemText
	}
	_ = json.NewEncoder(writer).Encode(answer)
}

// agentRelayCredential lets an already authenticated Agent recover a volatile
// Relay credential after the Relay process restarts. Relay registration is
// intentionally in-memory, so the Agent must be able to refresh this
// transport-only secret without consuming a new enrollment token or changing
// its durable Panel credential/identity.
func (s *Server) agentRelayCredential(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload protocol.HeartbeatRequest
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid relay credential envelope")
		return
	}
	host, record, ok := s.authenticatedAgentRecord(request, payload.Envelope)
	if !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	}
	credential, err := s.registerRelayAgent(request.Context(), protocol.RegisterResponse{AgentID: record.AgentID, HostID: host.ID}, payload.Identity)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "relay credential refresh failed")
		return
	}
	if strings.TrimSpace(credential) == "" {
		writeAPIError(writer, http.StatusServiceUnavailable, "relay is not configured")
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "relayCredential": credential, "agentId": record.AgentID, "hostId": host.ID})
}

func (s *Server) agentMetrics(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload protocol.MetricsRequest
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid metrics envelope")
		return
	}
	if _, ok := s.authenticatedAgent(request, payload.Envelope); !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	}
	var normalizedSample monitoring.Sample
	if err := json.Unmarshal(payload.Sample, &normalizedSample); err != nil {
		writeAPIError(writer, http.StatusBadRequest, "metrics sample is invalid")
		return
	}
	if err := monitoring.ValidateSample(normalizedSample); err != nil {
		writeAPIError(writer, http.StatusBadRequest, "metrics sample is invalid")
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
	// The Agent payload is the V8 telemetry ingress. Normalize it into the
	// bounded Prometheus registry after durable Agent liveness is updated;
	// monitoring_samples remains migration-only and is never written here.
	if s.services.Metrics != nil {
		hostName := ""
		if s.services.Hosts != nil {
			if host, hostErr := s.services.Hosts.AuthorizeHost(hosts.User{ID: "agent", Role: "admin"}, payload.HostID); hostErr == nil {
				hostName = host.Name
			}
		}
		normalizedSample.Source = "agent"
		normalizedSample.ConnectionStatus = record.Status
		if ingestErr := s.services.Metrics.RecordSample(payload.HostID, hostName, normalizedSample); ingestErr != nil {
			writeAPIError(writer, http.StatusBadGateway, "metrics normalization failed")
			return
		}
	}
	if s.services.HostConnections != nil {
		s.services.HostConnections.ObserveAgent(payload.HostID, payload.AgentID, true, 0, nil)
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
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) {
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
		// ?preview=1 shows the page to a signed-in administrator checking the
		// Settings → Security sign-in page options.
		if cookie, err := request.Cookie(sessionCookie); err == nil && request.URL.Query().Get("preview") != "1" {
			if _, userErr := s.services.Auth.CurrentUser(request.Context(), cookie.Value); userErr == nil {
				http.Redirect(writer, request, "/servers", http.StatusFound)
				return
			}
		}
		s.renderLoginPage(writer, request, http.StatusOK, "", "")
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
	username := request.FormValue("username")
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	if s.loginRateLimit != nil && !s.loginRateLimit.AllowKey(request, "login:"+clientAddress) {
		s.renderLoginPage(writer, request, http.StatusTooManyRequests, username, "登录请求过于频繁，请稍后重试。")
		return
	}
	unknown := auth.User{ID: "unknown", Username: username, Role: "unknown"}
	observe := func(userID string, success bool, reason string) {
		if s.services.Security != nil {
			s.services.Security.ObserveLogin(request.Context(), security.LoginObservation{Username: username, UserID: userID, IP: clientAddress, UserAgent: request.UserAgent(), DeviceID: request.FormValue("fp"), Success: success, Reason: reason})
		}
	}
	if pending := request.FormValue("mfa_token"); pending != "" {
		session, user, err := s.services.Auth.CompleteMFA(request.Context(), pending, request.FormValue("code"), clientAddress)
		switch {
		case errors.Is(err, auth.ErrInvalidCode):
			s.recordAudit(request.Context(), unknown, "auth.mfa", "", clientAddress, "failed", "invalid one-time code")
			observe("", false, "mfa")
			s.renderLogin(writer, request, http.StatusUnauthorized, loginPageData{Username: username, MFAToken: pending, Remember: request.FormValue("remember") == "1", CredentialError: "验证码不正确，请重新输入当前显示的 6 位数字。"})
			return
		case errors.Is(err, auth.ErrLocked):
			s.recordAudit(request.Context(), unknown, "auth.login", "", clientAddress, "failed", "account locked")
			observe("", false, "locked")
			s.notifySecurity("账号已锁定 / Account locked", "用户 "+username+" 因多次登录失败被临时锁定，来源地址 "+clientAddress)
			s.renderLoginPage(writer, request, http.StatusForbidden, username, "多次验证失败，账号已被临时锁定，请稍后再试或联系管理员解锁。")
			return
		case err != nil:
			s.renderLoginPage(writer, request, http.StatusUnauthorized, username, "两步验证已过期，请重新输入账号和密码。")
			return
		}
		s.recordAudit(request.Context(), user, "auth.login", "", clientAddress, "success", "login succeeded (two-factor)")
		observe(user.ID, true, "")
		s.finishLogin(writer, request, session)
		return
	}
	session, user, pending, err := s.services.Auth.SignIn(request.Context(), auth.LoginInput{Username: username, Password: request.FormValue("password"), ClientAddress: clientAddress, UserAgent: request.UserAgent()})
	switch {
	case errors.Is(err, auth.ErrMFARequired):
		s.renderLogin(writer, request, http.StatusOK, loginPageData{Username: user.Username, MFAToken: pending, Remember: request.FormValue("remember") == "1"})
		return
	case errors.Is(err, auth.ErrLocked):
		s.recordAudit(request.Context(), unknown, "auth.login", "", clientAddress, "failed", "account locked")
		observe("", false, "locked")
		s.notifySecurity("账号已锁定 / Account locked", "用户 "+username+" 因多次登录失败被临时锁定，来源地址 "+clientAddress)
		s.renderLoginPage(writer, request, http.StatusForbidden, username, "多次登录失败，账号已被临时锁定，请稍后再试或联系管理员解锁。")
		return
	case errors.Is(err, auth.ErrAddressDenied):
		s.recordAudit(request.Context(), unknown, "auth.login", "", clientAddress, "failed", "address not allowed")
		observe("", false, "denied")
		s.renderLoginPage(writer, request, http.StatusForbidden, username, "当前网络地址不在允许登录的范围内，请联系管理员。")
		return
	case err != nil:
		s.recordAudit(request.Context(), unknown, "auth.login", "", clientAddress, "failed", "authentication failed")
		observe("", false, "failed")
		s.renderLoginPage(writer, request, http.StatusUnauthorized, username, "用户名或密码错误，请检查账号和密码。")
		return
	}
	s.recordAudit(request.Context(), user, "auth.login", "", clientAddress, "success", "login succeeded")
	observe(user.ID, true, "")
	s.finishLogin(writer, request, session)
}

func (s *Server) finishLogin(writer http.ResponseWriter, request *http.Request, session auth.Session) {
	// The server enforces the idle timeout and extends active sessions, so a
	// remembered cookie only needs the policy's longest lifetime (30 days);
	// tying it to the first expiry made browsers drop sessions still in use.
	// Without "keep me signed in" it lasts until the browser closes.
	remember := request.FormValue("remember") == "1" && !s.loginSettings(request).RememberDisabled
	s.setSessionCookie(writer, request, session, remember)
	http.Redirect(writer, request, "/servers", http.StatusFound)
}
func (s *Server) logout(writer http.ResponseWriter, request *http.Request) {
	if cookie, err := request.Cookie(sessionCookie); err == nil {
		if user, userErr := s.services.Auth.CurrentUser(request.Context(), cookie.Value); userErr == nil {
			s.recordAudit(request.Context(), user, "auth.logout", "", s.services.ProxyPolicy.ClientAddress(request), "success", "logout succeeded")
		}
		if err := s.services.Auth.Logout(request.Context(), cookie.Value); err != nil {
			http.Error(writer, "退出登录失败，请重试", http.StatusInternalServerError)
			return
		}
	}
	http.SetCookie(writer, &http.Cookie{Name: s.sessionCookieName(request), Value: "", Path: "/", HttpOnly: true, Secure: s.secureCookie(request), SameSite: http.SameSiteStrictMode, MaxAge: -1})
	http.Redirect(writer, request, "/login", http.StatusFound)
}

func (s *Server) secureCookie(request *http.Request) bool {
	return s.services.ProxyPolicy.IsHTTPS(request)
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
func metricsAccessGuard(next http.Handler, token string) http.Handler {
	token = strings.TrimSpace(token)
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		host, _, err := net.SplitHostPort(request.RemoteAddr)
		if err != nil {
			host = request.RemoteAddr
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			next.ServeHTTP(writer, request)
			return
		}
		presented := strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
		if token != "" && subtle.ConstantTimeCompare([]byte(presented), []byte(token)) == 1 {
			next.ServeHTTP(writer, request)
			return
		}
		writer.Header().Set("WWW-Authenticate", `Bearer realm="server-panel-metrics"`)
		http.Error(writer, "metrics require a local scraper or PANEL_V8_METRICS_TOKEN", http.StatusUnauthorized)
	})
}

// addRelayEnrollment tells a newly registered Agent which Relay to fall back
// to and which CA signs it, alongside its Relay-only credential.
func (s *Server) addRelayEnrollment(response map[string]any, relayCredential string) {
	response["relayCredential"] = relayCredential
	if endpoints := splitList(os.Getenv("PANEL_V8_RELAY_ENDPOINTS")); len(endpoints) > 0 {
		response["relayEndpoints"] = endpoints
	}
	if pem := strings.TrimSpace(s.services.RelayTrustedCAPEM); pem != "" {
		response["trustedCaPem"] = s.services.RelayTrustedCAPEM
	}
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
	token := strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, "/status/"), "/")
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

// certificateSHA1 is the Windows thumbprint of the first certificate in pem.
func certificateSHA1(pemText string) string {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return ""
	}
	sum := sha1.Sum(block.Bytes) //nolint:gosec // Windows certificate thumbprints are SHA-1 by definition
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}
