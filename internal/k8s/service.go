package k8s

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/google/uuid"
)

var (
	ErrDenied   = errors.New("kubernetes access denied")
	ErrInvalid  = errors.New("invalid kubernetes request")
	ErrNotReady = errors.New("the cluster is not reachable")
)

// HostAccess authorizes a panel user for a host.
type HostAccess interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

// HostExec runs a shell script as root on a host (hostexec.Executor).
type HostExec interface {
	Run(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error)
}

// AgentDialer opens a TCP stream from an Agent host to target. lan allows a
// private address on the host's network.
type AgentDialer func(ctx context.Context, hostID, target string, lan bool) (net.Conn, error)

type Service struct {
	// restartStamps holds the time of each restart under review.
	restartStamps sync.Map
	Store         Store
	Hosts         HostAccess
	Exec          HostExec
	DialAgent     AgentDialer
	// Seal and Open encrypt the server-panel token with the panel key.
	Seal, Open func(string) (string, error)
	// UserName resolves a panel user ID to its login name for the
	// impersonated identity; the ID is used when it fails.
	UserName func(ctx context.Context, id string) string
	// UserNames lists the panel's account names (the impersonator role
	// allows exactly their sp: identities).
	UserNames func(ctx context.Context) []string
	// UserRole is a user's current panel role ("" when the user is gone or
	// disabled); scheduled work re-checks it before acting for the user.
	UserRole func(ctx context.Context, id string) string
	Audit    audit.Recorder
	// Notify delivers K8s alerts to the panel's notification channels.
	Notify Notifier
	// OutsideChanges, when set, lists changes to one object ("ns/resource/
	// name") made outside the panel, from the servers' API audit log.
	OutsideChanges func(ctx context.Context, hostIDs []string, target string, since time.Time) []Change
	// EventLog, when set, stores a cluster's Warning events in the
	// operational logs under the cluster's first server host (LA6).
	EventLog func(ctx context.Context, hostID, clusterID string, lines []EventLine)
	// Alerts, when set, receives the rule alerts instead of Notify (the
	// panel's alert hub).
	Alerts AlertSink
	// OnTask is told of every saved task state (the panel task center mirrors
	// it). It must not block.
	OnTask func(Task)
	// ReleaseChanged is told of every saved release (the duty card);
	// ReleaseProbe reads the probes of a release's site hosts since a time
	// (1 up, 0 down; false when no probe watches them). Both may be nil.
	ReleaseChanged func(ctx context.Context, release Release)
	// Recovery keeps a recovery point before a delete (log-audit design LA7).
	Recovery     RecoveryHook
	ReleaseProbe func(ctx context.Context, hosts []string, since time.Time) (float64, bool)
	// RequestCert, RemoveCert and CertStates reach the website module's
	// certificates for sites published through the panel's Nginx.
	RequestCert func(ctx context.Context, user hosts.User, hostID, domain string, forceHTTPS bool) error
	RemoveCert  func(ctx context.Context, user hosts.User, hostID, domain string) error
	CertStates  func(ctx context.Context, hostID string) map[string]string
	// HTTP fetches Helm charts (nil: a direct client that refuses local
	// and metadata addresses).
	HTTP *http.Client
	// BackupRoot is the folder for local K8s backups (under the backup
	// center's storage).
	BackupRoot string
	// SealBlackbox, when set, requests an immediate blackbox seal on a
	// managed host (KC5: triggered when a K8s node becomes NotReady).
	SealBlackbox func(ctx context.Context, hostID, detail string) error
	Now          func() time.Time

	mu      sync.Mutex
	clients map[string]*Client
	hub     *Hub
	reviews sync.Map // access review cache
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Identity is the cluster identity of a panel user.
func (s *Service) Identity(ctx context.Context, user hosts.User) *Identity {
	return IdentityFor(s.username(ctx, user), user.Role)
}

// Clusters returns the clusters the user may see.
func (s *Service) Clusters(ctx context.Context, user hosts.User) ([]Cluster, error) {
	all, err := s.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []Cluster{}
	for _, cluster := range all {
		if s.allowed(ctx, user, cluster) {
			out = append(out, cluster)
		}
	}
	return out, nil
}

// allowed: administrators see every cluster; others see the clusters that
// run on hosts granted to them, and clusters where they are a member of a
// project.
func (s *Service) allowed(ctx context.Context, user hosts.User, cluster Cluster) bool {
	if user.Role == RoleAdmin {
		return true
	}
	if cluster.Mode == "agent" && cluster.HostID != "" && s.Hosts != nil {
		if _, err := s.Hosts.AuthorizeHost(user, cluster.HostID); err == nil {
			return true
		}
	}
	// A member of any project in the cluster may open it.
	return s.isMember(ctx, user, cluster)
}

// Cluster returns one cluster the user may see.
func (s *Service) Cluster(ctx context.Context, user hosts.User, id string) (Cluster, error) {
	cluster, _, err := s.Store.Get(ctx, id)
	if err != nil {
		return Cluster{}, err
	}
	if !s.allowed(ctx, user, cluster) {
		return Cluster{}, ErrDenied
	}
	return cluster, nil
}

// AddAgentInput registers the cluster running on an Agent (or Direct) host.
type AddAgentInput struct {
	Name   string
	HostID string
}

// AddAgent bootstraps the cluster on a host: the admin kubeconfig stays on
// the node and only the server-panel token comes back.
func (s *Service) AddAgent(ctx context.Context, user hosts.User, input AddAgentInput) (Cluster, error) {
	if user.Role != RoleAdmin {
		return Cluster{}, ErrDenied
	}
	host, err := s.Hosts.AuthorizeHost(user, input.HostID)
	if err != nil {
		return Cluster{}, ErrDenied
	}
	if hostexec.IsWindows(host.OS) {
		return Cluster{}, fmt.Errorf("%w: K8s 集群需要 Linux 主机 / a Linux host is required", ErrInvalid)
	}
	all, err := s.Store.List(ctx)
	if err != nil {
		return Cluster{}, err
	}
	for _, existing := range all {
		if existing.Mode == "agent" && existing.HostID == host.ID {
			return Cluster{}, fmt.Errorf("%w: 这台主机上的集群已经接入（%s） / already registered", ErrInvalid, existing.Name)
		}
	}
	credentials, err := s.bootstrapOnHost(ctx, user, host.ID)
	if err != nil {
		return Cluster{}, err
	}
	now := s.now()
	cluster := Cluster{ID: uuid.NewString(), Name: nonEmpty(input.Name, host.Name), Mode: "agent", HostID: host.ID, Server: credentials.Server, CA: string(credentials.CA), CreatedBy: user.ID, CreatedAt: now, UpdatedAt: now}
	return s.register(ctx, user, cluster, credentials.Token)
}

func (s *Service) bootstrapOnHost(ctx context.Context, user hosts.User, hostID string) (Credentials, error) {
	if s.Exec == nil {
		return Credentials{}, ErrUnavailable
	}
	script, err := AgentBootstrapScript()
	if err != nil {
		return Credentials{}, err
	}
	result, err := s.Exec.Run(ctx, user, hostID, script, 3*time.Minute)
	if err != nil {
		return Credentials{}, fmt.Errorf("无法在主机上执行初始化：%w", err)
	}
	credentials, err := ParseAgentBootstrap(result.Output)
	if err != nil {
		return Credentials{}, err
	}
	if _, err := agentTarget(credentials.Server); err != nil {
		return Credentials{}, err
	}
	return credentials, nil
}

// agentTarget is the host:port the Agent may dial for this cluster: the
// local API server only.
func agentTarget(server string) (string, error) {
	parsed, err := url.Parse(server)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return "", fmt.Errorf("%w: invalid API server address %q", ErrInvalid, server)
	}
	host, port := parsed.Hostname(), parsed.Port()
	if port == "" {
		port = "443"
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	address, err := netip.ParseAddr(host)
	if err != nil || !(address.IsLoopback() || address.IsPrivate()) {
		return "", fmt.Errorf("%w: the API server %s is not local to the node", ErrInvalid, server)
	}
	return net.JoinHostPort(host, port), nil
}

// AddDirectInput imports a cluster from a kubeconfig.
type AddDirectInput struct {
	Name        string
	Kubeconfig  string
	Context     string
	RelayHostID string
}

// AddDirect uses the imported credentials once to create the server-panel
// account and keeps only that account's token.
func (s *Service) AddDirect(ctx context.Context, user hosts.User, input AddDirectInput) (Cluster, error) {
	if user.Role != RoleAdmin {
		return Cluster{}, ErrDenied
	}
	if input.RelayHostID != "" {
		if _, err := s.Hosts.AuthorizeHost(user, input.RelayHostID); err != nil {
			return Cluster{}, ErrDenied
		}
	}
	now := s.now()
	cluster := Cluster{ID: uuid.NewString(), Name: strings.TrimSpace(input.Name), Mode: "direct", RelayHostID: input.RelayHostID, CreatedBy: user.ID, CreatedAt: now, UpdatedAt: now}
	cluster, token, err := s.bootstrapImported(ctx, cluster, input.Kubeconfig, input.Context)
	if err != nil {
		return Cluster{}, err
	}
	return s.register(ctx, user, cluster, token)
}

// bootstrapImported connects with an imported administrator kubeconfig and
// creates the server-panel account; it returns the cluster with its address
// filled in and the account's token.
func (s *Service) bootstrapImported(ctx context.Context, cluster Cluster, kubeconfig, contextName string) (Cluster, string, error) {
	config, _, err := ParseKubeconfig(kubeconfig, contextName)
	if err != nil {
		return cluster, "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	cluster.Name = nonEmpty(cluster.Name, config.Context)
	cluster.Server, cluster.CA = config.Server, string(config.CA)
	dial, err := s.dialer(cluster)
	if err != nil {
		return cluster, "", err
	}
	admin, err := NewClient(Endpoint{Server: config.Server, CA: config.CA, Token: config.Token, CertPEM: config.CertPEM, KeyPEM: config.KeyPEM, Dial: dial})
	if err != nil {
		return cluster, "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	defer admin.Close()
	bootCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := admin.Do(bootCtx, Request{Path: "/version"}, nil); err != nil {
		return cluster, "", fmt.Errorf("无法连接集群：%w", err)
	}
	credentials, err := BootstrapDirect(bootCtx, admin, config.Server, config.CA)
	if err != nil {
		return cluster, "", err
	}
	cluster.CA = string(credentials.CA)
	return cluster, credentials.Token, nil
}

// register verifies the server-panel credentials and stores the cluster.
func (s *Service) register(ctx context.Context, user hosts.User, cluster Cluster, token string) (Cluster, error) {
	client, err := s.newClient(cluster, token)
	if err != nil {
		return Cluster{}, err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var version struct {
		GitVersion string `json:"gitVersion"`
	}
	if err := client.Do(checkCtx, Request{Path: "/version"}, &version); err != nil {
		client.Close()
		return Cluster{}, fmt.Errorf("面板账号无法访问集群：%w", err)
	}
	// The account must really be able to impersonate: a broken binding
	// would otherwise only show up as "forbidden" on every page.
	if allowed, err := s.review(checkCtx, client, IdentityFor("bootstrap-check", RoleReadOnly), "list", "", "namespaces", ""); err != nil || !allowed {
		client.Close()
		return Cluster{}, fmt.Errorf("面板账号的身份代理没有生效：%v", err)
	}
	cluster.Version, cluster.Platform = version.GitVersion, platformOf(version.GitVersion)
	cluster.Status, cluster.CheckedAt = StatusOnline, s.now()
	// A (re)registration brings a freshly issued token in the bootstrap's
	// Secret; lifetimes are read again on the next health check.
	cluster.TokenSecret, cluster.TokenIssued, cluster.CredentialsCheckedAt = "", s.now(), time.Time{}
	sealed, err := s.seal(token)
	if err != nil {
		client.Close()
		return Cluster{}, err
	}
	if err := s.Store.Save(ctx, cluster, sealed); err != nil {
		client.Close()
		return Cluster{}, err
	}
	s.mu.Lock()
	if s.clients == nil {
		s.clients = map[string]*Client{}
	}
	if old := s.clients[cluster.ID]; old != nil {
		old.Close()
	}
	s.clients[cluster.ID] = client
	s.mu.Unlock()
	impersonationSynced.Delete(cluster.ID)
	s.syncImpersonation(ctx, cluster, client, true)
	s.audit(ctx, user, "k8s.cluster.register", cluster, "success", cluster.Mode+" "+cluster.Server)
	return cluster, nil
}

// Reconnect re-runs the bootstrap (a new token, repaired roles). Imported
// clusters need an administrator kubeconfig again.
func (s *Service) Reconnect(ctx context.Context, user hosts.User, id, kubeconfig, contextName string) (Cluster, error) {
	if user.Role != RoleAdmin {
		return Cluster{}, ErrDenied
	}
	cluster, _, err := s.Store.Get(ctx, id)
	if err != nil {
		return Cluster{}, err
	}
	if cluster.Mode == "agent" {
		credentials, err := s.bootstrapOnHost(ctx, user, cluster.HostID)
		if err != nil {
			return Cluster{}, err
		}
		cluster.Server, cluster.CA, cluster.UpdatedAt = credentials.Server, string(credentials.CA), s.now()
		return s.register(ctx, user, cluster, credentials.Token)
	}
	if strings.TrimSpace(kubeconfig) == "" {
		return Cluster{}, fmt.Errorf("%w: 重新接入导入的集群需要再次提供管理员 kubeconfig / an administrator kubeconfig is required", ErrInvalid)
	}
	cluster.UpdatedAt = s.now()
	cluster, token, err := s.bootstrapImported(ctx, cluster, kubeconfig, contextName)
	if err != nil {
		return Cluster{}, err
	}
	return s.register(ctx, user, cluster, token)
}

// Rename changes the display name.
func (s *Service) Rename(ctx context.Context, user hosts.User, id, name string) (Cluster, error) {
	if user.Role != RoleAdmin {
		return Cluster{}, ErrDenied
	}
	cluster, _, err := s.Store.Get(ctx, id)
	if err != nil {
		return Cluster{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 {
		return Cluster{}, ErrInvalid
	}
	cluster.Name, cluster.UpdatedAt = name, s.now()
	if err := s.Store.Save(ctx, cluster, ""); err != nil {
		return Cluster{}, err
	}
	s.audit(ctx, user, "k8s.cluster.rename", cluster, "success", name)
	return cluster, nil
}

// Remove forgets a cluster. With cleanup, the panel first deletes what it
// created in the cluster (its namespace, roles and bindings).
func (s *Service) Remove(ctx context.Context, user hosts.User, id string, cleanup bool) error {
	if user.Role != RoleAdmin {
		return ErrDenied
	}
	cluster, _, err := s.Store.Get(ctx, id)
	if err != nil {
		return err
	}
	message := "forgotten"
	// A cluster that cannot be reached (its Agent offline, the API server
	// gone, the credential rejected) has nothing the panel can clean up, so
	// it is only forgotten: removal never leaves it stuck on the list.
	var client *Client
	if cleanup {
		client = s.reachable(ctx, cluster)
		if client == nil {
			cleanup = false
			message = "forgotten; the cluster could not be reached, so the panel's objects were left in it"
		}
	}
	if cleanup {
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		as := s.Identity(ctx, user)
		var failed []string
		for _, object := range BootstrapObjects() {
			kind, _ := object["kind"].(string)
			if kind == "ServiceAccount" || kind == "Secret" || kind == "RoleBinding" {
				continue // removed with the namespace
			}
			apiVersion, _ := object["apiVersion"].(string)
			resource, _ := ResourceForKind(apiVersion, kind)
			metadata, _ := object["metadata"].(map[string]any)
			name, _ := metadata["name"].(string)
			if kind == "Namespace" || name == impersonator {
				continue // last: they are what lets the panel act
			}
			if err := client.Do(ctx, Request{Method: "DELETE", Path: resource.Path("", name), As: as}, nil); err != nil && !IsStatus(err, 404) {
				failed = append(failed, name)
			}
		}
		namespaces, _ := LookupResource("namespaces")
		if err := client.Do(ctx, Request{Method: "DELETE", Path: namespaces.Path("", SystemNamespace), As: as}, nil); err != nil && !IsStatus(err, 404) {
			failed = append(failed, SystemNamespace)
		}
		roles, _ := LookupResource("clusterrolebindings")
		_ = client.Do(ctx, Request{Method: "DELETE", Path: roles.Path("", impersonator), As: as}, nil)
		roles, _ = LookupResource("clusterroles")
		_ = client.Do(ctx, Request{Method: "DELETE", Path: roles.Path("", impersonator), As: as}, nil)
		if len(failed) > 0 {
			return fmt.Errorf("清理集群里的面板对象失败：%s。可以取消勾选「同时清理」，只从面板移除", strings.Join(failed, ", "))
		}
		message = "cleaned up and forgotten"
	}
	message += s.forgetCluster(ctx, user, cluster)
	if err := s.Store.Delete(ctx, id); err != nil {
		return err
	}
	s.drop(id)
	s.audit(ctx, user, "k8s.cluster.remove", cluster, "success", message)
	return nil
}

// reachable returns a client for the cluster when its API server answers
// within a few seconds with the stored credential, or nil.
func (s *Service) reachable(ctx context.Context, cluster Cluster) *Client {
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil
	}
	probe, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := client.Do(probe, Request{Method: "GET", Path: "/version"}, nil); err != nil {
		return nil
	}
	return client
}

// forgetCluster removes what the panel keeps for a cluster besides its
// record: sites it published on the panel's Nginx, running tasks (stopped
// without rollback, the cluster is going away), backup schedules, the
// monitoring setup, alerts and task history. Backups are kept: they can be
// restored into another cluster. It returns a note for the audit entry.
func (s *Service) forgetCluster(ctx context.Context, user hosts.User, cluster Cluster) string {
	note := ""
	if cluster.Mode == "agent" && cluster.HostID != "" && s.Exec != nil {
		// Bounded: an offline host must not hold the removal up.
		published, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if panel := s.panelNginx(published, user, cluster); panel != nil {
			for _, route := range panel.Routes {
				if err := s.UnpublishRoute(ctx, user, cluster.ID, route.Domain); err != nil {
					note += "; site " + route.Domain + " left on the panel Nginx: " + err.Error()
				}
			}
		}
	}
	tasks, _ := s.Store.tasks(ctx, cluster.ID, "running")
	for _, task := range tasks {
		if stop, ok := runningTasks.Load(task.ID); ok {
			stop.(context.CancelFunc)()
		}
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		busy := false
		for _, task := range tasks {
			if _, ok := runningTasks.Load(task.ID); ok {
				busy = true
			}
		}
		if !busy {
			break
		}
	}
	for _, statement := range []string{
		"DELETE FROM k8s_backup_schedules WHERE cluster_id=?",
		"DELETE FROM k8s_monitoring WHERE cluster_id=?",
		"DELETE FROM k8s_alerts WHERE cluster_id=?",
		"DELETE FROM k8s_tasks WHERE cluster_id=?",
		"DELETE FROM k8s_changes WHERE cluster_id=?",
	} {
		if _, err := s.Store.DB.ExecContext(ctx, statement, cluster.ID); err != nil {
			note += "; " + err.Error()
		}
	}
	forgetMembers(cluster.ID)
	rbacUpgraded.Delete(cluster.ID)
	usageCache.Delete(cluster.ID)
	nodeUsageCache.Delete(cluster.ID)
	promUsageCache.Delete(cluster.ID)
	return note
}

func (s *Service) drop(id string) {
	s.mu.Lock()
	if client := s.clients[id]; client != nil {
		client.Close()
		delete(s.clients, id)
	}
	s.mu.Unlock()
	if s.hub != nil {
		s.hub.dropCluster(id)
	}
}

// client returns the cached server-panel client for a cluster.
func (s *Service) client(ctx context.Context, cluster Cluster) (*Client, error) {
	s.mu.Lock()
	client := s.clients[cluster.ID]
	s.mu.Unlock()
	if client != nil {
		return client, nil
	}
	_, sealed, err := s.Store.Get(ctx, cluster.ID)
	if err != nil {
		return nil, err
	}
	token, err := s.open(sealed)
	if err != nil {
		return nil, fmt.Errorf("%w: the stored credential cannot be decrypted", ErrNotReady)
	}
	client, err = s.newClient(cluster, token)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.clients == nil {
		s.clients = map[string]*Client{}
	}
	if existing := s.clients[cluster.ID]; existing != nil {
		client.Close()
		client = existing
	} else {
		s.clients[cluster.ID] = client
	}
	s.mu.Unlock()
	return client, nil
}

func (s *Service) newClient(cluster Cluster, token string) (*Client, error) {
	dial, err := s.dialer(cluster)
	if err != nil {
		return nil, err
	}
	client, err := NewClient(Endpoint{Server: cluster.Server, CA: []byte(cluster.CA), Token: token, Dial: dial})
	if err != nil {
		return nil, err
	}
	client.scope = s.scopeFor(cluster)
	// A panel account created since the last sync is not in the
	// impersonator role yet: sync once and retry.
	client.impersonationDenied = func(ctx context.Context) bool { return s.syncImpersonation(ctx, cluster, client, true) }
	return client, nil
}

// dialer pins the connection to the registered API server: through the
// Agent it can reach that one address and port and nothing else.
func (s *Service) dialer(cluster Cluster) (func(context.Context, string, string) (net.Conn, error), error) {
	hostID, lan := "", false
	switch {
	case cluster.Mode == "agent":
		hostID = cluster.HostID
	case cluster.RelayHostID != "":
		hostID, lan = cluster.RelayHostID, true
	default:
		return nil, nil
	}
	if s.DialAgent == nil {
		return nil, ErrUnavailable
	}
	parsed, err := url.Parse(cluster.Server)
	if err != nil || parsed.Host == "" {
		return nil, ErrInvalid
	}
	port := parsed.Port()
	if port == "" {
		port = "443"
	}
	target := net.JoinHostPort(parsed.Hostname(), port)
	if cluster.Mode == "agent" {
		if target, err = agentTarget(cluster.Server); err != nil {
			return nil, err
		}
		lan = !strings.HasPrefix(target, "127.") && !strings.HasPrefix(target, "[::1]")
	}
	// An HA cluster answers on every server: while the first server's host
	// is away, the next one that answers carries the connection.
	hostIDs := []string{hostID}
	if cluster.Mode == "agent" && cluster.HA && !lan {
		hostIDs = serverHosts(cluster)
	}
	return func(ctx context.Context, _ string, address string) (net.Conn, error) {
		if address != target && address != net.JoinHostPort(parsed.Hostname(), port) {
			return nil, ErrPathDenied
		}
		var firstErr error
		for _, id := range hostIDs {
			conn, err := s.DialAgent(ctx, id, target, lan)
			if err == nil {
				return conn, nil
			}
			if firstErr == nil {
				firstErr = err
			}
			if ctx.Err() != nil {
				break
			}
		}
		return nil, firstErr
	}, nil
}

func (s *Service) seal(token string) (string, error) {
	if s.Seal == nil {
		return "", errors.New("credential encryption is not configured")
	}
	return s.Seal(token)
}

func (s *Service) open(sealed string) (string, error) {
	if s.Open == nil {
		return "", errors.New("credential encryption is not configured")
	}
	return s.Open(sealed)
}

func (s *Service) audit(ctx context.Context, user hosts.User, action string, cluster Cluster, outcome, message string) {
	if s.Audit == nil {
		return
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: action, HostID: cluster.HostID, Target: "k8s:" + cluster.Name, Outcome: outcome, Message: message})
}

// review asks the cluster whether an identity may do something
// (SelfSubjectAccessReview, sent as that identity).
func (s *Service) review(ctx context.Context, client *Client, as *Identity, verb, group, resource, namespace string) (bool, error) {
	// "pods/portforward" asks about the subresource.
	resource, subresource, _ := strings.Cut(resource, "/")
	body := fmt.Sprintf(`{"apiVersion":"authorization.k8s.io/v1","kind":"SelfSubjectAccessReview","spec":{"resourceAttributes":{"verb":%q,"group":%q,"resource":%q,"subresource":%q,"namespace":%q}}}`, verb, group, resource, subresource, namespace)
	var out struct {
		Status struct {
			Allowed bool `json:"allowed"`
		} `json:"status"`
	}
	if err := client.Do(ctx, Request{Method: "POST", Path: "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", Body: []byte(body), As: as}, &out); err != nil {
		return false, err
	}
	return out.Status.Allowed, nil
}

// Can reports (cached for a minute) whether a panel user may do verb on a
// resource in a namespace, as the cluster's RBAC decides.
func (s *Service) Can(ctx context.Context, user hosts.User, cluster Cluster, verb string, resource Resource, namespace string) (bool, error) {
	key := strings.Join([]string{cluster.ID, user.ID, user.Role, verb, resource.Group, resource.Name, namespace}, "\x00")
	type cached struct {
		allowed bool
		at      time.Time
	}
	if value, ok := s.reviews.Load(key); ok {
		entry := value.(cached)
		if time.Since(entry.at) < time.Minute {
			return entry.allowed, nil
		}
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return false, err
	}
	allowed, err := s.review(ctx, client, s.Identity(ctx, user), verb, resource.Group, resource.Name, namespace)
	if err != nil {
		return false, err
	}
	s.reviews.Store(key, cached{allowed, time.Now()})
	return allowed, nil
}

func platformOf(version string) string {
	switch {
	case strings.Contains(version, "k3s"):
		return "K3s"
	case strings.Contains(version, "rke2"):
		return "RKE2"
	case strings.Contains(version, "-eks-"):
		return "EKS"
	case strings.Contains(version, "-gke."):
		return "GKE"
	default:
		return "Kubernetes"
	}
}

func nonEmpty(value, fallback string) string {
	if value = strings.TrimSpace(value); value != "" {
		return value
	}
	return fallback
}
