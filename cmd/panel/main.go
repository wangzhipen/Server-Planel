// panel starts the V8 control plane.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/aieval"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/aitools"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/backup"
	"github.com/dapenginfo/server-panel-v4/internal/clientdiag"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/cronlog"
	"github.com/dapenginfo/server-panel-v4/internal/dashboard"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/desktopaccounts"
	"github.com/dapenginfo/server-panel-v4/internal/desktopdirect"
	"github.com/dapenginfo/server-panel-v4/internal/directfile"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/dockerstats"
	"github.com/dapenginfo/server-panel-v4/internal/gitdeploy"
	"github.com/dapenginfo/server-panel-v4/internal/healthcheck"
	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hostmeta"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/license"
	"github.com/dapenginfo/server-panel-v4/internal/logcenter"
	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/dapenginfo/server-panel-v4/internal/marketrun"
	"github.com/dapenginfo/server-panel-v4/internal/mcpserver"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"github.com/dapenginfo/server-panel-v4/internal/panelhost"
	"github.com/dapenginfo/server-panel-v4/internal/panellog"
	"github.com/dapenginfo/server-panel-v4/internal/panelmigrate"
	"github.com/dapenginfo/server-panel-v4/internal/paneltls"
	"github.com/dapenginfo/server-panel-v4/internal/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/portmap"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/dapenginfo/server-panel-v4/internal/runbook"
	"github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	dockerv8service "github.com/dapenginfo/server-panel-v4/internal/service/docker"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/sitessl"
	"github.com/dapenginfo/server-panel-v4/internal/smoke"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/dapenginfo/server-panel-v4/internal/terminal"
	"github.com/dapenginfo/server-panel-v4/internal/termrec"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"github.com/dapenginfo/server-panel-v4/internal/web"
	webassets "github.com/dapenginfo/server-panel-v4/web"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func main() {
	// The panel's own log: stderr (text, or JSON with PANEL_LOG_FORMAT=json)
	// and the recent lines the settings page shows.
	panelLog := panellog.Install()
	watchdog := startPanelWatchdog()
	dataDir := env("PANEL_DATA_DIR", "data")
	databaseURL := strings.TrimSpace(os.Getenv("PANEL_DATABASE_URL"))
	if databaseURL == "" {
		log.Fatalf("DATABASE_CONFIGURATION_REQUIRED: PANEL_DATABASE_URL must point to the PostgreSQL runtime")
	}
	databaseSchema := postgres.NormalizeSchemaPath(os.Getenv("PANEL_POSTGRES_SCHEMA_PATH"))
	// A host short of memory can take a while; a restart loop would not help it.
	startupContext, startupCancel := context.WithTimeout(context.Background(), 60*time.Second)
	runtimeDB, err := postgres.OpenRuntime(startupContext, databaseURL, databaseSchema, strings.EqualFold(os.Getenv("PANEL_DATABASE_ALLOW_REMOTE"), "true"))
	startupCancel()
	if err != nil {
		log.Fatalf("PostgreSQL runtime startup failed: %v", err)
	}
	defer runtimeDB.Close()
	database := runtimeDB.DB
	staticDir := env("PANEL_V4_STATIC_DIR", filepath.Join("web", "static"))
	assetsMode := strings.ToLower(env("PANEL_V4_ASSETS_MODE", "embed"))
	var embeddedStaticFS fs.FS
	if assetsMode == "filesystem" {
		if err := web.ValidateStaticDir(staticDir); err != nil {
			log.Fatalf("configure static assets: %v", err)
		}
	} else {
		embeddedStaticFS = webassets.StaticFS
	}
	proxyPolicy, err := web.ParseTrustedProxyPolicy(os.Getenv("PANEL_V4_TRUSTED_PROXY_CIDRS"))
	if err != nil {
		log.Fatalf("configure trusted proxies: %v", err)
	}
	credentialResolver, err := credentials.NewResolver(credentials.NewPostgresRepository(database), os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY"))
	if err != nil {
		log.Fatalf("configure credential resolver: %v", err)
	}
	// MFA secrets are sealed with the same key as host credentials.
	auth.SetSecretBox(auth.SecretBox{Seal: credentialResolver.EncryptSecret, Open: credentialResolver.DecryptSecret})
	authService := auth.NewService(auth.NewPGXStore(runtimeDB.Pool, database), 2*time.Hour)
	go func() {
		// Expired sessions cannot authenticate; purge them hourly so the table
		// does not grow without bound.
		for {
			purgeContext, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if removed, purgeErr := authService.PurgeExpiredSessions(purgeContext); purgeErr != nil {
				log.Printf("purge expired sessions: %v", purgeErr)
			} else if removed > 0 {
				log.Printf("purged %d expired sessions", removed)
			}
			cancel()
			time.Sleep(time.Hour)
		}
	}()
	taskCenterStore := taskcenter.NewPostgresStore(database)
	taskCenterService := taskcenter.NewService(taskCenterStore)
	logCenterService := logcenter.NewService(logcenter.NewPostgresStore(database))
	_ = logCenterService.Record(context.Background(), logcenter.Entry{Source: "panel", Level: "info", Message: "panel service initialized"})
	// Keep backups beside the persistent database by default. Release directories
	// are replaced during upgrades and may be read-only; using a relative
	// `data/backups` path there silently breaks backup creation after deployment.
	defaultBackupDir := filepath.Join(dataDir, "backups")
	backupService := backup.NewPostgresService(backup.NewPostgresStore(database), env("PANEL_V4_BACKUP_DIR", defaultBackupDir), databaseURL)
	licenseService := license.NewService(license.NewPostgresStore(database))
	hostMetaService := hostmeta.NewPostgresService(database)
	pluginService := plugin.NewPostgresService(database)
	inventoryService := inventory.NewService(inventory.NewPostgresStore(database)).WithChangeLog(inventory.NewSQLChangeLog(database))
	// Grant levels and expiry on host and host-group grants (idempotent).
	if err := hosts.EnsureAccessSchema(context.Background(), database); err != nil {
		log.Printf("host grant levels unavailable (grants act as \"operate\"): %v", err)
	}
	hostResolver := hosts.NewPGXAccessResolver(runtimeDB.Pool, database)
	taskCenterService.AccessibleHostIDs = func(ctx context.Context, userID, role string) ([]string, error) {
		visible, err := hostResolver.AccessibleHosts(hosts.User{ID: userID, Role: role})
		if err != nil {
			return nil, err
		}
		ids := make([]string, 0, len(visible))
		for _, host := range visible {
			ids = append(ids, host.ID)
		}
		return ids, nil
	}
	hostManager := hosts.NewPGXService(runtimeDB.Pool, database)
	directResolver := remote.NewDirectResolver(hostResolver, credentialResolver)
	// Package-manager and verified artifact operations can legitimately exceed the
	// short interactive SSH default while remaining bounded by the software task
	// timeout and cancellation context. Keep one shared client so every direct
	// long-running operation receives the same explicit command deadline.
	sshClient := remote.NewSSHClient(remote.SSHClientOptions{CommandTimeout: 10 * time.Minute})
	var hostKeyCallback ssh.HostKeyCallback
	if knownHostsPath := os.Getenv("PANEL_V4_KNOWN_HOSTS"); knownHostsPath != "" {
		// A damaged file must not keep the whole panel from starting: without
		// it SSH hosts fall back to the keys pinned in the panel.
		if parsed, knownErr := knownhosts.New(knownHostsPath); knownErr != nil {
			log.Printf("SSH known hosts %s is not usable, using pinned host keys only: %v", knownHostsPath, knownErr)
		} else {
			hostKeyCallback = parsed
		}
	} else if fingerprints := parseHostKeyFingerprints(os.Getenv("PANEL_V4_SSH_HOST_KEY_FINGERPRINTS")); len(fingerprints) > 0 {
		hostKeyCallback = remote.NewFingerprintHostKeyCallback(fingerprints)
	}
	baseHostKeyCallback := hostKeyCallback
	// Keys an admin confirmed on first connect, so Direct SSH hosts work
	// without a known_hosts file on the panel server.
	trustedHostKeys, trustedHostKeysErr := remote.NewTrustedHostKeyStore(context.Background(), database)
	if trustedHostKeysErr != nil {
		log.Printf("trusted SSH host keys are unavailable: %v", trustedHostKeysErr)
		trustedHostKeys = nil
	}
	hostKeyCallback = remote.WithPinnedHostKeys(baseHostKeyCallback, func(hostname string) (ssh.PublicKey, bool, error) {
		address, _, splitErr := net.SplitHostPort(hostname)
		if splitErr != nil {
			address = hostname
		}
		return vmlab.ManagedGuestSSHHostKey(context.Background(), database, address)
	}, func(hostname string) (ssh.PublicKey, bool, error) {
		if trustedHostKeys == nil {
			return nil, false, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return trustedHostKeys.Lookup(ctx, hostname)
	})
	connectionPool := remote.NewConnectionPool(sshClient, remote.ConnectionPoolOptions{})
	monitorCollector := monitoring.NewDirectCollector(directResolver, connectionPool, hostKeyCallback)
	// Prometheus is the sole V1.1 monitoring history backend. The panel keeps
	// a bounded scrape registry for Agent/direct telemetry and queries the
	// configured Prometheus endpoint for ranges. A missing backend degrades
	// monitoring only; host and task control paths remain available.
	metricsRegistry := monitoring.NewMetricRegistry()
	hostPlans, hostPlansErr := monitoring.NewHostPlanStore(context.Background(), database)
	if hostPlansErr != nil {
		// Plans are an extra on the overview: the panel still has to start.
		log.Printf("host plan storage is unavailable: %v", hostPlansErr)
		hostPlans = nil
	} else {
		metricsRegistry.OnSample = func(hostID string, sample monitoring.Sample) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := hostPlans.ObserveSample(ctx, hostID, sample); err != nil {
				log.Printf("host traffic could not be saved for %s: %v", hostID, err)
			}
		}
	}
	prometheusURL := strings.TrimSpace(os.Getenv("PANEL_PROMETHEUS_URL"))
	if prometheusURL == "" {
		prometheusURL = "http://127.0.0.1:9090"
	}
	prometheusClient, prometheusErr := monitoring.NewPrometheusClient(prometheusURL, &http.Client{Timeout: 12 * time.Second})
	if prometheusErr != nil {
		log.Printf("configure Prometheus client: %v", prometheusErr)
		prometheusClient = nil
	}
	prometheusMode := monitoring.PrometheusMode(strings.ToUpper(strings.TrimSpace(os.Getenv("PANEL_PROMETHEUS_MODE"))))
	if prometheusMode == "" {
		prometheusMode = monitoring.PrometheusManaged
	}
	prometheusManager, prometheusManagerErr := monitoring.NewPrometheusManager(prometheusMode, prometheusURL, prometheusClient)
	if prometheusManagerErr != nil {
		log.Printf("configure Prometheus manager: %v", prometheusManagerErr)
		prometheusManager = nil
	}
	agents := agent.NewPGXRepository(runtimeDB.Pool, database)
	agentSessions := agentsession.New(hostResolver, agents)
	agentTunnel := agenttunnel.New(agents, agentSessions)
	relayTrustedCAPEM := readRelayTrustedCA()
	relayRegisterURL := strings.TrimSpace(os.Getenv("PANEL_V8_RELAY_REGISTER_URL"))
	if relayRegisterURL == "" {
		endpoints := splitCSV(os.Getenv("PANEL_V8_RELAY_ENDPOINTS"))
		if len(endpoints) > 0 {
			relayRegisterURL = endpoints[0]
		}
	}
	if relayRaw := strings.TrimSpace(os.Getenv("PANEL_V8_RELAY_ENDPOINTS")); relayRaw != "" {
		relayCredential := strings.TrimSpace(os.Getenv("PANEL_V8_RELAY_CREDENTIAL"))
		if relayCredential == "" {
			log.Fatalf("PANEL_V8_RELAY_CREDENTIAL is required when PANEL_V8_RELAY_ENDPOINTS is configured")
		}
		relayClient, relayErr := agenttunnel.NewRelayClient(agenttunnel.RelayClientConfig{Endpoints: splitCSV(relayRaw), Credential: relayCredential, TrustedCAPEM: relayTrustedCAPEM})
		if relayErr != nil {
			log.Fatalf("configure V8 Relay client: %v", relayErr)
		}
		agentTunnel.SetRelayConnector(relayClient)
	}
	dockerService := dockerservice.NewService(dockerservice.NewPostgresStore(database))
	dockerComposeRoots := parseDockerComposeRoots(os.Getenv("PANEL_V4_DOCKER_COMPOSE_ROOTS"))
	dockerController := &dockerservice.Controller{Hosts: hostResolver, Agents: agents, Sessions: agentSessions, Tunnel: agentTunnel, Store: dockerService, ComposeRoots: dockerComposeRoots, Direct: directResolver, SSH: connectionPool, HostKey: hostKeyCallback}
	databaseService := databaseservice.NewService(hostResolver, agents, credentialResolver, directResolver, connectionPool, hostKeyCallback, agentSessions, agentTunnel)
	operationService := &hostoperations.Service{Hosts: hostResolver, Direct: directResolver, SSH: connectionPool, HostKey: hostKeyCallback, Sessions: agentSessions, Tunnel: agentTunnel}
	remoteDesktop := remote.NewRemoteDesktopService(hostResolver, agents)
	remoteDesktop.SetTransportStatus(agentTunnel)
	directDesktop := &desktopdirect.Service{Direct: directResolver, SSH: connectionPool, HostKey: hostKeyCallback}
	remoteDesktop.SetDirectDesktop(directDesktop)
	artifactResolver := software.ArtifactResolver{
		PanelCacheURL:    strings.TrimSpace(os.Getenv("PANEL_V8_ARTIFACT_CACHE_URL")),
		TrustedMirrorURL: strings.TrimSpace(os.Getenv("PANEL_V8_ARTIFACT_MIRROR_URL")),
		TrustedHosts:     splitCSV(os.Getenv("PANEL_V8_ARTIFACT_TRUSTED_HOSTS")),
	}
	// Packages relayed for installs: the panel host's disk is small, and a
	// package is downloaded again when needed.
	artifactCache, err := software.NewArtifactManager(filepath.Join(dataDir, "software-artifacts"), 5<<30, 14*24*time.Hour)
	if err != nil {
		log.Fatalf("initialize software artifact cache: %v", err)
	}
	agentArtifactFiles := &deployment.AgentFileWorkspace{Sessions: agentSessions, Tunnel: agentTunnel}
	softwareService := software.NewService(hostResolver, software.NewPostgresStore(database), &software.RouterExecutor{Direct: &software.DirectExecutor{Direct: directResolver, SSH: connectionPool, HostKey: hostKeyCallback, Artifacts: artifactResolver, ArtifactCache: artifactCache}, Agent: &software.AgentExecutor{Sessions: agentSessions, Tunnel: agentTunnel, Artifacts: artifactResolver, ArtifactCache: artifactCache, ArtifactFiles: agentArtifactFiles}, Agents: agents})
	transferService := transfer.NewWithStore(transfer.AuthorizerFunc(func(ctx context.Context, userID, source, destination string) error {
		user, err := authService.User(ctx, userID)
		if err != nil {
			return err
		}
		if user.MustChangePassword || user.MFASetupRequired {
			return auth.ErrUnauthorized
		}
		actor := hosts.User{ID: user.ID, Role: user.Role}
		if source != "" {
			if _, err := hostResolver.AuthorizeLevel(actor, source, hosts.LevelView); err != nil {
				return err
			}
		}
		if destination != "" {
			if _, err := hostResolver.AuthorizeLevel(actor, destination, hosts.LevelOperate); err != nil {
				return err
			}
		}
		return nil
	}), transfer.NewPostgresRepository(database))
	transferService.TaskCenter = taskCenterService
	if err := transferService.RecoverInterrupted(context.Background()); err != nil {
		log.Printf("recover V4 transfers: %v", err)
	}
	auditService := audit.NewService(audit.NewPostgresStore(database))
	auditService.SetChainKey(audit.ChainKey(os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY")))
	operationService.Audit = auditService
	softwareService.Audit = auditService
	// Market installs compile from source or download large archives; allow
	// them more time than the 30-minute default.
	softwareService.Timeout = 90 * time.Minute
	// Downloads a host cannot reach are fetched by the panel and sent over.
	marketRelay := &software.MarketRelay{Agent: agentArtifactFiles, Direct: &software.DirectExecutor{Direct: directResolver, SSH: connectionPool, HostKey: hostKeyCallback}}
	softwareService.Market = &marketrun.Runner{Ops: operationService, Relay: marketRelay}
	marketService := &marketrun.Service{Ops: operationService, Hosts: hostResolver, Software: softwareService, Catalog: market.NewDiscoverer()}
	marketService.Catalog.Catalog(false)
	notificationService := notification.NewService(notification.NewPostgresStore(database))
	softwareService.TaskCenter = taskCenterService
	// Reconciling leftover tasks is housekeeping: a bad row must not keep
	// the whole panel from starting.
	if err := softwareService.ReconcileLifecycle(context.Background()); err != nil {
		log.Printf("reconcile software task lifecycle: %v", err)
	}
	if err := transferService.ReconcileLifecycle(context.Background()); err != nil {
		log.Printf("reconcile transfer task lifecycle: %v", err)
	}
	softwareService.OnLog = func(ctx context.Context, item software.Task, stream, message string) {
		_ = taskCenterService.AddLog(ctx, item.UserID, "admin", item.ID, stream, message)
		_ = logCenterService.Record(ctx, logcenter.Entry{Source: "task", Level: "info", UserID: item.UserID, HostID: item.HostID, TaskID: item.ID, Message: message})
	}
	// Runs after the market runner, Task Center and log forwarding are wired:
	// market tasks still running on their hosts are followed again.
	if _, err := softwareService.RecoverInterrupted(context.Background()); err != nil {
		log.Printf("recover V4 software tasks: %v", err)
	}
	taskCenterService.SourceActive = func(item taskcenter.Task) bool {
		return item.Source == taskcenter.SourceSoftware && softwareService.Resuming(item.SourceID)
	}
	transferCoordinator := transfer.NewCoordinator(transferService, agentSessions, agentTunnel)
	// Task Center actions delegate to the source executor and return the
	// mirrored record produced by the existing lifecycle callbacks. This keeps
	// cancel/retry from becoming a metadata-only operation.
	resolveTaskActor := func(ctx context.Context, userID string) hosts.User {
		if user, err := authService.User(ctx, userID); err == nil && user.ID != "" {
			return hosts.User{ID: user.ID, Role: user.Role}
		}
		return hosts.User{ID: userID, Role: "member"}
	}
	taskCenterService.CancelSource = func(ctx context.Context, item taskcenter.Task) (taskcenter.Task, error) {
		switch item.Source {
		case taskcenter.SourceTransfer:
			if _, err := transferService.Get(ctx, item.SourceID); err != nil {
				return taskcenter.Task{}, err
			}
			transferCoordinator.Cancel(item.SourceID)
			if _, err := transferService.Cancel(item.SourceID); err != nil {
				return taskcenter.Task{}, err
			}
		case taskcenter.SourceSoftware:
			actor := resolveTaskActor(ctx, item.UserID)
			if _, _, err := softwareService.Cancel(ctx, actor, item.SourceID); err != nil {
				return taskcenter.Task{}, err
			}
		case taskcenter.SourceDocker:
			// Docker tasks execute as one bounded Agent request; once a task is
			// running there is no safe cancellation boundary for the Docker API.
			return taskcenter.Task{}, taskcenter.ErrNotCancellable
		default:
			return taskcenter.Task{}, nil
		}
		updated, err := taskCenterService.Get(ctx, item.UserID, "admin", item.ID)
		if err == nil && (updated.Status == taskcenter.Cancelled || updated.Status == taskcenter.Cancelling) {
			return updated, nil
		}
		return taskcenter.Task{}, nil
	}
	taskCenterService.RetrySource = func(ctx context.Context, previous, reserved taskcenter.Task) (taskcenter.Task, error) {
		switch previous.Source {
		case taskcenter.SourceTransfer:
			user, err := authService.User(ctx, previous.UserID)
			if err != nil {
				return taskcenter.Task{}, err
			}
			original, err := transferService.Get(ctx, previous.SourceID)
			if err != nil {
				return taskcenter.Task{}, err
			}
			original.ID, original.Status, original.Transferred, original.Checksum = reserved.ID, transfer.Queued, 0, ""
			created, err := transferService.Create(ctx, original)
			if err != nil {
				return taskcenter.Task{}, err
			}
			go transferCoordinator.Run(context.Background(), hosts.User{ID: user.ID, Role: user.Role}, created.ID)
			if mirrored, getErr := taskCenterService.Get(ctx, created.UserID, user.Role, created.ID); getErr == nil {
				return mirrored, nil
			}
			return taskCenterService.Create(ctx, taskcenter.Task{ID: created.ID, UserID: created.UserID, Source: taskcenter.SourceTransfer, SourceID: created.ID, HostID: created.SourceHostID, Name: "文件传输 " + created.SourcePath, RetryOf: previous.ID, Attempt: previous.Attempt + 1})
		case taskcenter.SourceSoftware:
			actor := resolveTaskActor(ctx, previous.UserID)
			original, err := softwareService.Get(ctx, actor, previous.SourceID)
			if err != nil {
				return taskcenter.Task{}, err
			}
			created, err := softwareService.CreateWithID(ctx, actor, original.HostID, original.Operation, original.Software, original.Version, original.TargetDir, reserved.ID)
			if err != nil {
				return taskcenter.Task{}, err
			}
			if err := softwareService.Start(ctx, actor, created.ID); err != nil {
				return taskcenter.Task{}, err
			}
			if mirrored, getErr := taskCenterService.Get(ctx, created.UserID, actor.Role, created.ID); getErr == nil {
				return mirrored, nil
			}
			return taskCenterService.Create(ctx, taskcenter.Task{ID: created.ID, UserID: created.UserID, Source: taskcenter.SourceSoftware, SourceID: created.ID, HostID: created.HostID, Name: created.Operation + " " + created.Software, RetryOf: previous.ID, Attempt: previous.Attempt + 1})
		case taskcenter.SourceDocker:
			owner, ownerErr := authService.User(ctx, previous.UserID)
			if ownerErr != nil {
				return taskcenter.Task{}, ownerErr
			}
			actor := hosts.User{ID: owner.ID, Role: owner.Role}
			runtime := dockerv8service.NewService(dockerController, hostResolver, taskCenterService, auditService)
			return runtime.RunRetry(ctx, actor, reserved)
		case taskcenter.SourceOperations:
			actor := resolveTaskActor(ctx, previous.UserID)
			operation, err := taskcenter.DecodeOperationSource(previous.SourceID)
			if err != nil {
				return taskcenter.Task{}, err
			}
			if err := taskCenterService.Run(ctx, reserved, func(workerCtx context.Context) error {
				_, runErr := operationService.Run(workerCtx, actor, operation.HostID, operation.Request)
				return runErr
			}); err != nil {
				return taskcenter.Task{}, err
			}
			if current, getErr := taskCenterService.Get(ctx, previous.UserID, "admin", reserved.ID); getErr == nil {
				return current, nil
			}
			return reserved, nil
		default:
			return taskcenter.Task{}, taskcenter.ErrInvalidTransition
		}
	}
	transferCoordinator.OnComplete = func(ctx context.Context, user hosts.User, task transfer.Task) {
		outcome := "failed"
		message := "transfer relay " + string(task.Status)
		if task.Status == transfer.Success {
			outcome = "success"
			message = "transfer relay completed"
		}
		_ = auditService.Record(ctx, audit.Event{UserID: user.ID, Role: user.Role, Action: "transfer.relay.complete", HostID: task.SourceHostID, Target: task.ID, Outcome: outcome, Message: message})
	}
	settingsService := settings.NewService(settings.NewPostgresStore(database))
	notificationService.SetWebhookSettingsStore(settingsService.Store)
	historyRepository := monitoring.NewPrometheusHistoryRepository(prometheusClient, metricsRegistry)
	agentMonitorCollector := &monitoring.AgentCollector{Hosts: hostResolver, Agents: agents}
	monitorService := monitoring.NewService(&monitoring.RoutingCollector{Hosts: hostResolver, Direct: monitorCollector, Agent: agentMonitorCollector}, historyRepository)
	monitorService.Hosts = hostResolver
	topHistory := monitoring.NewTopHistory(database)
	monitorService.Top = topHistory
	rollup := monitoring.NewRollup(database)
	monitorService.Rollup = rollup
	healthCheckService := healthcheck.NewService(hostResolver, monitorService, healthcheck.NewPostgresStore(database))
	// Pass an empty Host set so the scheduler refreshes authorized Hosts on
	// every run; adding or revoking a Host no longer requires a panel restart.
	healthCheckService.StartScheduler(context.Background(), hosts.User{ID: "scheduler", Role: "admin"}, nil, time.Hour)
	alertService := alerts.NewService(hostResolver, alerts.NewPostgresRepository(database))
	alertService.Prometheus = prometheusClient
	alertService.FirstSeen = func(ctx context.Context, hostID string) bool {
		result, err := database.ExecContext(ctx, `INSERT INTO settings (key,value,updated_at) VALUES (?,?,?) ON CONFLICT(key) DO NOTHING`, "alerts.baseline."+hostID, "1", time.Now().UTC())
		if err != nil {
			return false
		}
		added, err := result.RowsAffected()
		return err == nil && added == 1
	}
	aiKnowledge := aiops.NewPostgresKnowledgeStore(database)
	aiService := ai.NewPostgresService(database, ai.Config{ResolveUser: func(ctx context.Context, id string) (string, error) {
		user, err := authService.User(ctx, id)
		return user.Role, err
	}, ProviderID: env("PANEL_AI_PROVIDER_ID", "default"), ProviderName: env("PANEL_AI_PROVIDER_NAME", "AI Provider"), BaseURL: env("PANEL_AI_BASE_URL", ""), Model: env("PANEL_AI_MODEL", ""), APIKey: env("PANEL_AI_API_KEY", ""), Reasoning: env("PANEL_AI_REASONING", "false") == "true", Metric: func(name string, value float64, labels map[string]string, add bool) error {
		if add {
			return metricsRegistry.Add(name, value, labels)
		}
		return metricsRegistry.Set(name, value, labels)
	}, Trace: func(ctx context.Context, event ai.TraceEvent) {
		// Timing markers intentionally contain no prompt, provider key, host
		// output, or tool payload. The request ID is emitted by the V8 gateway
		// and SSE stream so slow phases can be correlated without leaking data.
		// Routine stages of a quick request stay out of the log (O-01); the
		// whole trace is still in the AI trace view.
		if !aiTraceWorthLogging(event) {
			return
		}
		if event.Detail != "" {
			log.Printf("ai trace request_id=%s stage=%s elapsed_ms=%d detail=%q", event.RequestID, event.Stage, event.ElapsedMS, event.Detail)
			return
		}
		log.Printf("ai trace request_id=%s stage=%s elapsed_ms=%d", event.RequestID, event.Stage, event.ElapsedMS)
	}, Context: func(ctx context.Context, userID, role, hostID, contextType string) (string, error) {
		user := hosts.User{ID: userID, Role: role}
		pageGuidance := aiModuleGuidance(contextType)
		if strings.TrimSpace(hostID) == "" {
			visible, visibleErr := hostResolver.AccessibleHosts(user)
			if visibleErr != nil {
				return "pageContext=" + contextType + "\n" + pageGuidance + "\nvisibleHosts=unavailable", nil
			}
			// Global mode deliberately stays bounded and read-only. It provides
			// estate-level evidence without silently selecting a host or probing
			// every remote machine on each prompt.
			var b strings.Builder
			fmt.Fprintf(&b, "pageContext=%s\n%s\nvisibleHosts=%d\n", contextType, pageGuidance, len(visible))
			for index, item := range visible {
				if index >= 32 {
					fmt.Fprintf(&b, "visibleHostsTruncated=true total=%d\n", len(visible))
					break
				}
				fmt.Fprintf(&b, "hostSummary: id=%s name=%s os=%s connectionMode=%s enabled=%v\n", safeContextField(item.ID, 128), safeContextField(item.Name, 160), safeContextField(item.OS, 80), safeContextField(item.ConnectionMode, 32), item.Enabled)
			}
			if tasks, _, taskErr := taskCenterService.List(ctx, userID, role, taskcenter.Filter{Limit: 50}); taskErr == nil {
				counts := map[taskcenter.Status]int{}
				for _, task := range tasks {
					counts[task.Status]++
				}
				fmt.Fprintf(&b, "tasks: total=%d queued=%d running=%d failed=%d\n", len(tasks), counts[taskcenter.Queued], counts[taskcenter.Running], counts[taskcenter.Failed])
			}
			if alertService != nil {
				if firing, _, alertErr := alertService.List(ctx, user, alerts.Filter{State: "firing", Limit: 50}); alertErr == nil {
					fmt.Fprintf(&b, "alerts: firing=%d\n", len(firing))
				}
			}
			b.WriteString("Global context is host-neutral. Do not infer or choose a target host for mutations; ask the user to select and confirm an authorized host first.\n")
			return b.String(), nil
		}
		host, err := hostResolver.AuthorizeHost(user, hostID)
		if err != nil {
			return "", hosts.ErrDenied
		}
		var b strings.Builder
		fmt.Fprintf(&b, "host=%s address=%s os=%s environment=%s connectionMode=%s\n", host.Name, host.Address, host.OS, host.Environment, host.ConnectionMode)
		if ai.ProjectHostContext(ctx) {
			fmt.Fprintf(&b, "pageContext=%s\n%s\n", contextType, pageGuidance)
			return b.String(), nil
		}
		budgetCtx, cancelBudget := context.WithTimeout(ctx, 1200*time.Millisecond)
		defer cancelBudget()
		b.WriteString(aiHostTelemetry(budgetCtx, host, agents.ByHost))
		if alertService != nil {
			if firing, _, listErr := alertService.List(budgetCtx, user, alerts.Filter{HostID: host.ID, State: "firing", Limit: 5}); listErr == nil {
				fmt.Fprintf(&b, "alerts: firing=%d\n", len(firing))
				for _, item := range firing {
					fmt.Fprintf(&b, "alert: severity=%s metric=%s rule=%s current=%.1f threshold=%.1f\n", item.Severity, item.Metric, item.RuleName, item.CurrentValue, item.Threshold)
				}
			}
		}
		fmt.Fprintf(&b, "pageContext=%s\n%s\n", contextType, pageGuidance)
		b.WriteString("Use host_diagnose once for overall health, host_metrics for metrics, host_query for service status, websites, cron, firewall, processes, ports and network, host_service_logs for logs, host_service_action only for requested changes. Prefer dedicated tools over host_exec. Use find_tools only for missing tools.\n")
		return b.String(), nil
	}})
	aiMemory := ai.NewPostgresMemoryStore(database)
	aiService.SetMemoryStore(aiMemory)
	hostExecutor := &hostexec.Executor{Hosts: hostResolver, Direct: directResolver, SSH: connectionPool, HostKey: hostKeyCallback, Sessions: agentSessions, Tunnel: agentTunnel, Files: agentArtifactFiles}
	// Security Center: drives Lynis, ClamAV and fail2ban on hosts through the
	// same execution channel, as a system identity.
	var securityService *security.Service
	if securityStore, err := security.NewStore(context.Background(), database); err == nil {
		securityService = security.NewService(securityStore, nil)
		securityUser := hosts.User{ID: "security-engine", Role: "admin"}
		securityService.Runner = func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error) {
			result, err := hostExecutor.RunRoot(ctx, securityUser, hostID, script, timeout)
			if errors.Is(err, agentsession.ErrOffline) || errors.Is(err, agenttunnel.ErrOffline) || errors.Is(err, hostexec.ErrUnavailable) || errors.Is(err, net.ErrClosed) {
				err = fmt.Errorf("%w: %w", security.ErrHostUnavailable, err)
			} else if result.TimedOut || errors.Is(err, context.DeadlineExceeded) {
				err = security.ErrCheckTimeout
			}
			return result.Output, result.ExitCode, err
		}
		securityService.Hosts = func(context.Context) []security.HostRef {
			list, err := hostResolver.AccessibleHosts(securityUser)
			if err != nil {
				return nil
			}
			refs := make([]security.HostRef, 0, len(list))
			for _, host := range list {
				refs = append(refs, security.HostRef{ID: host.ID, Name: host.Name, OS: host.OS, Group: host.Environment, Mode: strings.ToLower(host.ConnectionMode), Enabled: host.Enabled})
			}
			return refs
		}
		securityService.Tasks = taskCenterService
		securityService.Agent = func(ctx context.Context, hostID string) (security.AgentInfo, error) {
			record, err := agents.ByHost(ctx, hostID)
			if err != nil {
				return security.AgentInfo{}, err
			}
			skew, _ := web.AgentClockSkew(hostID)
			return security.AgentInfo{AgentID: record.AgentID, Version: record.Version, Status: record.Status, LastHeartbeat: record.LastHeartbeat, ClockSkew: skew}, nil
		}
		securityService.AgentRelease = func() security.AgentRelease {
			return security.AgentRelease{Version: runtimecontract.AgentVersion(), AgentSHA: web.LinuxAgentArtifactSHA256("server-panel-agent"), BrokerSHA: web.LinuxAgentArtifactSHA256("server-panel-docker-broker"), WindowsSHA: web.WindowsAgentArtifactSHA256(), ArmSHA: web.LinuxAgentArtifactSHA256("server-panel-agent-arm64"), ArmBrokerSHA: web.LinuxAgentArtifactSHA256("server-panel-docker-broker-arm64")}
		}
		securityService.WindowsUpgrade = func(ctx context.Context, hostID, sha string) error {
			ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
			defer cancel()
			launcher, err := hostoperations.WindowsAgentUpgradeLauncher(protocol.OperationRequest{Area: "agent", Action: "upgrade", Name: sha, Confirm: true})
			if err != nil {
				return err
			}
			// A host that has just come back online reports in before its
			// command tunnel is up again: wait for the tunnel a little.
			var result hostoperations.ExecResult
			for {
				result, err = operationService.PowerShell(ctx, hosts.User{ID: "agent-upgrade", Role: "admin"}, hostID, launcher, 60*time.Second)
				if err == nil || (!errors.Is(err, agenttunnel.ErrSession) && !strings.Contains(err.Error(), agenttunnel.ErrSession.Error())) {
					break
				}
				select {
				case <-ctx.Done():
					return err
				case <-time.After(5 * time.Second):
				}
			}
			if err != nil {
				return err
			}
			if !strings.Contains(result.Output, "__STARTED__") {
				return fmt.Errorf("the Agent did not start the upgrade: %s", strings.TrimSpace(result.Output))
			}
			return nil
		}
		securityService.WindowsRunner = func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error) {
			result, err := operationService.PowerShell(ctx, securityUser, hostID, script, timeout)
			if err == nil && result.ExitCode != 0 {
				err = fmt.Errorf("Windows check exited %d", result.ExitCode)
			}
			return result.Output, err
		}
		taskCenterService.RegisterSourceAdapter(taskcenter.SourceSecurity, security.TaskAdapter{Service: securityService})
		securityService.StartMaintenance(context.Background())
		securityService.Start(context.Background())
	} else {
		log.Printf("security center storage is unavailable: %v", err)
	}
	// Synthetic monitoring (拨测) runs from the panel and from managed hosts
	// through the same host execution channel.
	var probeService *probe.Service
	if probeStore, err := probe.NewStore(context.Background(), database); err == nil {
		probeService = probe.NewService(probeStore)
		probeUser := hosts.User{ID: "probe-engine", Role: "admin"}
		probeService.Runner = func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error) {
			// Probes only measure: summarised hourly in the log audit.
			result, err := hostExecutor.Run(cmdledger.WithRoutine(ctx, true), probeUser, hostID, script, timeout)
			return result.Output, result.ExitCode, err
		}
		// Windows hosts have no POSIX shell: they probe with the Agent's own
		// probe-run through PowerShell.
		probeService.SpecRunner = func(ctx context.Context, hostID string, spec probe.Spec, timeout time.Duration) (string, bool, error) {
			host, err := hostResolver.AuthorizeHost(probeUser, hostID)
			if err != nil || !strings.Contains(strings.ToLower(host.OS), "windows") {
				return "", false, nil
			}
			result, err := operationService.PowerShell(cmdledger.WithRoutine(ctx, true), probeUser, hostID, probe.WindowsProbeScript(spec), timeout+15*time.Second)
			return result.Output, true, err
		}
		probeService.NodeAddress = func(_ context.Context, hostID string) string {
			host, err := hostResolver.AuthorizeHost(probeUser, hostID)
			if err != nil {
				return ""
			}
			return host.Address
		}
		probeService.Hosts = func(context.Context) []probe.Node {
			list, err := hostResolver.AccessibleHosts(probeUser)
			if err != nil {
				return nil
			}
			nodes := make([]probe.Node, 0, len(list))
			for _, host := range list {
				if host.Enabled {
					nodes = append(nodes, probe.Node{ID: host.ID, Name: host.Name, Kind: "host", Online: true, Group: host.Environment})
				}
			}
			return nodes
		}
		probeService.Start(context.Background())
		operationService.SiteCreated = func(ctx context.Context, user hosts.User, hostID string, request protocol.OperationRequest) {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			check, reason, err := probeService.WatchSite(ctx, request.Domain, request.Port)
			switch {
			case err != nil:
				log.Printf("new site %s on %s: probe not added: %v", request.Domain, hostID, err)
			case check.ID != "":
				audit.RecordBestEffort(ctx, auditService, audit.Event{UserID: user.ID, Role: user.Role, Action: "probe.check.create", HostID: hostID, Target: check.Name + " " + check.Spec.Target, Outcome: "success", Message: "added for the new website"})
			default:
				log.Printf("new site %s on %s: no probe added (%s)", request.Domain, hostID, reason)
			}
		}
	} else {
		log.Printf("probe storage is unavailable: %v", err)
	}
	// Website HTTPS: Let's Encrypt issuance and renewal for panel-managed
	// nginx sites, driven over the same execution channel.
	var siteSSLService *sitessl.Service
	if sslStore, err := sitessl.NewStore(context.Background(), database); err == nil {
		siteSSLService = sitessl.NewService(sslStore)
		sslUser := hosts.User{ID: "ssl-engine", Role: "admin"}
		siteSSLService.Runner = func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error) {
			result, err := hostExecutor.RunRoot(ctx, sslUser, hostID, script, timeout)
			return result.Output, result.ExitCode, err
		}
		siteSSLService.HostName = func(hostID string) string {
			list, err := hostResolver.AccessibleHosts(sslUser)
			if err != nil {
				return ""
			}
			for _, host := range list {
				if host.ID == hostID {
					return host.Name
				}
			}
			return ""
		}
		siteSSLService.Start(context.Background())
	} else {
		log.Printf("site certificate storage is unavailable: %v", err)
	}
	// Cron run logs are read as the host's connection identity (the same
	// account whose crontab the panel manages), escalating only for /var/log.
	// Moving the panel to another server: the wizard hands every Agent over.
	migrationUser := hosts.User{ID: "panel-migration", Role: "admin"}
	panelBackups := panelbackup.Store{Dir: os.Getenv("PANEL_BACKUP_DIR")}
	panelMigration := &panelmigrate.Service{
		Store: settingsService.Store,
		Hosts: func(ctx context.Context) []panelmigrate.HostRef {
			list, err := hostResolver.AccessibleHosts(migrationUser)
			if err != nil {
				return nil
			}
			refs := make([]panelmigrate.HostRef, 0, len(list))
			for _, host := range list {
				ref := panelmigrate.HostRef{ID: host.ID, Name: host.Name, OS: host.OS, Mode: strings.ToLower(host.ConnectionMode), Enabled: host.Enabled}
				if ref.Mode == "agent" {
					if record, err := agents.ByHost(ctx, host.ID); err == nil && record.Identity.OS != "" {
						ref.OS = record.Identity.OS
					}
				}
				refs = append(refs, ref)
			}
			return refs
		},
		Linux: func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error) {
			result, err := hostExecutor.RunRoot(ctx, migrationUser, hostID, script, timeout)
			return result.Output, result.ExitCode, err
		},
		Windows: func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error) {
			result, err := operationService.PowerShell(ctx, migrationUser, hostID, script, timeout)
			return result.Output, err
		},
		RequestBackup: func() error {
			if !panelbackup.Scheduled() {
				return errors.New("the panel backup service is not installed")
			}
			return panelBackups.Request()
		},
		MachineID: func() string {
			raw, _ := os.ReadFile("/etc/machine-id")
			return strings.TrimSpace(string(raw))
		},
	}
	cronLogService := &cronlog.Service{Runner: func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error) {
		result, err := hostExecutor.Run(ctx, hosts.User{ID: "cron-logs", Role: "admin"}, hostID, script, timeout)
		return result.Output, result.ExitCode, err
	}}
	// Git deploys run as the user who started them (the app owner for
	// webhooks); the panel fills in the secret sealer and alerts.
	gitDeployService := &gitdeploy.Service{Store: settingsService.Store, Run: func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error) {
		result, err := hostExecutor.RunRoot(ctx, user, hostID, script, timeout)
		return result.Output, result.ExitCode, err
	}}
	// Remote desktop sign-in accounts: Linux over the execution channel,
	// Windows through the Agent's "desktop" operation.
	desktopUser := hosts.User{ID: "desktop-accounts", Role: "admin"}
	desktopAccountService := &desktopaccounts.Service{
		Runner: func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error) {
			result, err := hostExecutor.RunRoot(ctx, desktopUser, hostID, script, timeout)
			return result.Output, result.ExitCode, err
		},
		Windows: func(ctx context.Context, hostID string, request protocol.OperationRequest) (string, error) {
			result, err := operationService.Run(ctx, desktopUser, hostID, request)
			return result.Output, err
		},
		Platform: func(ctx context.Context, hostID string) (string, error) {
			host, err := hostResolver.AuthorizeHost(desktopUser, hostID)
			if err != nil {
				return "", err
			}
			if strings.EqualFold(host.ConnectionMode, "agent") {
				if record, err := agents.ByHost(ctx, hostID); err == nil && record.Identity.OS != "" {
					return record.Identity.OS, nil
				}
			}
			return host.OS, nil
		},
	}
	dockerStatsService := &dockerstats.Service{Runner: dockerstats.Runner(cronLogService.Runner)}
	// The real-time monitoring view samples Linux Agents on demand through the
	// Agent shell; heartbeat samples remain the fallback.
	agentMonitorCollector.Live = func(ctx context.Context, user hosts.User, hostID, command string) (string, error) {
		result, err := hostExecutor.Run(ctx, user, hostID, command, 10*time.Second)
		if err != nil {
			return "", err
		}
		if result.ExitCode != 0 {
			return "", fmt.Errorf("live sample exited with %d", result.ExitCode)
		}
		return result.Output, nil
	}
	aiTools := &aitools.Deps{Hosts: hostResolver, Monitor: monitorService, Exec: hostExecutor, Operations: operationService, Alerts: alertService, Tasks: taskCenterService, Audit: auditService, Docker: dockerController, Agents: agents, Memory: aiMemory, Market: marketService, Prometheus: func(ctx context.Context) string {
		if prometheusManager == nil {
			return "not_configured"
		}
		status := prometheusManager.Status(ctx)
		return fmt.Sprintf("mode=%s state=%s ready=%v", status.Mode, status.State, status.Ready)
	}}
	aiTools.Security, aiTools.Probe, aiTools.Knowledge = securityService, probeService, aiKnowledge
	aiTools.HostAccess = aiService.HostAIAccess
	aiTools.AI = aiService
	if err := ai.EnsureExtensionSchema(context.Background(), database); err == nil {
		aiService.SetExtensionsReady(true)
	} else {
		log.Printf("AI extension storage is unavailable: %v", err)
	}
	// Model evaluation (plan A8) keeps its runs in the panel database; without
	// its table it stays off and the panel starts as usual.
	aiEvals := &aieval.Runner{AI: aiService, DB: database, OpenSandbox: postgres.NewTempSchemaSandbox(runtimeDB.Pool)}
	if err := aiEvals.EnsureSchema(context.Background()); err != nil {
		log.Printf("AI model evaluation is unavailable: %v", err)
	}
	// External MCP servers add their tools to the assistant; the panel's own
	// MCP endpoint never re-exports them.
	mcpClient := &mcpserver.Client{AI: aiService, Seal: credentialResolver.EncryptSecret, Open: credentialResolver.DecryptSecret}
	panelTools := aiTools.Toolset()
	aiService.SetLocalTools(func(ctx context.Context, userID, role, hostID, contextType string) []ai.LocalTool {
		tools := panelTools(ctx, userID, role, hostID, contextType)
		if contextType == "mcp-server" || ai.PanelToolsOnly(ctx) {
			return tools
		}
		tools = append(tools, mcpClient.Tools(ctx, role)...)
		return append(tools, mcpClient.PersonalTools(ctx, userID, role)...)
	})
	// Workspaces' AGENTS.md / CLAUDE.md / PANEL.md go into the prompt (DA4).
	aiService.SetProjectFilesLoader(aiTools.LoadProjectFiles)
	aiService.SetAgentFilesLoader(aiTools.LoadAgentFiles)
	aiService.SetExtensionFilesLoader(aiTools.LoadExtensionFiles)
	aiService.SetWorktreeMaker(aiTools.MakeWorktree)
	aiService.SetWorkspaceConfigLoader(aiTools.LoadWorkspaceConfig)
	aiService.SetHookRunner(aiTools.RunHook)
	mcpServer := &mcpserver.Server{AI: aiService, Audit: auditService, Knowledge: aiKnowledge, Version: runtimecontract.AgentVersion(), User: func(ctx context.Context, id string) (string, string, error) {
		user, err := authService.User(ctx, id)
		return user.Username, user.Role, err
	}}
	aiAutomation := &aiauto.Service{AI: aiService, Knowledge: aiKnowledge}
	aiTools.Scheduled = aiAutomation
	aiAutomation.Start(context.Background())
	aiService.SetSummaryStore(ai.NewPostgresSummaryStore(database))
	scrubCtx, scrubCancel := context.WithTimeout(context.Background(), 30*time.Second)
	scrubbed, scrubErr := aiService.ScrubSensitiveContext(scrubCtx)
	scrubCancel()
	if scrubErr != nil {
		log.Printf("AI sensitive context cleanup incomplete: %v", scrubErr)
	} else if scrubbed > 0 {
		log.Printf("AI sensitive context entries scrubbed: %d", scrubbed)
	}
	aiSecretBox, aiSecretErr := ai.NewSecretBox(os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY"))
	if aiSecretErr == nil {
		aiService.SetProviderStore(ai.NewPostgresProviderStore(database, aiSecretBox))
		aiService.SetGitTokenBox(aiSecretBox)
	}
	monitorService.Alerts = alertService
	alertService.Start(context.Background(), monitorService.Collector, time.Minute)
	dashboardService := &dashboard.Service{Hosts: hostResolver, Agents: agents, Monitor: monitorService, Transfers: transferService, Desktop: remoteDesktop, Inventory: inventoryService, Docker: dockerService}
	hostConnections := hostconnection.New(connectionPool, agentSessions, agentTunnel)
	// Kubernetes: clusters are reached through the Agent on their node (or
	// directly for imported ones) with the server-panel account, acting as
	// the panel user by impersonation.
	var k8sService *k8s.Service
	if err := k8s.EnsureSchema(context.Background(), database); err != nil {
		log.Printf("kubernetes module disabled: %v", err)
	} else {
		k8sService = &k8s.Service{
			Store: k8s.Store{DB: database}, Hosts: hostResolver, Exec: hostExecutor, Audit: auditService,
			Seal: credentialResolver.EncryptSecret, Open: credentialResolver.DecryptSecret,
			DialAgent: func(ctx context.Context, hostID, target string, lan bool) (net.Conn, error) {
				return agenttunnel.DialTCP(ctx, hostConnections, hosts.User{ID: "system", Role: "admin"}, hostID, target, lan)
			},
			UserName: func(ctx context.Context, id string) string {
				if user, err := authService.User(ctx, id); err == nil {
					return user.Username
				}
				return ""
			},
			UserRole: func(ctx context.Context, id string) string {
				if user, err := authService.User(ctx, id); err == nil {
					return user.Role
				}
				return ""
			},
		}
		// Only when the account list can be read: without it the role
		// keeps allowing any user rather than locking everyone out.
		if _, err := authService.ListUsers(context.Background()); err == nil {
			k8sService.UserNames = func(ctx context.Context) []string {
				users, err := authService.ListUsers(ctx)
				if err != nil {
					return nil
				}
				names := make([]string, 0, len(users))
				for _, user := range users {
					names = append(names, user.Username)
				}
				return names
			}
		}
		go k8sService.RunHealth(context.Background(), time.Minute)
		go k8sService.RunAlerts(context.Background(), time.Minute)
		go k8sService.RunReleases(context.Background(), 30*time.Second)
		go k8sService.RunBackups(context.Background(), time.Minute)
		// Long tasks (storage migrations) that were running continue, shown
		// in the task center.
		web.MirrorK8sTasks(k8sService, taskCenterService)
		go k8sService.ResumeTasks(context.Background())
	}
	// Intranet port forwarding: Panel listeners relay to host services over
	// the Agent tunnel (Agent hosts) or SSH direct-tcpip (Direct SSH hosts).
	portMapService := &portmap.Service{
		ResolveUser: func(ctx context.Context, id string) (hosts.User, error) {
			user, err := authService.User(ctx, id)
			return hosts.User{ID: user.ID, Role: user.Role}, err
		},
		Path:     filepath.Join(dataDir, "port-mappings.json"),
		Hosts:    hostResolver,
		MinPort:  envInt("PANEL_PORTMAP_MIN_PORT", 20000),
		MaxPort:  envInt("PANEL_PORTMAP_MAX_PORT", 20999),
		BindHost: env("PANEL_PORTMAP_BIND", "0.0.0.0"),
		Dial: func(ctx context.Context, user hosts.User, host hosts.Host, target string, lan bool) (net.Conn, error) {
			if strings.EqualFold(host.ConnectionMode, "agent") {
				return agenttunnel.DialTCP(ctx, hostConnections, user, host.ID, target, lan)
			}
			return directDesktop.DialAddress(ctx, user, host.ID, target)
		},
		DialUDP: func(ctx context.Context, user hosts.User, host hosts.Host, target string, lan bool) (net.Conn, error) {
			return agenttunnel.DialUDP(ctx, hostConnections, user, host.ID, target, lan)
		},
	}
	if err := portMapService.Start(); err != nil {
		log.Printf("port forwarding rules could not be loaded: %v", err)
	}
	aiTools.PortMap = portMapService
	// Workspace dev previews reach the host's loopback the same way (AG6).
	aiTools.PreviewDial = func(ctx context.Context, user hosts.User, hostID, target string) (net.Conn, error) {
		host, err := hostResolver.AuthorizeHost(user, hostID)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(host.ConnectionMode, "agent") {
			return agenttunnel.DialTCP(ctx, hostConnections, user, host.ID, target, false)
		}
		return directDesktop.DialAddress(ctx, user, host.ID, target)
	}
	// Browser RDP: guacd renders the session and only ever reaches a
	// one-shot loopback port bridged to the host over the Agent or SSH.
	recordings := &termrec.Store{Dir: filepath.Join(dataDir, "recordings")}
	browserRDP := &agenttunnel.RDPBridge{
		Guacd: env("PANEL_GUACD_ADDR", "127.0.0.1:4822"),
		Dial: func(ctx context.Context, user hosts.User, session remote.Session) (net.Conn, error) {
			if session.Transport == "direct" {
				return directDesktop.DialAddress(ctx, user, session.HostID, session.Target)
			}
			return agenttunnel.DialRDP(ctx, hostConnections, user, session.HostID, session.Target, session.TargetSpec.Mode == remote.TargetLAN)
		},
		TakeCredential: remoteDesktop.TakeCredential,
		Activate:       remoteDesktop.Activate,
		Recordings:     recordings,
		HostName: func(hostID string) string {
			host, err := hostResolver.AuthorizeHost(hosts.User{ID: "system", Role: "admin"}, hostID)
			if err != nil {
				return ""
			}
			return host.Name
		},
	}
	hostConnections.ConfigureHostAccess(hostResolver, directResolver)
	terminalHandler := &terminal.Handler{Auth: authService, Service: &terminal.Service{HostConnections: hostConnections, Direct: directResolver, SSH: hostConnections, HostKey: hostKeyCallback}, Connections: terminal.NewConnectionCounter(), Audit: auditService}
	directFileRoots := parseDirectFileRoots(os.Getenv("PANEL_V4_DIRECT_ALLOWED_ROOTS"))
	directFileHandler := &directfile.Handler{Auth: authService, HostConnections: hostConnections, Direct: directResolver, SSH: hostConnections, HostKey: hostKeyCallback, Roots: directFileRoots, Audit: auditService, Levels: hostResolver}
	databaseBackups := databaseservice.NewPostgresBackupStore(database)
	databaseService.SetBackupStore(databaseBackups)
	// Runbooks: approved, structured steps run as a task, rolled back on a
	// failure. They run as root: an administrator reviewed every command,
	// and fixes (restarting a service, freeing disk) need it.
	runbookRunner := &runbook.Runner{Tasks: taskCenterService, Exec: hostExecutor.RunRoot, Hosts: hostResolver, Record: func(ctx context.Context, user hosts.User, hostID, command string, result hostexec.Result, err error) {
		outcome := "success"
		if err != nil || result.ExitCode != 0 {
			outcome = "failed"
		}
		audit.RecordBestEffort(ctx, auditService, audit.Event{UserID: user.ID, Role: user.Role, Action: "runbook.exec", HostID: hostID, Target: command, Outcome: outcome, Message: hostexec.Describe(result)})
	}}
	runbookRunner.Register()
	services := web.Services{Database: database, Auth: authService, Credentials: credentialResolver, SSH: sshClient, HostKey: hostKeyCallback, TrustedHostKeys: trustedHostKeys, DirectFileRoots: directFileRoots, DirectDesktopDial: directDesktop.Dial, Hosts: hostResolver, HostManager: hostManager, Dashboard: dashboardService, Operations: operationService, Audit: auditService, Alerts: alertService, Settings: settingsService, AI: aiService, AIKnowledge: aiKnowledge, TaskCenter: taskCenterService, Notifications: notificationService, LogCenter: logCenterService, HealthChecks: healthCheckService, Backups: backupService, License: licenseService, Inventory: inventoryService, Docker: dockerService, DockerController: dockerController, DockerComposeRoots: dockerComposeRoots, DatabaseService: databaseService, DatabaseBackups: databaseBackups, HostMeta: hostMetaService, HostPlans: hostPlans, Plugins: pluginService, StaticDir: staticDir, StaticFS: embeddedStaticFS, ProxyPolicy: proxyPolicy, Monitor: monitorService, Metrics: metricsRegistry, Prometheus: prometheusManager, Terminal: terminalHandler, DirectFiles: directFileHandler, DirectFileAccess: directFileHandler, Agents: agents, AgentTunnel: agentTunnel, AgentSessions: agentSessions, HostConnections: hostConnections, Transfers: transferService, TransferCoordinator: transferCoordinator, RemoteDesktop: remoteDesktop, BrowserRDP: browserRDP, Software: softwareService, Market: marketService, K8s: k8sService, PortMap: portMapService, Security: securityService, Probe: probeService, SiteSSL: siteSSLService, CronLogs: cronLogService, GitDeploy: gitDeployService, DockerStats: dockerStatsService, TopHistory: topHistory, Rollup: rollup, DesktopAccounts: desktopAccountService, AIAutomation: aiAutomation, AIWorkspaceFiles: aiTools, AIPreviews: aiTools, Runbooks: runbookRunner, HostExec: hostExecutor, PanelLog: panelLog, TermRec: recordings, ClientDiagnostics: &clientdiag.Store{Dir: filepath.Join(dataDir, "client-diagnostics")}, PanelMigration: panelMigration, MCPClient: mcpClient, AIEvals: aiEvals, MCPServer: mcpServer, RelayRegisterURL: relayRegisterURL, RelayPanelCredential: strings.TrimSpace(os.Getenv("PANEL_V8_RELAY_CREDENTIAL")), RelayTrustedCAPEM: relayTrustedCAPEM, V8Only: true}
	address := env("PANEL_V4_BIND", "127.0.0.1:8084")
	// HTTPS: the panel serves TLS itself on PANEL_HTTPS_PORT (8443) unless
	// PANEL_HTTPS=off (TLS terminated by an upstream proxy).
	var panelTLS *paneltls.Manager
	httpsPort, _ := strconv.Atoi(env("PANEL_HTTPS_PORT", "8443"))
	if os.Getenv("PANEL_HTTPS") != "off" && httpsPort > 0 && httpsPort < 65536 {
		manager, err := paneltls.New(filepath.Join(dataDir, "tls"), httpsPort)
		if err != nil {
			log.Printf("panel HTTPS is unavailable: %v", err)
		} else {
			panelTLS = manager
		}
	}
	services.PanelTLS, services.AgentTransports = panelTLS, &paneltls.Transports{}
	// The post-upgrade gate (see deploy/upgrade.sh) checks real hosts through
	// this release before the upgrade is committed.
	smokeRunner := &smoke.Runner{DB: database, Operations: operationService, Dir: dataDir, Version: runtimecontract.AgentVersion(), Started: time.Now(), Exclude: strings.Split(os.Getenv("PANEL_UPGRADE_SMOKE_EXCLUDE"), ",")}
	if err := smokeRunner.Init(); err != nil {
		log.Printf("post-upgrade check is unavailable: %v", err)
	} else {
		services.Smoke = smokeRunner
	}
	panelHandler := web.NewServer(services)
	aiTools.Backups = panelHandler.BackupCenter()
	aiTools.PanelAPI = panelHandler.CallAPIAs
	aiTools.Duty = panelHandler.DutySummary
	aiTools.StoredChanges = panelHandler.StoredChanges
	aiTools.K8s = k8sService
	aiTools.Trials = panelHandler.Trials()
	schedulerContext, schedulerCancel := context.WithCancel(context.Background())
	defer schedulerCancel()
	panelHandler.StartNotificationDelivery(schedulerContext)
	monitorService.StartSampler(schedulerContext, hosts.User{ID: "monitoring-sampler", Role: "admin"}, 15*time.Second)
	topHistory.StartContainers(schedulerContext, func() ([]string, error) {
		visible, err := hostResolver.AccessibleHosts(hosts.User{ID: "monitoring-sampler", Role: "admin"})
		ids := make([]string, 0, len(visible))
		for _, host := range visible {
			if host.Enabled && !strings.Contains(strings.ToLower(host.OS), "windows") {
				ids = append(ids, host.ID)
			}
		}
		return ids, err
	}, func(ctx context.Context, hostID string) ([]monitoring.TopEntry, error) {
		stats, err := dockerStatsService.Sample(ctx, hostID)
		entries := make([]monitoring.TopEntry, 0, len(stats))
		for _, stat := range stats {
			entries = append(entries, monitoring.TopEntry{Name: stat.Name, Ident: stat.ID, CPU: stat.CPUPercent, Memory: stat.MemPercent})
		}
		return entries, err
	})
	// The panel's own server is always a managed, monitored host (see
	// internal/panelhost); only on Linux, where the local Agent installer runs.
	if runtime.GOOS == "linux" && os.Getenv("PANEL_LOCAL_AGENT") != "off" {
		if _, port, err := net.SplitHostPort(address); err == nil {
			panelhost.Start(schedulerContext, hostManager, agents, dataDir, "http://127.0.0.1:"+port)
		}
	}
	defer monitorService.StopSampler()
	defer connectionPool.Close()
	// Durable tasks survive an HTTP disconnect but must stop with the owning
	// panel process. Binding this lifecycle context prevents shutdown from
	// leaving remote workers running after the listener has closed.
	taskCenterService.SetLifecycleContext(schedulerContext)
	defer taskCenterService.Shutdown()
	startAuditRetentionWorker(schedulerContext, settingsService, auditService)
	startRetentionWorker(schedulerContext, retentionWorker{database: database, settings: settingsService, tasks: taskCenterService, logs: logCenterService, artifacts: artifactCache})
	startSweepWorker(schedulerContext, remoteDesktop, agentSessions, hostConnections.Leases)
	hostConnections.SetDisconnectHandler(transferCoordinator.InterruptAgent)
	panelHandler.StartAgentLivenessMonitor(schedulerContext, 5*time.Second)
	var plainHandler http.Handler = panelHandler
	var httpsServer *http.Server
	if panelTLS != nil {
		plainHandler = panelTLS.Gate(panelHandler, proxyPolicy.ClientAddress, proxyPolicy.IsHTTPS)
		httpsServer = &http.Server{Addr: ":" + strconv.Itoa(httpsPort), Handler: panelTLS.Strict(panelHandler), TLSConfig: panelTLS.TLSConfig(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 0, IdleTimeout: 60 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
		go func() {
			log.Printf("V8 panel HTTPS listening on :%d (certificate %s)", httpsPort, panelTLS.Info().Fingerprint)
			if err := httpsServer.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("panel HTTPS listener stopped: %v", err)
			}
		}()
	}
	server := &http.Server{Addr: address, Handler: plainHandler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 0, IdleTimeout: 60 * time.Second}
	log.Printf("V8 panel HTTP listening on %s", address)
	errCh := make(chan error, 1)
	go func() { errCh <- server.ListenAndServe() }()
	watchdog.Serving(address)
	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, os.Interrupt)
	if sigterm := signalForTerminate(); sigterm != nil {
		signal.Notify(signalCh, sigterm)
	}
	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	case sig := <-signalCh:
		log.Printf("V8 panel shutting down on %s", sig)
		schedulerCancel()
		panelHandler.ShutdownRuntimeEvents()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.Printf("V8 panel graceful shutdown failed: %v", err)
		}
		if httpsServer != nil {
			_ = httpsServer.Shutdown(ctx)
		}
	}
}

// startAuditRetentionWorker applies the explicitly configured audit history
// policy on a bounded cadence. The default is zero (disabled), so existing
// installations never lose history until an administrator opts in through
// Settings. A cancelled scheduler context stops the worker during shutdown.
func startAuditRetentionWorker(ctx context.Context, settingsService *settings.Service, auditService *audit.Service) {
	if ctx == nil || settingsService == nil || auditService == nil {
		return
	}
	go func() {
		run := func() {
			value, err := settingsService.Panel(ctx)
			if err != nil || value.AuditHistoryRetentionDays <= 0 {
				return
			}
			report, pruneErr := auditService.Prune(ctx, time.Duration(value.AuditHistoryRetentionDays)*24*time.Hour, 500, false)
			if pruneErr != nil {
				log.Printf("audit retention prune failed: %v", pruneErr)
				return
			}
			if report.Deleted > 0 {
				log.Printf("audit retention pruned deleted=%d candidates=%d", report.Deleted, report.Candidates)
			}
		}
		run()
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}

// signalForTerminate is isolated for Windows builds, where syscall.SIGTERM
// is not available. Linux production builds register SIGTERM; local Windows
// development still gets Ctrl-C through os.Interrupt.
func signalForTerminate() os.Signal { return syscall.SIGTERM }

// The caller has already authorized host. Only consult an existing heartbeat
// here. A direct host should get its first SSH command from an explicit tool.
func aiHostTelemetry(ctx context.Context, host hosts.Host, lookup func(context.Context, string) (agent.Record, error)) string {
	if host.ConnectionMode != "agent" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	record, err := lookup(ctx, host.ID)
	if err != nil || record.HostID != host.ID {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "agent: status=%s version=%s\n", safeContextField(record.Status, 32), safeContextField(record.Version, 64))
	sample, err := monitoring.AgentReport(record)
	if err != nil || sample.StaleAgentReport(time.Now()) {
		b.WriteString("current: unavailable (do not treat the last heartbeat as current metrics)\n")
		return b.String()
	}
	fmt.Fprintf(&b, "current: capturedAt=%s cpu=%.1f%% memory=%.1f%% load1=%.2f processes=%d tcpConnections=%d\n", sample.CapturedAt.UTC().Format(time.RFC3339), sample.CPU.Usage, sample.Memory.Usage, sample.Load.One, sample.ProcessCount, sample.TCPConnections)
	for _, disk := range monitoring.HostDisks(sample.Disk) {
		fmt.Fprintf(&b, "disk: mount=%s usage=%.1f%%\n", safeContextField(disk.Mount, 160), disk.Usage)
	}
	return b.String()
}

func aiModuleGuidance(contextType string) string {
	guidance := map[string]string{
		"dashboard":   "Focus on estate health, risk signals, and the safest next read-only checks.",
		"hosts":       "Focus on host identity, connectivity mode, authorization, and readiness.",
		"monitor":     "Focus on CPU, memory, disk, network, load, and trend evidence before suggesting remediation.",
		"terminal":    "Focus on terminal connectivity and explain commands without executing or mutating anything.",
		"files":       "Focus on file path safety, permissions, and transfer state; never invent paths or claim a write occurred.",
		"transfers":   "Focus on transfer lifecycle, progress, failures, and retry-safe next steps.",
		"services":    "Focus on service state, logs, and whether restart/reload requires explicit confirmation.",
		"processes":   "Focus on process health, resource pressure, and evidence needed before a stop action.",
		"ports":       "Focus on listening ports, exposure, and least-privilege checks.",
		"software":    "Focus on package availability, installed state, version drift, and install/uninstall task status.",
		"cron":        "Focus on schedule validity, command safety, and recent task outcomes.",
		"network":     "Focus on interface health, routes, DNS, and connection errors.",
		"docker":      "Focus on daemon health, containers, images, networks, and compose readiness.",
		"compose":     "Focus on compose project validation, service health, and deployment task state.",
		"websites":    "Focus on site availability, proxy/root configuration, and health-check evidence.",
		"database":    "Focus on engine availability, databases, users, permissions, and backup readiness.",
		"backups":     "Focus on artifact verification, retention, restore preflight, and rollback safety.",
		"deployments": "Focus on deployment plan, task checkpoints, health checks, and rollback readiness.",
		"apps":        "Focus on application template requirements, instance health, configuration, and lifecycle tasks.",
		"plugins":     "Focus on plugin contract, permissions, enabled state, and connector health.",
		"ai":          "Focus on provider connectivity, model capability, context scope, and the safety tier of structured V8 tools.",
		"diagnostic":  "Focus on evidence-backed diagnosis and a small, ordered set of safe checks.",
		"mcp":         "Focus on authorized V8 tools, safety tiers, structured inputs, and auditability.",
		"tasks":       "Focus on durable task state, checkpoints, logs, cancellation, and retry semantics.",
		"audit":       "Focus on actor, target, outcome, and correlation when explaining an event.",
		"users":       "Focus on role, host grants, session scope, and least privilege.",
		"settings":    "Focus on effective configuration, validation boundaries, and whether a change needs admin approval.",
	}
	if value := guidance[strings.ToLower(strings.TrimSpace(contextType))]; value != "" {
		return "moduleGuidance=" + value
	}
	return "moduleGuidance=Identify the current module from the supplied context, cite observed evidence, and provide the next safe read-only action."
}

func safeContextField(value string, limit int) string {
	value = strings.TrimSpace(value)
	value = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\x00' {
			return -1
		}
		return r
	}, value)
	if limit <= 0 {
		limit = 128
	}
	if len(value) > limit {
		value = value[:limit]
	}
	return value
}

func transferTaskStatus(status transfer.Status) taskcenter.Status {
	switch status {
	case transfer.Running:
		return taskcenter.Running
	case transfer.Paused:
		return taskcenter.Paused
	case transfer.Success:
		return taskcenter.Success
	case transfer.Cancelled:
		return taskcenter.Cancelled
	case transfer.Failed, transfer.Interrupted:
		return taskcenter.Failed
	default:
		return taskcenter.Queued
	}
}

func softwareTaskStatus(status software.Status) taskcenter.Status {
	switch status {
	case software.Running:
		return taskcenter.Running
	case software.Success:
		return taskcenter.Success
	case software.Cancelled:
		return taskcenter.Cancelled
	case software.Failed:
		return taskcenter.Failed
	default:
		return taskcenter.Queued
	}
}

func mirrorTaskUpdate(ctx context.Context, center *taskcenter.Service, userID, id string, source taskcenter.Source, status taskcenter.Status, progress int, message, errorMessage string) error {
	if center == nil {
		return nil
	}
	current, err := center.Get(ctx, userID, "admin", id)
	if err != nil {
		// A task may have been created before the mirror callback was attached;
		// create it lazily so recovery remains lossless after upgrades.
		if _, createErr := center.Create(ctx, taskcenter.Task{ID: id, UserID: userID, Source: source, SourceID: id, Name: string(source) + " " + id}); createErr != nil {
			return createErr
		}
		current, err = center.Get(ctx, userID, "admin", id)
	}
	if err != nil {
		return err
	}
	if current.Status == taskcenter.Queued && status == taskcenter.Success {
		if _, updateErr := center.UpdateFields(ctx, userID, "admin", id, taskcenter.Running, progress, "开始执行", ""); updateErr != nil {
			return updateErr
		}
	}
	_, err = center.UpdateFields(ctx, userID, "admin", id, status, progress, message, errorMessage)
	return err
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

func parseDockerComposeRoots(raw string) []string {
	roots := []string{}
	for _, value := range strings.FieldsFunc(raw, func(r rune) bool { return r == ';' || r == '\n' || r == '\r' }) {
		if value = strings.TrimSpace(value); value != "" {
			roots = append(roots, value)
		}
	}
	return roots
}

func splitCSV(raw string) []string {
	values := []string{}
	for _, value := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' }) {
		if value = strings.TrimSpace(value); value != "" {
			values = append(values, value)
		}
	}
	return values
}

func readRelayTrustedCA() string {
	path := strings.TrimSpace(os.Getenv("PANEL_V8_RELAY_TRUSTED_CA_FILE"))
	if path == "" {
		return ""
	}
	body, err := os.ReadFile(path)
	if err != nil {
		log.Fatalf("read PANEL_V8_RELAY_TRUSTED_CA_FILE: %v", err)
	}
	return string(body)
}

func envInt(key string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
