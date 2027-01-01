package web

// The protected V8 gateway: its authentication, per-route authorization and
// auditing, the host scope of a request, and the WebSocket guards.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/aiprompts"
	"github.com/dapenginfo/server-panel-v4/internal/aitools"
	"github.com/dapenginfo/server-panel-v4/internal/sitestage"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/apitoken"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/batchexec"
	"github.com/dapenginfo/server-panel-v4/internal/blackbox"
	"github.com/dapenginfo/server-panel-v4/internal/cloudsync"
	"github.com/dapenginfo/server-panel-v4/internal/contract"
	deploymentruntime "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/directfile"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hostprofile"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/hostwatch"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"github.com/dapenginfo/server-panel-v4/internal/mongoadmin"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	"github.com/dapenginfo/server-panel-v4/internal/redisadmin"
	hostrepository "github.com/dapenginfo/server-panel-v4/internal/repository/host"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
	aiv8service "github.com/dapenginfo/server-panel-v4/internal/service/ai"
	dashboardv8service "github.com/dapenginfo/server-panel-v4/internal/service/dashboard"
	hostservice "github.com/dapenginfo/server-panel-v4/internal/service/host"
	mcpv8service "github.com/dapenginfo/server-panel-v4/internal/service/mcp"
	pluginv8service "github.com/dapenginfo/server-panel-v4/internal/service/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/dapenginfo/server-panel-v4/internal/terminal"
	"github.com/dapenginfo/server-panel-v4/internal/termrec"
	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"github.com/gin-gonic/gin"
)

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
				if clientIP := s.services.ProxyPolicy.ClientAddress(request); clientIP != "" && !s.services.Auth.Policy(ctx).AddressAllowed(clientIP) {
					return v8server.Principal{}, errors.New("API token access denied from this network")
				}
				token, err := s.services.APITokens.Verify(ctx, bearer)
				if err != nil {
					return v8server.Principal{}, err
				}
				if token.ReadOnly && request.Method != http.MethodGet && request.Method != http.MethodHead && request.Method != http.MethodOptions {
					return v8server.Principal{}, errors.New("read-only API token")
				}
				if err := token.Allows(request.URL.Path); err != nil {
					return v8server.Principal{}, err
				}
				user, err := s.services.Auth.User(ctx, token.UserID)
				if err != nil {
					return v8server.Principal{}, err
				}
				restricted := ""
				if user.MustChangePassword {
					restricted = "password"
				} else if user.MFASetupRequired {
					restricted = "mfa"
				}
				return v8server.Principal{ID: user.ID, Username: user.Username, Role: user.Role, Restricted: restricted, AuthMethod: "apitoken"}, nil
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
			return errors.New("route permission is not configured")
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
		// An auditor reads audit records, logs, recordings and reports and
		// nothing else (LA5); the handlers scope what each route returns.
		if principal.Role == auth.RoleAuditor {
			if !auditorAllowed(path, request.Method) {
				return errors.New("auditor account: audit records, logs, recordings and reports only")
			}
			if permission == "host-access" {
				if hostID := v8RequestHostID(request); hostID != "" {
					request.Header.Set("X-V8-Host-ID", hostID)
				}
			}
			return nil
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
				return v8server.ErrHostIDRequired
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
			return errors.New("route permission is not configured")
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
		outcome := "success"
		message := request.Method + " " + request.URL.Path
		if status >= http.StatusBadRequest {
			outcome = "failed"
			message += fmt.Sprintf(" → %d", status)
			if reason := v8server.FailureMessage(ctx); reason != "" {
				message += " " + reason
			}
		}
		if _, ai := aiCaller(request); ai {
			message += " · via " + firstNonEmpty(callerVia(request), "AI")
		}
		s.recordAudit(ctx, auth.User{ID: principal.ID, Username: principal.Username, Role: principal.Role}, "api.v8.request", hostID, request.URL.Path, outcome, message)
	}
	limiter := v8server.NewRateLimiter(apiRateLimit(), time.Minute)
	limiter.SetClientAddress(s.services.ProxyPolicy.ClientAddress)
	gateway := v8server.NewGateway(v8server.Config{
		Public:              s.mux,
		Authenticate:        authenticate,
		Authorize:           s.withReauth(authorize),
		Audit:               auditRequest,
		APIContractHash:     contract.Hash(),
		APIVersion:          "v8",
		APIVersionHash:      runtimecontract.APIVersionHash(),
		RateLimit:           limiter,
		TrustContractHeader: true,
	})
	gateway.API().Use(s.recoveryMiddleware())
	gateway.API().Use(settingsWriteGuardMiddleware())
	service := hostservice.NewHostService(hostrepository.NewAccessAdapter(s.services.Hosts), s.services.HostManager)
	if s.services.Credentials != nil {
		service.SetCredentialResolver(s.services.Credentials)
	}
	service.SetAudit(func(ctx context.Context, actor hosts.User, action, target, outcome, message string) {
		s.recordAudit(ctx, auth.User{ID: actor.ID, Role: actor.Role}, action, target, target, outcome, message)
	})
	if automation := s.services.AIAutomation; automation != nil {
		service.SetCreated(func(host hosts.Host) {
			automation.OnEvent(aiauto.Event{Kind: aiauto.TriggerHostAdded, Title: "新主机接入 / Host added: " + host.Name, Text: "主机 " + host.Name + "（" + host.Address + "）已加入面板", HostID: host.ID})
		})
	}
	hostHandler := v8api.NewHostHandler(service, s.agentCapabilities)
	hostHandler.SetTunnelObserver(s.services.AgentTunnel)
	hostHandler.SetHidden(drillHosts.has)
	hostHandler.SetPlatformSnapshotStore(software.NewPostgresPlatformSnapshotStore(s.services.Database))
	if s.services.TrustedHostKeys != nil {
		hostHandler.SetSSHHostKeys(&v8api.SSHHostKeys{Store: s.services.TrustedHostKeys, Check: s.services.HostKey, Audit: func(ctx context.Context, actor hosts.User, action, target, outcome, message string) {
			s.recordAudit(ctx, auth.User{ID: actor.ID, Role: actor.Role}, action, target, target, outcome, message)
		}})
	}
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
		observability.Plans = s.services.HostPlans
		observability.Hidden = drillHosts.has
		if s.services.Agents != nil && s.services.AgentTunnel != nil {
			agents, tunnel := s.services.Agents, s.services.AgentTunnel
			observability.AgentAway = func(ctx context.Context, hostID string) bool {
				record, err := agents.ByHost(ctx, hostID)
				return err == nil && record.AgentID != "" && !tunnel.Online(record.AgentID)
			}
		}
		if s.services.Probe != nil {
			observability.Places = func(hostIDs []string) map[string]monitoring.HostPlace {
				places := map[string]monitoring.HostPlace{}
				for hostID, info := range s.services.Probe.HostPlaces(hostIDs) {
					places[hostID] = monitoring.HostPlace{CountryCode: info.CountryCode, Country: info.Country, Region: info.Region, City: info.City}
				}
				return places
			}
		}
	}
	v8api.RegisterMonitoringV8Routes(gateway.API(), &v8api.MonitoringV8Handler{Access: s.services.Hosts, Monitor: s.services.Monitor, History: monitoringHistory, Observability: observability, Prometheus: s.services.Prometheus, TopHistory: s.services.TopHistory, Rollup: s.services.Rollup, Alerts: s.services.Alerts, Audit: s.services.Audit})
	v8api.RegisterDashboardRoutes(gateway.API(), v8api.NewDashboardHandler(dashboardv8service.NewService(s.services.Dashboard)))
	dockerV8 := newDockerV8(s.services)
	v8api.RegisterDockerRoutes(gateway.API(), v8api.NewDockerHandler(dockerV8))
	mcpService := mcpv8service.NewService(s.services.MCPRegistry, s.services.MCP)
	v8api.RegisterMCPRoutes(gateway.API(), v8api.NewMCPHandler(mcpService))
	pluginService := pluginv8service.NewService(s.services.Plugins, mcpService, s.services.Audit)
	pluginService.StartReconciliation(s.runtimeShutdown)
	s.services.MCPRegistry.PendingPlugin = func(ctx context.Context) (string, error) {
		bounded, stop := context.WithTimeout(ctx, 500*time.Millisecond)
		defer stop()
		j, err := s.services.Plugins.Lifecycle(bounded)
		if err != nil {
			return "", err
		}
		if j != nil {
			return j.PluginID, nil
		}
		return "", nil
	}
	v8api.RegisterPluginRoutes(gateway.API(), v8api.NewPluginHandler(pluginService).WithTrust(s.services.Settings, s.services.Audit))
	v8api.RegisterDeploymentRoutes(gateway.API(), v8api.NewDeploymentHandler(s.services.Deployment))
	v8api.RegisterAppCenterRoutes(gateway.API(), v8api.NewAppCenterHandler(s.services.AppCenter))
	var settingsStore settings.Store
	if s.services.Settings != nil {
		settingsStore = s.services.Settings.Store
	}
	wireHostMoves(s.services.BackupCenter, s.services.HostExec, settingsStore, s.services.Credentials)
	v8api.RegisterBackupRoutes(gateway.API(), v8api.NewBackupHandler(s.services.BackupCenter))
	v8api.RegisterVMLabRoutes(gateway.API(), v8api.NewVMLabHandler(s.services.VMLab))
	v8api.RegisterVMLabDesktopRoutes(gateway.API(), v8api.NewVMLabDesktopHandler(vmlabDesktops))
	v8api.RegisterCredentialRoutes(gateway.API(), v8api.NewCredentialHandler(s.services.Credentials, s.services.Credentials).SetUsage(credentialUsage{s}, s.services.Audit))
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
	aiRuns := aiv8service.NewService(s.services.AI, aiProviders, s.services.Hosts, s.services.Audit)
	v8api.RegisterAIRoutes(gateway.API(), v8api.NewAIHandler(aiRuns, s.services.AIOps))
	if s.services.AI != nil {
		// Runs a restart interrupted continue once Agents have reconnected.
		go func() {
			select {
			case <-time.After(30 * time.Second):
			case <-s.runtimeShutdown:
				return
			}
			ctx, cancel := context.WithCancel(context.Background())
			go func() { <-s.runtimeShutdown; cancel() }()
			aiRuns.ResumeInterrupted(ctx, func(err error) []byte {
				return []byte("data: {\"type\":\"error\",\"status\":\"failed\"}\n\n")
			})
		}()
	}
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
		if err := fileaccess.CheckRead(func() bool {
			var levels hosts.LevelChecker
			if s.services.Hosts != nil {
				levels = s.services.Hosts
			}
			return hosts.RequireLevel(levels, actor, hostID, hosts.LevelManage) == nil
		}, remotePath); err != nil {
			return 0, "", err
		}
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
	fileDownloads.RegisterRoutes(gateway.API())

	workflowHandler := v8api.NewWorkflowHandler(s.services.TaskCenter, s.services.Transfers, s.services.TransferCoordinator, s.services.Auth, s.services.Hosts, s.services.Audit, s.services.Settings)
	workflowHandler.Notices = s.services.SecurityNotices
	workflowHandler.RetentionShortened = retentionShortened(&s.services)
	if s.services.AuditSeals != nil {
		workflowHandler.AuditHealth = func(ctx context.Context) (any, error) { return buildAuditHealth(ctx, &s.services, true) }
	}
	v8api.RegisterWorkflowRoutes(gateway.API(), workflowHandler)
	systemHandler := v8api.NewSystemHandler(s.services.Settings, s.services.Auth, s.services.AI, s.services.NotifyChannels, s.services.PortMap, s.services.Audit, func() map[string]any {
		return map[string]any{"version": s.runtimeMeta.ServerVersion, "productVersion": s.runtimeMeta.ProductVersion, "commit": s.runtimeMeta.BuildCommit, "schemaVersion": s.runtimeMeta.DatabaseSchemaVersion, "relayEndpoints": splitList(os.Getenv("PANEL_V8_RELAY_ENDPOINTS")), "bind": os.Getenv("PANEL_V4_BIND"), "trustedProxies": splitList(os.Getenv("PANEL_V4_TRUSTED_PROXY_CIDRS"))}
	})
	systemHandler.ClientAddress = s.services.ProxyPolicy.ClientAddress
	systemHandler.Digest = s.newDigestService()
	var cloudSealer cloudsync.Sealer
	if s.services.Credentials != nil {
		cloudSealer = cloudsync.Sealer{Seal: s.services.Credentials.EncryptSecret, Open: s.services.Credentials.DecryptSecret}
	}
	systemHandler.CloudSync = cloudsync.NewStore(s.services.Database, cloudSealer)
	if s.services.Database != nil {
		systemHandler.HostProfiles = hostprofile.NewStore(s.services.Database)
	}
	if s.services.Hosts != nil {
		systemHandler.CloudHosts = func() []hosts.Host {
			items, err := s.services.Hosts.AccessibleHosts(alertHubUser)
			if err != nil {
				return nil
			}
			return items
		}
	}
	v8api.RegisterSystemRoutes(gateway.API(), systemHandler)
	accountHandler := v8api.NewAccountHandler(s.services.Auth, s.services.HostMeta, s.services.Hosts, s.services.Settings, s.services.Audit, s.services.ProxyPolicy.ClientAddress, func(request *http.Request) string {
		if cookie, err := request.Cookie(sessionCookie); err == nil {
			return cookie.Value
		}
		return ""
	})
	if s.services.Credentials != nil {
		accountHandler.SetClientSettingsSealer(s.services.Credentials.EncryptSecret, s.services.Credentials.DecryptSecret)
	}
	accountHandler.Mail, accountHandler.BaseURL, accountHandler.Notices = s.services.SystemMail, s.panelBaseURL, s.services.SecurityNotices
	if s.services.NotifyChannels != nil {
		accountHandler.MailChannels = s.services.NotifyChannels
	}
	accountHandler.SSO, accountHandler.SSOCallbackURL = s.services.SSO, s.ssoCallbackURL
	v8api.RegisterAccountRoutes(gateway.API(), accountHandler)
	v8api.RegisterClientDiagnosticsRoutes(gateway.API(), &v8api.ClientDiagnosticsHandler{Store: s.services.ClientDiagnostics, Audit: s.services.Audit})
	v8api.RegisterNotificationRoutes(gateway.API(), v8api.NewNotificationHandler(s.services.Notifications, s.services.Audit))
	v8api.RegisterSoftwareRoutes(gateway.API(), v8api.NewSoftwareHandler(s.services.Software))
	v8api.RegisterMarketRoutes(gateway.API(), v8api.NewMarketHandler(s.services.Market))
	k8sHandler := v8api.NewK8sHandler(s.services.K8s)
	v8api.RegisterK8sRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sChangeRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sStreamRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sMonitoringRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sOpsRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sHARoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sNetworkRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sHelmRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sConvertRoutes(gateway.API())
	v8api.RegisterK8sBackupRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sDeliveryRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sReleaseRoutes(gateway.API(), k8sHandler)
	if s.services.K8s != nil {
		s.services.K8s.SealBlackbox = func(ctx context.Context, hostID, detail string) error {
			store := s.blackboxStore()
			if store == nil {
				return errors.New("black box unavailable")
			}
			return store.RequestSeal(ctx, hostID, blackbox.SealRequest{
				Reason: blackbox.ReasonManual,
				Detail: detail,
				At:     time.Now().UTC(),
			})
		}
	}
	v8api.RegisterK8sOpsABRoutes(gateway.API(), k8sHandler)
	v8api.RegisterK8sOpsCDRoutes(gateway.API(), k8sHandler)
	v8api.RegisterPortMapRoutes(gateway.API(), v8api.NewPortMapHandler(s.services.PortMap, s.services.Audit, s.services.ProxyPolicy.ClientAddress))
	v8api.RegisterSecurityRoutes(gateway.API(), v8api.NewSecurityHandler(s.services.Security, s.services.Audit))
	if s.services.Database != nil {
		security.SetFleetBanDB(s.services.Database)
	}
	v8api.RegisterSecurityP0P1Routes(gateway.API(), &v8api.SecurityP0P1Handler{Hosts: s.services.Hosts, Exec: s.services.HostExec, K8s: s.services.K8s})
	if s.services.Probe != nil {
		s.services.Probe.OnIncident = func(ctx context.Context, check probe.Check, inc probe.Incident, results []probe.Result) {
			detail := inc.Reason
			for _, r := range results {
				if !r.OK && r.Detail != nil {
					if sn, ok := r.Detail["snippet"].(string); ok && sn != "" {
						detail += "\n\n" + sn
						break
					}
				}
			}
			hostID := ""
			for _, node := range check.Nodes {
				if node != probe.PanelNode && !strings.HasPrefix(node, "public:") {
					hostID = node
					break
				}
			}
			if hostID != "" && s.services.Blackbox != nil {
				_ = s.services.Blackbox.RequestSeal(ctx, hostID, blackbox.SealRequest{
					Reason: blackbox.ReasonAlert,
					Detail: "probe down: " + check.Name,
					At:     inc.StartedAt,
				})
			}
			aiauto.InvestigateIncident(ctx, aiauto.IncidentSignal{
				Source:   "probe",
				Severity: "critical",
				HostID:   hostID,
				Title:    "拨测故障：" + check.Name,
				Detail:   detail,
			}, aiauto.IncidentEvidenceProviders{})
		}
	}
	v8api.RegisterProbeRoutes(gateway.API(), v8api.NewProbeHandler(s.services.Probe, s.services.Audit))
	s.panelHTTPS = &v8api.PanelHTTPSHandler{TLS: s.services.PanelTLS, Transports: s.services.AgentTransports, Audit: s.services.Audit}
	if s.services.SiteSSL != nil {
		s.panelHTTPS.Issue = s.services.SiteSSL.IssueLocal
	}
	if hub := s.services.AlertHub; hub != nil {
		s.panelHTTPS.Notify = func(level, title, text string) {
			hub.Fire(context.Background(), alerthub.Signal{Source: "panel", Key: "panel.certificate", Level: level, Title: title, Text: stamped(text), NoAI: true})
		}
	}
	v8api.RegisterPanelHTTPSRoutes(gateway.API(), s.panelHTTPS)
	v8api.RegisterPanelMigrationRoutes(gateway.API(), &v8api.PanelMigrationHandler{Service: s.services.PanelMigration, Audit: s.services.Audit})
	v8api.RegisterPanelBackupRoutes(gateway.API(), &v8api.PanelBackupHandler{Store: panelbackup.Store{Dir: os.Getenv("PANEL_BACKUP_DIR")}, Copies: panelCopies(s.services), Smoke: s.services.Smoke, Audit: s.services.Audit, Logs: s.services.PanelLog, Upgrades: s.panelUpgrader()})
	v8api.RegisterPanelSelfCheckRoutes(gateway.API(), s.panelSelfCheck())
	v8api.RegisterDesktopAccountRoutes(gateway.API(), v8api.NewDesktopAccountsHandler(s.services.DesktopAccounts, s.services.Audit))
	v8api.RegisterSiteSSLRoutes(gateway.API(), v8api.NewSiteSSLHandler(s.services.SiteSSL, s.services.Audit))
	hostSoftHandler := v8api.NewHostSoftHandler(newHostSoft(s.services.HostExec), s.services.Audit)
	hostSoftHandler.SetTrials(s.services.Trials)
	v8api.RegisterHostSoftRoutes(gateway.API(), hostSoftHandler)
	v8api.RegisterStorageRoutes(gateway.API(), v8api.NewStorageHandler(newHostStorage(s.services.HostExec), s.services.Audit))
	v8api.RegisterHostAppsRoutes(gateway.API(), &v8api.HostAppsHandler{Service: newHostApps(s.services.HostExec), Audit: s.services.Audit})
	v8api.RegisterHostAccountRoutes(gateway.API(), &v8api.HostAccountsHandler{For: newHostAccounts(s.services.HostExec), Audit: s.services.Audit})
	v8api.RegisterCronLogRoutes(gateway.API(), v8api.NewCronLogHandler(s.services.CronLogs, s.services.Audit, s.services.DockerStats))
	prompts := &aiprompts.Service{}
	if s.services.Settings != nil && s.services.Settings.Store != nil {
		prompts.Store = s.services.Settings.Store
	}
	v8api.RegisterAIPromptRoutes(gateway.API(), v8api.NewAIPromptsHandler(prompts, s.services.Audit))
	v8api.RegisterSecretStoreRoutes(gateway.API(), &v8api.SecretStoreHandler{Stores: s.services.SecretStores, Audit: s.services.Audit})
	v8api.RegisterGitDeployRoutes(gateway.API(), v8api.NewGitDeployHandler(s.services.GitDeploy, s.services.Audit, func(user hosts.User, hostID string) error {
		if s.services.Hosts == nil {
			return errors.New("hosts are unavailable")
		}
		_, err := s.services.Hosts.AuthorizeHost(user, hostID)
		return err
	}))
	// Registered without the command channel too (they answer 503), so every
	// contract route is served.
	v8api.RegisterBatchExecRoutes(gateway.API(), &v8api.BatchExecHandler{Batches: s.services.Batches, Scripts: batchexec.NewScriptStore(s.services.Database)})
	v8api.RegisterFailedServicesRoutes(gateway.API(), &v8api.FailedServicesHandler{Settings: s.services.Settings, Hosts: s.services.Hosts, BuiltIn: monitoring.HarmlessFailures(), Changed: ignoredFailures.forget})
	changeHandler := &v8api.AssetChangesHandler{Inventory: s.services.Inventory, Hosts: s.services.Hosts, Rules: s.services.ChangeRules, Audit: s.services.Audit, Report: reportOutsideChange(s.services.Security)}
	changeHandler.CanChange = func(user hosts.User, hostID string) bool {
		return hosts.RequireLevel(s.services.Hosts, user, hostID, hosts.LevelOperate) == nil
	}
	if pilot := s.services.Autopilot; pilot != nil {
		changeHandler.Profile = func(ctx context.Context) string { return pilot.Settings(ctx).Profile }
	}
	if feed := s.services.Duty; feed != nil {
		changeHandler.Changed = feed.Invalidate
	}
	if ops := s.services.AIOps; ops != nil {
		changeHandler.Plan = ops.Plan
	}
	v8api.RegisterAssetChangeRoutes(gateway.API(), changeHandler)
	v8api.RegisterGroupConsistencyRoutes(gateway.API(), s.groupConsistencyHandler())
	s.startGroupChecks()
	v8api.RegisterBlueprintRoutes(gateway.API(), &v8api.BlueprintHandler{Runner: s.services.Blueprints, Hosts: s.services.Hosts, Audit: s.services.Audit})
	s.startBlueprints()
	v8api.RegisterBackupDrillRoutes(gateway.API(), &v8api.BackupDrillHandler{Service: s.services.BackupCenter, Runner: s.services.Drills})
	s.startDrills()
	s.startTrials()
	s.startLogAudit()
	s.startLogSearch()
	s.startAuditDetect()
	s.startGuard()
	s.startAuditKeep()
	registerAgentDiagnoseRoute(gateway.API(), s)
	v8api.RegisterFileOpsRoutes(gateway.API(), &v8api.FileOpsHandler{Files: s.services.Files})
	v8api.RegisterDockerOpsRoutes(gateway.API(), &v8api.DockerOpsHandler{Docker: s.services.DockerOps})
	expiry := &hostExpiryWatcher{hub: s.services.AlertHub, store: hostprofile.NewStore(s.services.Database), hosts: s.services.Hosts}
	v8api.RegisterHostProfileRoutes(gateway.API(), &v8api.HostProfileHandler{Store: expiry.store, Hosts: s.services.Hosts, Changed: func() { expiry.check(context.Background(), time.Now()) }})
	if s.services.Database != nil && s.services.AlertHub != nil {
		go expiry.run(s.runtimeShutdown)
	}
	if s.services.Database != nil && s.services.AlertHub != nil && s.services.HostPlans != nil && s.services.Hosts != nil {
		traffic := &hostTrafficWatcher{hub: s.services.AlertHub, plans: s.services.HostPlans, hosts: s.services.Hosts}
		go traffic.run(s.runtimeShutdown)
	}
	v8api.RegisterAutoUpdateRoutes(gateway.API(), s.startAutoUpdates())
	images := &imageWatch{docker: dockerV8, hub: s.services.AlertHub, audit: s.services.Audit}
	if s.services.Settings != nil && s.services.Hosts != nil {
		images.settings, images.hosts = s.services.Settings, s.services.Hosts
		if s.services.DockerController != nil {
			go images.run(s.runtimeShutdown)
		}
	}
	registerImageWatchRoutes(gateway.API(), images)
	watches := &hostWatch{hub: s.services.AlertHub, audit: s.services.Audit, states: map[string]*hostwatch.State{}, offsets: map[string]int64{}, last: map[string]time.Time{}}
	if s.services.Settings != nil && s.services.Hosts != nil && s.services.HostExec != nil {
		watches.settings, watches.hosts, watches.exec = s.services.Settings, s.services.Hosts, s.services.HostExec.RunRoot
		go watches.run(s.runtimeShutdown)
	}
	registerHostWatchRoutes(gateway.API(), watches)
	registerSiteMoveRoutes(gateway.API(), s.newSiteMove(), s.services.Audit)
	fileDist := s.newFileDist()
	if fileDist != nil && s.services.Database != nil {
		go runFileDist(fileDist, s.runtimeShutdown)
	}
	registerFileDistRoutes(gateway.API(), fileDist, s.services.Audit)
	registerDatabaseImportRoutes(gateway.API(), s.services.HostExec, s.services.Credentials, s.services.Audit)
	var mongo *mongoadmin.Service
	if s.services.HostExec != nil {
		mongo = &mongoadmin.Service{Run: s.services.HostExec.RunWithSecretEnv}
	}
	registerMongoRoutes(gateway.API(), mongo, s.services.Credentials, s.services.Audit)
	dnsManage := &dnsManager{accounts: s.services.SiteSSL, audit: s.services.Audit, checked: map[string]time.Time{}}
	if s.services.Settings != nil {
		dnsManage.settings = s.services.Settings
		if s.services.HostExec != nil {
			dnsManage.exec = s.services.HostExec.RunRoot
		}
		if s.services.SiteSSL != nil {
			go dnsManage.run(s.runtimeShutdown)
		}
	}
	registerDNSRoutes(gateway.API(), dnsManage)
	var runRoot func(context.Context, hosts.User, string, string, time.Duration) (hostexec.Result, error)
	if s.services.HostExec != nil {
		runRoot = s.services.HostExec.RunRoot
	}
	var shareStore shareSettings
	if s.services.Settings != nil {
		shareStore = s.services.Settings
	}
	registerFileShareRoutes(gateway.API(), shareStore, runRoot, s.services.Audit)
	registerFileFetchRoutes(gateway.API(), runRoot, s.services.Audit)
	registerDockerJobRoutes(gateway.API(), runRoot, s.services.Audit)
	registerWireGuardRoutes(gateway.API(), runRoot, s.services.Audit)
	staging := &v8api.SiteStageHandler{Audit: s.services.Audit}
	if exec := s.services.HostExec; exec != nil && s.services.Hosts != nil {
		staging.Hosts = s.services.Hosts
		staging.Service = &sitestage.Service{Exec: func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error) {
			result, err := exec.RunRoot(ctx, hosts.User{ID: "site-staging", Role: "admin"}, hostID, script, timeout)
			return result.Output, err
		}}
	}
	v8api.RegisterSiteStageRoutes(gateway.API(), staging)
	beat := newPanelBeat()
	beat.db, beat.hub, beat.audit = s.services.Database, s.services.AlertHub, s.services.Audit
	if s.services.Settings != nil {
		beat.settings = s.services.Settings
	}
	registerPanelBeatRoutes(gateway.API(), beat)
	if beat.settings != nil && beat.db != nil {
		go beat.run(s.runtimeShutdown)
	}
	redis := &v8api.RedisHandler{Levels: s.services.Hosts, Credentials: s.services.Credentials, Audit: s.services.Audit}
	if s.services.HostExec != nil {
		redis.Redis = &redisadmin.Service{Run: s.services.HostExec.Run, RunWithEnv: s.services.HostExec.RunWithSecretEnv}
	}
	v8api.RegisterRedisRoutes(gateway.API(), redis)
	v8api.RegisterTermRecRoutes(gateway.API(), &v8api.TermRecHandler{Store: s.services.TermRec, Audit: s.services.Audit, SetEnabled: func(c *gin.Context, enabled bool) error {
		if s.services.Settings == nil || s.services.Settings.Store == nil {
			return errors.New("settings are unavailable")
		}
		return s.services.Settings.Store.SetMany(c.Request.Context(), map[string]string{termRecSettingKey: map[bool]string{true: "on", false: "off"}[enabled]})
	}, SetDesktopEnabled: func(c *gin.Context, enabled bool) error {
		if s.services.Settings == nil || s.services.Settings.Store == nil {
			return errors.New("settings are unavailable")
		}
		return s.services.Settings.Store.SetMany(c.Request.Context(), map[string]string{desktopRecSettingKey: map[bool]string{true: "on", false: "off"}[enabled]})
	}})
	v8api.RegisterAPITokenRoutes(gateway.API(), &v8api.APITokenHandler{Tokens: s.services.APITokens, Audit: s.services.Audit, Notices: s.services.SecurityNotices})
	alertCenter := &v8api.AlertCenterHandler{Hub: s.services.AlertHub, Alerts: s.services.Alerts, Hosts: s.services.Hosts, Insight: s.services.Insight, Audit: s.services.Audit, Exec: s.hostExec(), ReadRoute: readOnlyAllowed, Remedies: s.services.Remedies, Impact: hostImpact(s.services), Inventory: s.services.Inventory, Rollup: s.services.Rollup, TopHistory: s.services.TopHistory, Postmortems: s.services.AIAutomation, Launches: blueprintLaunches(&s.services)}
	alertCenter.P95 = metricP95(s.services.Prometheus)
	v8api.RegisterAlertCenterRoutes(gateway.API(), alertCenter)
	v8api.RegisterAlertFatigueRoutes(gateway.API(), alertCenter)
	autopilotHandler := &v8api.AutopilotHandler{Autopilot: s.services.Autopilot, Audit: s.services.Audit, Remedies: s.services.Remedies}
	v8api.RegisterAutopilotRoutes(gateway.API(), autopilotHandler)
	v8api.RegisterRemedyTrackRoutes(gateway.API(), autopilotHandler)
	v8api.RegisterTrialRoutes(gateway.API(), &v8api.TrialHandler{Trials: s.services.Trials, Audit: s.services.Audit, CanHost: s.dutyCanHost})
	logAudit := s.logAuditHandler()
	v8api.RegisterLogAuditRoutes(gateway.API(), logAudit)
	v8api.RegisterAuditTimelineRoutes(gateway.API(), logAudit)
	v8api.RegisterLogSearchRoutes(gateway.API(), s.logSearchHandler(logAudit))
	v8api.RegisterAuditDetectRoutes(gateway.API(), s.auditDetectHandler(logAudit))
	if s.services.AuditSeals != nil {
		v8api.RegisterAuditKeepRoutes(gateway.API(), s.auditKeepHandler())
	} else {
		v8api.RegisterAuditKeepRoutes(gateway.API(), nil)
	}
	v8api.RegisterRecoveryRoutes(gateway.API(), &v8api.RecoveryHandler{Recovery: s.services.Recovery})
	v8api.RegisterGuardRoutes(gateway.API(), &v8api.GuardHandler{Guard: s.services.Guard, Hosts: s.services.Hosts, Audit: s.services.Audit, Keep: func(ctx context.Context, user hosts.User, username, hostID, dir, stamp string) (recovery.Point, error) {
		return keepGuardSnapshot(ctx, &s.services, user, username, hostID, dir, stamp)
	}})
	v8api.RegisterDeletionRoutes(gateway.API(), &v8api.DeletionHandler{Card: deletionCard(&s.services), Keep: deletionKeep(&s.services)})
	v8api.RegisterK8sExportRoutes(gateway.API(), &v8api.K8sExportHandler{K8s: s.services.K8s, Keep: k8sExportKeep(&s.services)})
	v8api.RegisterDutyRoutes(gateway.API(), &v8api.DutyHandler{Duty: s.services.Duty, Audit: s.services.Audit, CanHost: s.dutyCanHost, Handovers: dutyHandovers(&s.services)})
	v8api.RegisterBlackboxRoutes(gateway.API(), &v8api.BlackboxHandler{Store: s.blackboxStore(), Hosts: s.services.Hosts, RequestSeal: s.requestBlackboxSeal})
	if s.services.AIEvals != nil {
		evals := s.services.AIEvals
		v8api.DefaultModelChanged = func(userID, providerID, model string) {
			_, _ = evals.Start(context.Background(), userID, providerID, model)
		}
	}
	v8api.RegisterAIExtraRoutes(gateway.API(), &v8api.AIExtraHandler{Core: s.services.AI, Diagnostics: aiv8service.NewService(s.services.AI, aiProviders, s.services.Hosts, s.services.Audit), Automation: s.services.AIAutomation, Knowledge: s.services.AIKnowledge, MCPClient: s.services.MCPClient, Evals: s.services.AIEvals, FetchDocument: aitools.FetchDocument, RunbookRunner: s.services.Runbooks, Audit: s.services.Audit, Hosts: s.services.Hosts})
	aiWorkspaces := &v8api.AIWorkspaceHandler{Core: s.services.AI, Files: s.services.AIWorkspaceFiles, Audit: s.services.Audit}
	v8api.RegisterAIWorkspaceRoutes(gateway.API(), aiWorkspaces)
	// The code editor works on the same workspaces (when they are available).
	ideFiles, _ := s.services.AIWorkspaceFiles.(v8api.IDEFiles)
	v8api.RegisterIDERoutes(gateway.API(), &v8api.IDEHandler{Workspace: aiWorkspaces, IDE: ideFiles, Audit: s.services.Audit})
	if s.services.Database != nil {
		aiauto.SetIncidentDB(s.services.Database)
		terminal.SetSnippetDB(s.services.Database)
	}
	v8api.RegisterAIWorkflowRoutes(gateway.API(), &v8api.AIWorkflowHandler{Core: s.services.AI, Hosts: s.services.Hosts, K8s: s.services.K8s, Backups: s.services.BackupCenter})
	var monitorHistory interface {
		History(ctx context.Context, hostID, rangeName string) ([]monitoring.HistoryPoint, error)
	}
	if mh, ok := s.services.Monitor.(interface {
		History(ctx context.Context, hostID, rangeName string) ([]monitoring.HistoryPoint, error)
	}); ok {
		monitorHistory = mh
	}
	v8api.RegisterPanelEnhancementRoutes(gateway.API(), &v8api.PanelEnhancementsHandler{Exec: s.services.HostExec, Hosts: s.services.Hosts, Monitoring: monitorHistory, Backups: s.services.BackupCenter})
	databaseHandler := v8api.NewDatabaseHandler(s.services.DatabaseService, s.services.Credentials, s.services.DatabaseBackups, s.services.TaskCenter)
	if s.services.Settings != nil {
		databaseHandler.WithConnectionStore(s.services.Settings.Store)
	}
	databaseHandler.SetRecovery(s.services.Recovery)
	v8api.RegisterDatabaseRoutes(gateway.API(), databaseHandler)
	v8api.RegisterReplicationRoutes(gateway.API(), newReplication(s.services))
	v8api.RegisterPITRRoutes(gateway.API(), newPITR(s.services))
	desktopHandler := v8api.NewDesktopHandler(s.services.RemoteDesktop)
	if s.services.BrowserRDP != nil {
		desktopHandler.WithRDPRenderer(s.services.BrowserRDP.Available)
	}
	v8api.RegisterDesktopRoutes(gateway.API(), desktopHandler)
	// Browser WebSockets use the same protected V8 gateway as HTTP requests.
	// The protocol guard still owns the upgrade and host admission details,
	// while Gateway supplies request IDs, contract headers and rate limiting.
	browserHandler := &agenttunnel.BrowserHandler{Auth: s.services.Auth, Sessions: s.services.AgentSessions, Tunnel: s.services.AgentTunnel, HostConnections: s.services.HostConnections, Agents: s.services.Agents, Desktop: s.services.RemoteDesktop, Audit: s.services.Audit}
	if s.services.Hosts != nil {
		browserHandler.Levels = s.services.Hosts
	}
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
	gateway.WebSocket("/vmlab/instances/:instanceId/vnc", s.v8WebSocketGuard(&vmlabVNCHandler{Service: s.services.VMLab, Audit: s.services.Audit}))
	// Container terminals are authorized per cluster by the K8s service and
	// the cluster's RBAC, not by host.
	// One TCP connection per socket, from a port the Windows client listens on.
	gateway.WebSocket("/forward", s.v8WebSocketGuard(&tcpForwardHandler{server: s}))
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
	gateway.API().POST("/hosts/:hostId/agent/ssh-install", func(c *gin.Context) { s.agentSSHInstall(c.Writer, c.Request, c.Param("hostId")) })
	gateway.API().GET("/hosts/:hostId/agent/ssh-install", func(c *gin.Context) { s.agentSSHInstall(c.Writer, c.Request, c.Param("hostId")) })
	gateway.API().POST("/hosts/:hostId/agent/ssh-repair", func(c *gin.Context) { s.agentSSHRepair(c.Writer, c.Request, c.Param("hostId")) })
	gateway.API().GET("/hosts/:hostId/agent/ssh-repair", func(c *gin.Context) { s.agentSSHRepair(c.Writer, c.Request, c.Param("hostId")) })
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

// readOnlyAllowed: read-only accounts may read everything they can see, use
// their own account, and chat with the assistant (which then only gets
// read-only tools). Interactive channels (terminal, files, desktop, VM
// console) are refused because they can change the host.
// hostRouteLevel is the host permission a host route needs at the gateway.
func hostRouteLevel(path, method string) hosts.Level {
	switch {
	case path == "/ws/v8/terminal":
		return hosts.LevelManage
	// The raw Agent channel can open a root shell or send any operation, so
	// it needs what the terminal and scripts need. No page uses it.
	case path == "/ws/v8/agent":
		return hosts.LevelManage
	case strings.HasPrefix(path, "/ws/"):
		return hosts.LevelOperate
	case method == http.MethodDelete && strings.Contains(path, "/files/downloads/"):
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
		requestID := logctx.AcceptID(request.Header.Get("X-Request-ID"))
		request = request.WithContext(logctx.With(request.Context(), logctx.Fields{RequestID: requestID, Host: request.URL.Query().Get("hostId"), Module: logctx.ModuleOf(request.URL.Path)}))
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
			requiredLevel := hostRouteLevel(request.URL.Path, request.Method)
			guard := &hostAccessWriter{ResponseWriter: writer, allowed: func() bool {
				current, authErr := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
				if authErr != nil || s.services.Hosts == nil {
					return false
				}
				currentUser := hosts.User{ID: current.ID, Role: current.Role}
				if _, accessErr := s.services.Hosts.AuthorizeHost(currentUser, hostID); accessErr != nil {
					return false
				}
				return hosts.RequireLevel(s.services.Hosts, currentUser, hostID, requiredLevel) == nil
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
		requestID := logctx.AcceptID(request.Header.Get("X-Request-ID"))
		request = request.WithContext(logctx.With(request.Context(), logctx.Fields{RequestID: requestID, Host: request.URL.Query().Get("hostId"), Module: logctx.ModuleOf(request.URL.Path)}))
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

func settingsWriteGuardMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			ctx, unlock := aitools.SettingsWriteGuard(c.Request.Context(), c.Request.URL.Path)
			if unlock != nil {
				defer unlock()
				c.Request = c.Request.WithContext(ctx)
			}
		}
		c.Next()
	}
}
