package k8s

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/netguard"
	"github.com/google/uuid"
)

// Cluster port forwarding (design KB4): opens a bounded loopback TCP listener
// on the panel host (or desktop relay) that forwards connections through the
// cluster's Agent tunnel to a target Service ClusterIP or Pod IP. Sessions
// are user-scoped, capped per cluster, and automatically expire after their TTL.

const (
	maxPortForwardsPerCluster = 16
	defaultPortForwardMinutes = 60
	maxPortForwardMinutes     = 480
)

type PortForwardInput struct {
	Namespace  string `json:"namespace"`
	TargetKind string `json:"targetKind"` // Service | Pod
	TargetName string `json:"targetName"`
	TargetPort int    `json:"targetPort"`
	TTLMinutes int    `json:"ttlMinutes,omitempty"`
}

type PortForwardSession struct {
	ID          string    `json:"id"`
	ClusterID   string    `json:"clusterId"`
	Namespace   string    `json:"namespace"`
	TargetKind  string    `json:"targetKind"`
	TargetName  string    `json:"targetName"`
	TargetAddr  string    `json:"targetAddr"`
	TargetPort  int       `json:"targetPort"`
	LocalPort   int       `json:"localPort"`
	ListenAddr  string    `json:"listenAddr"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	ActiveConns int64     `json:"activeConns"`
}

type livePortForward struct {
	meta        PortForwardSession
	ownerID     string
	listener    net.Listener
	cancel      context.CancelFunc
	activeConns atomic.Int64
}

var (
	portForwardMu    sync.Mutex
	portForwardsByID = map[string]*livePortForward{}
)

// ListPortForwards lists active port-forward sessions for a cluster visible to user.
func (s *Service) ListPortForwards(ctx context.Context, user hosts.User, clusterID string) ([]PortForwardSession, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	portForwardMu.Lock()
	defer portForwardMu.Unlock()
	out := []PortForwardSession{}
	for _, pf := range portForwardsByID {
		if pf.meta.ClusterID != cluster.ID {
			continue
		}
		if user.Role != "admin" && pf.ownerID != user.ID {
			continue
		}
		item := pf.meta
		item.ActiveConns = pf.activeConns.Load()
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// StartPortForward opens a loopback TCP tunnel to a Service or Pod inside the cluster.
func (s *Service) StartPortForward(ctx context.Context, user hosts.User, clusterID string, input PortForwardInput) (PortForwardSession, error) {
	if user.Role != "admin" && user.Role != "member" {
		return PortForwardSession{}, ErrDenied
	}
	ns := strings.TrimSpace(input.Namespace)
	kind := strings.TrimSpace(input.TargetKind)
	name := strings.TrimSpace(input.TargetName)
	if !segment.MatchString(ns) || !segment.MatchString(name) {
		return PortForwardSession{}, fmt.Errorf("%w: invalid namespace or target name", ErrInvalid)
	}
	if kind != "Service" && kind != "Pod" {
		return PortForwardSession{}, fmt.Errorf("%w: targetKind must be Service or Pod", ErrInvalid)
	}
	if input.TargetPort < 1 || input.TargetPort > 65535 {
		return PortForwardSession{}, fmt.Errorf("%w: targetPort must be 1..65535", ErrInvalid)
	}
	ttl := input.TTLMinutes
	if ttl <= 0 {
		ttl = defaultPortForwardMinutes
	}
	if ttl > maxPortForwardMinutes {
		ttl = maxPortForwardMinutes
	}

	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return PortForwardSession{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return PortForwardSession{}, err
	}
	as := s.Identity(ctx, user)

	// Enforce namespace RBAC via SubjectAccessReview.
	resName := "services"
	if kind == "Pod" {
		resName = "pods"
	}
	if res, ok := LookupResource(resName); ok {
		if allowed, err := s.Can(ctx, user, cluster, "get", res, ns); err != nil || !allowed {
			return PortForwardSession{}, ErrDenied
		}
	}

	// Reading a Service is not enough to connect to it: ask what kubectl
	// port-forward needs.
	if allowed, err := s.review(ctx, client, as, "create", "", "pods/portforward", ns); err != nil || !allowed {
		return PortForwardSession{}, ErrDenied
	}

	// Resolve target IP inside the cluster.
	targetIP, err := resolveForwardTargetIP(ctx, client, as, ns, kind, name)
	if err != nil {
		return PortForwardSession{}, err
	}
	// The node's own and the cloud metadata addresses are never a target.
	if ip := net.ParseIP(targetIP); ip == nil || ip.IsLoopback() || netguard.Metadata(ip) {
		return PortForwardSession{}, fmt.Errorf("%w: target address %s is not allowed", ErrInvalid, targetIP)
	}
	targetAddr := net.JoinHostPort(targetIP, strconv.Itoa(input.TargetPort))

	// Determine dialer: Agent host tunnel (for agent/relayed clusters) or direct dialer.
	dialHostID := cluster.HostID
	if dialHostID == "" {
		dialHostID = cluster.RelayHostID
	}
	dialTarget := func(dialCtx context.Context) (net.Conn, error) {
		if dialHostID != "" && s.DialAgent != nil {
			return s.DialAgent(dialCtx, dialHostID, targetAddr, true)
		}
		var d net.Dialer
		d.Timeout = 10 * time.Second
		return d.DialContext(dialCtx, "tcp", targetAddr)
	}

	portForwardMu.Lock()
	activeForCluster := 0
	for _, pf := range portForwardsByID {
		if pf.meta.ClusterID == cluster.ID {
			activeForCluster++
		}
	}
	if activeForCluster >= maxPortForwardsPerCluster {
		portForwardMu.Unlock()
		return PortForwardSession{}, fmt.Errorf("%w: cluster already has %d active port forwards", ErrInvalid, maxPortForwardsPerCluster)
	}
	portForwardMu.Unlock()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return PortForwardSession{}, fmt.Errorf("listen loopback port forward: %w", err)
	}
	localAddr := listener.Addr().(*net.TCPAddr)
	now := s.now()
	expires := now.Add(time.Duration(ttl) * time.Minute)
	pfCtx, cancel := context.WithDeadline(context.Background(), expires)

	session := PortForwardSession{
		ID:         uuid.NewString(),
		ClusterID:  cluster.ID,
		Namespace:  ns,
		TargetKind: kind,
		TargetName: name,
		TargetAddr: targetAddr,
		TargetPort: input.TargetPort,
		LocalPort:  localAddr.Port,
		ListenAddr: localAddr.String(),
		CreatedBy:  s.username(ctx, user),
		CreatedAt:  now,
		ExpiresAt:  expires,
	}
	live := &livePortForward{
		meta:     session,
		ownerID:  user.ID,
		listener: listener,
		cancel:   cancel,
	}
	portForwardMu.Lock()
	portForwardsByID[session.ID] = live
	portForwardMu.Unlock()

	s.audit(ctx, user, "k8s.portforward.start", cluster, "success", fmt.Sprintf("%s %s/%s:%d -> %s", kind, ns, name, input.TargetPort, session.ListenAddr))

	go runPortForwardLoop(pfCtx, live, dialTarget)
	return session, nil
}

// StopPortForward closes an active port-forward session.
func (s *Service) StopPortForward(ctx context.Context, user hosts.User, clusterID, id string) error {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return err
	}
	portForwardMu.Lock()
	live, ok := portForwardsByID[strings.TrimSpace(id)]
	if !ok || live.meta.ClusterID != cluster.ID {
		portForwardMu.Unlock()
		return fmt.Errorf("%w: port forward not found", ErrInvalid)
	}
	if user.Role != "admin" && live.ownerID != user.ID {
		portForwardMu.Unlock()
		return ErrDenied
	}
	delete(portForwardsByID, live.meta.ID)
	portForwardMu.Unlock()

	live.cancel()
	_ = live.listener.Close()
	s.audit(ctx, user, "k8s.portforward.stop", cluster, "success", live.meta.ListenAddr)
	return nil
}

func resolveForwardTargetIP(ctx context.Context, client *Client, as *Identity, ns, kind, name string) (string, error) {
	if kind == "Pod" {
		var pod map[string]any
		if err := client.Do(ctx, Request{Path: "/api/v1/namespaces/" + url.PathEscape(ns) + "/pods/" + url.PathEscape(name), As: as}, &pod); err != nil {
			return "", err
		}
		ip := strings.TrimSpace(str(mapOf(pod["status"]), "podIP"))
		if ip == "" {
			return "", fmt.Errorf("%w: pod %s/%s has no IP yet", ErrNotReady, ns, name)
		}
		return ip, nil
	}
	var svc map[string]any
	if err := client.Do(ctx, Request{Path: "/api/v1/namespaces/" + url.PathEscape(ns) + "/services/" + url.PathEscape(name), As: as}, &svc); err != nil {
		return "", err
	}
	// A Service without a selector goes wherever its hand-written endpoints
	// say, which may be any machine the node reaches.
	if len(mapOf(mapOf(svc["spec"])["selector"])) == 0 {
		return "", fmt.Errorf("%w: service %s/%s selects no pods", ErrInvalid, ns, name)
	}
	clusterIP := strings.TrimSpace(str(mapOf(svc["spec"]), "clusterIP"))
	if clusterIP != "" && clusterIP != "None" {
		return clusterIP, nil
	}
	// Headless Service: the first ready endpoint that is a Pod here, at the
	// address the Pod itself reports.
	var ep map[string]any
	if err := client.Do(ctx, Request{Path: "/api/v1/namespaces/" + url.PathEscape(ns) + "/endpoints/" + url.PathEscape(name), As: as}, &ep); err == nil {
		for _, rawSub := range anyList(ep["subsets"]) {
			for _, rawAddr := range anyList(mapOf(rawSub)["addresses"]) {
				ref := mapOf(mapOf(rawAddr)["targetRef"])
				pod := strings.TrimSpace(str(ref, "name"))
				if str(ref, "kind") != "Pod" || !segment.MatchString(pod) {
					continue
				}
				if ip, err := resolveForwardTargetIP(ctx, client, as, ns, "Pod", pod); err == nil {
					return ip, nil
				}
			}
		}
	}
	return "", fmt.Errorf("%w: service %s/%s has no reachable clusterIP or endpoint", ErrNotReady, ns, name)
}

func runPortForwardLoop(ctx context.Context, live *livePortForward, dialTarget func(context.Context) (net.Conn, error)) {
	defer func() {
		live.cancel()
		_ = live.listener.Close()
		portForwardMu.Lock()
		if cur := portForwardsByID[live.meta.ID]; cur == live {
			delete(portForwardsByID, live.meta.ID)
		}
		portForwardMu.Unlock()
	}()
	go func() {
		<-ctx.Done()
		_ = live.listener.Close()
	}()
	for {
		downstream, err := live.listener.Accept()
		if err != nil {
			return
		}
		go func(local net.Conn) {
			live.activeConns.Add(1)
			defer func() {
				live.activeConns.Add(-1)
				_ = local.Close()
			}()
			dialCtx, dialCancel := context.WithTimeout(ctx, 10*time.Second)
			upstream, dialErr := dialTarget(dialCtx)
			dialCancel()
			if dialErr != nil {
				return
			}
			defer upstream.Close()
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(upstream, local); done <- struct{}{} }()
			go func() { _, _ = io.Copy(local, upstream); done <- struct{}{} }()
			select {
			case <-done:
			case <-ctx.Done():
			}
		}(downstream)
	}
}
