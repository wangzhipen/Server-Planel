// Package portmap implements intranet port forwarding ("内网穿透"): the Panel
// listens on a port and relays each accepted connection to a service on, or
// reachable from, a managed host — through the Agent tunnel for Agent hosts
// and through SSH direct-tcpip for Direct SSH hosts. Rules are created by
// administrators and every listener only accepts clients from its allowlist.
package portmap

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var (
	ErrNotFound     = errors.New("port mapping not found")
	ErrInvalid      = errors.New("invalid port mapping")
	ErrPortInUse    = errors.New("listen port is already used by another mapping")
	ErrPortRange    = errors.New("listen port is outside the allowed range")
	ErrTargetDenied = errors.New("target must be a loopback or private-network address")
)

// Dialer opens a stream from the managed host to target ("ip:port").
type Dialer func(ctx context.Context, user hosts.User, host hosts.Host, target string, lan bool) (net.Conn, error)

type Rule struct {
	ID         string    `json:"id"`
	HostID     string    `json:"hostId"`
	Name       string    `json:"name"`
	TargetHost string    `json:"targetHost"`
	TargetPort int       `json:"targetPort"`
	Protocol   string    `json:"protocol,omitempty"`
	ListenPort int       `json:"listenPort"`
	AllowFrom  []string  `json:"allowFrom"`
	Enabled    bool      `json:"enabled"`
	CreatedBy  string    `json:"createdBy"`
	CreatedAt  time.Time `json:"createdAt"`
}

type Status struct {
	Rule
	HostName       string     `json:"hostName"`
	ConnectionMode string     `json:"connectionMode"`
	Listening      bool       `json:"listening"`
	ListenError    string     `json:"listenError,omitempty"`
	Active         int64      `json:"active"`
	Total          int64      `json:"total"`
	Rejected       int64      `json:"rejected"`
	BytesIn        int64      `json:"bytesIn"`
	BytesOut       int64      `json:"bytesOut"`
	LastError      string     `json:"lastError,omitempty"`
	LastConnected  *time.Time `json:"lastConnectedAt,omitempty"`
	// Recovered counts the times a listener that had failed or stopped was
	// brought back on its own; RecoveredAt is the latest.
	Recovered   int64      `json:"recovered,omitempty"`
	RecoveredAt *time.Time `json:"recoveredAt,omitempty"`
}

type TestResult struct {
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latencyMs"`
	Banner    string `json:"banner,omitempty"`
	Error     string `json:"error,omitempty"`
	Transport string `json:"transport"`
}

type runtime struct {
	rule                             Rule
	allow                            []netip.Prefix
	listener                         net.Listener
	packet                           net.PacketConn
	listenErr                        string
	active, total, rejected, in, out atomic.Int64
	mu                               sync.Mutex
	lastError                        string
	lastAt                           *time.Time
	tcp                              map[net.Conn]context.CancelFunc
	// revoked rules stay stopped: their creator lost access.
	revoked     bool
	recovered   int64
	recoveredAt *time.Time
}

type Service struct {
	ResolveUser func(context.Context, string) (hosts.User, error)

	Path  string
	Hosts *hosts.AccessResolver
	Dial  Dialer
	// DialUDP opens a datagram channel through the Agent tunnel; UDP rules
	// are only accepted when it is set and only for Agent hosts.
	DialUDP        Dialer
	MinPort        int
	MaxPort        int
	BindHost       string
	idleTimeout    time.Duration
	accessInterval time.Duration
	retryInterval  time.Duration
	watchOnce      sync.Once

	mu      sync.Mutex
	rangeMu sync.RWMutex
	rules   map[string]*runtime
}

// PortRange reports the range new listeners are allocated from.
func (s *Service) PortRange() (int, int) { return s.portRange() }

// SetPortRange changes the allocation range for new mappings; existing
// listeners keep their ports.
func (s *Service) SetPortRange(low, high int) {
	s.rangeMu.Lock()
	s.MinPort, s.MaxPort = low, high
	s.rangeMu.Unlock()
}

func (s *Service) portRange() (int, int) {
	s.rangeMu.RLock()
	low, high := s.MinPort, s.MaxPort
	s.rangeMu.RUnlock()
	if low <= 0 {
		low = 20000
	}
	if high < low {
		high = low + 999
	}
	return low, high
}

// Start loads persisted rules and opens listeners for the enabled ones.
func (s *Service) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rules = map[string]*runtime{}
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var rules []Rule
	if err := json.Unmarshal(data, &rules); err != nil {
		return err
	}
	for _, rule := range rules {
		item := &runtime{rule: rule, allow: parseAllow(rule.AllowFrom)}
		s.rules[rule.ID] = item
		if rule.Enabled {
			s.listen(item)
		}
	}
	s.watchOnce.Do(func() { go s.keepListening() })
	return nil
}

// keepListening brings back enabled mappings whose port could not be opened
// (still held after a restart, say) or whose listener stopped, for as long
// as the panel runs.
func (s *Service) keepListening() {
	interval := s.retryInterval
	if interval <= 0 {
		interval = 15 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		s.relisten()
	}
}

func (s *Service) relisten() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.rules {
		item.mu.Lock()
		down := item.rule.Enabled && !item.revoked && item.listener == nil && item.packet == nil
		item.mu.Unlock()
		if !down {
			continue
		}
		s.listen(item)
		item.mu.Lock()
		if item.listener != nil || item.packet != nil {
			now := time.Now().UTC()
			item.recovered++
			item.recoveredAt = &now
		}
		item.mu.Unlock()
	}
}

func (s *Service) saveLocked() error {
	rules := make([]Rule, 0, len(s.rules))
	for _, item := range s.rules {
		rules = append(rules, item.rule)
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].CreatedAt.Before(rules[j].CreatedAt) })
	data, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

func parseAllow(values []string) []netip.Prefix {
	out := []netip.Prefix{}
	for _, value := range values {
		if prefix, err := parseCIDR(value); err == nil {
			out = append(out, prefix)
		}
	}
	return out
}

func parseCIDR(value string) (netip.Prefix, error) {
	value = strings.TrimSpace(value)
	if !strings.Contains(value, "/") {
		addr, err := netip.ParseAddr(value)
		if err != nil {
			return netip.Prefix{}, err
		}
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(value)
	return prefix.Masked(), err
}

// ClassifyTarget is the target policy for any forward through a host: the
// address to dial, and whether it is on the host's LAN.
func ClassifyTarget(value string) (string, bool, error) { return classifyTarget(value) }

// classifyTarget accepts loopback (served on the host itself) and private
// addresses (the host's LAN); everything else would turn the Panel into an
// open egress proxy.
func classifyTarget(value string) (string, bool, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "localhost") {
		return "127.0.0.1", false, nil
	}
	addr, err := netip.ParseAddr(strings.Trim(value, "[]"))
	if err != nil {
		return "", false, ErrTargetDenied
	}
	addr = addr.Unmap()
	switch {
	case addr.IsLoopback():
		return addr.String(), false, nil
	case addr.IsPrivate():
		return addr.String(), true, nil
	}
	return "", false, ErrTargetDenied
}

type Input struct {
	HostID     string   `json:"hostId"`
	Name       string   `json:"name"`
	TargetHost string   `json:"targetHost"`
	TargetPort int      `json:"targetPort"`
	Protocol   string   `json:"protocol"`
	ListenPort int      `json:"listenPort"`
	AllowFrom  []string `json:"allowFrom"`
	Enabled    *bool    `json:"enabled"`
}

func (s *Service) Create(user hosts.User, input Input) (Status, error) {
	host, err := s.Hosts.AuthorizeHost(user, strings.TrimSpace(input.HostID))
	if err != nil {
		return Status{}, err
	}
	target, _, err := classifyTarget(input.TargetHost)
	if err != nil {
		return Status{}, err
	}
	if input.TargetPort < 1 || input.TargetPort > 65535 {
		return Status{}, fmt.Errorf("%w: target port", ErrInvalid)
	}
	protocol := strings.ToLower(strings.TrimSpace(input.Protocol))
	switch protocol {
	case "", "tcp":
		protocol = "tcp"
	case "udp":
		if s.DialUDP == nil || !strings.EqualFold(host.ConnectionMode, "agent") {
			return Status{}, fmt.Errorf("%w: UDP forwarding needs an Agent host", ErrInvalid)
		}
	default:
		return Status{}, fmt.Errorf("%w: protocol must be tcp or udp", ErrInvalid)
	}
	if len(input.AllowFrom) == 0 {
		return Status{}, fmt.Errorf("%w: allowFrom needs at least one address or CIDR", ErrInvalid)
	}
	for _, value := range input.AllowFrom {
		if _, err := parseCIDR(value); err != nil {
			return Status{}, fmt.Errorf("%w: allowFrom %q", ErrInvalid, value)
		}
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = fmt.Sprintf("%s:%d", target, input.TargetPort)
	}
	if len([]rune(name)) > 64 {
		return Status{}, fmt.Errorf("%w: name too long", ErrInvalid)
	}
	low, high := s.portRange()
	s.mu.Lock()
	defer s.mu.Unlock()
	used := map[int]bool{}
	for _, item := range s.rules {
		used[item.rule.ListenPort] = true
	}
	port := input.ListenPort
	if port == 0 {
		for candidate := low; candidate <= high; candidate++ {
			if !used[candidate] && portFree(protocol, s.BindHost, candidate) {
				port = candidate
				break
			}
		}
		if port == 0 {
			return Status{}, ErrPortRange
		}
	} else if port < low || port > high {
		return Status{}, ErrPortRange
	} else if used[port] {
		return Status{}, ErrPortInUse
	}
	enabled := input.Enabled == nil || *input.Enabled
	idBytes := make([]byte, 8)
	_, _ = rand.Read(idBytes)
	rule := Rule{ID: "pm-" + hex.EncodeToString(idBytes), HostID: host.ID, Name: name, TargetHost: target, TargetPort: input.TargetPort, Protocol: protocol, ListenPort: port, AllowFrom: input.AllowFrom, Enabled: enabled, CreatedBy: user.ID, CreatedAt: time.Now().UTC()}
	item := &runtime{rule: rule, allow: parseAllow(rule.AllowFrom)}
	s.rules[rule.ID] = item
	if enabled {
		s.listen(item)
	}
	if err := s.saveLocked(); err != nil {
		s.stop(item)
		delete(s.rules, rule.ID)
		return Status{}, err
	}
	return s.status(item, host), nil
}

func portFree(protocol, bind string, port int) bool {
	address := net.JoinHostPort(bindOrAll(bind), strconv.Itoa(port))
	if protocol == "udp" {
		pc, err := net.ListenPacket("udp", address)
		if err != nil {
			return false
		}
		_ = pc.Close()
		return true
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func bindOrAll(bind string) string {
	if strings.TrimSpace(bind) == "" {
		return "0.0.0.0"
	}
	return bind
}

func (s *Service) get(user hosts.User, id string) (*runtime, hosts.Host, error) {
	s.mu.Lock()
	item := s.rules[id]
	s.mu.Unlock()
	if item == nil {
		return nil, hosts.Host{}, ErrNotFound
	}
	host, err := s.Hosts.AuthorizeHost(user, item.rule.HostID)
	if err != nil {
		return nil, hosts.Host{}, ErrNotFound
	}
	return item, host, nil
}

func (s *Service) SetEnabled(user hosts.User, id string, enabled bool) (Status, error) {
	item, host, err := s.get(user, id)
	if err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item.mu.Lock()
	item.rule.Enabled = enabled
	listening := item.listener != nil || item.packet != nil
	item.mu.Unlock()
	if enabled && !listening {
		s.listen(item)
	}
	if !enabled {
		s.stop(item)
	}
	if err := s.saveLocked(); err != nil {
		return Status{}, err
	}
	return s.status(item, host), nil
}

func (s *Service) Delete(user hosts.User, id string) error {
	item, _, err := s.get(user, id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stop(item)
	delete(s.rules, id)
	return s.saveLocked()
}

// List returns the rules on hosts the user may access.
func (s *Service) List(user hosts.User) []Status {
	s.mu.Lock()
	items := make([]*runtime, 0, len(s.rules))
	for _, item := range s.rules {
		items = append(items, item)
	}
	s.mu.Unlock()
	out := []Status{}
	for _, item := range items {
		host, err := s.Hosts.AuthorizeHost(user, item.rule.HostID)
		if err != nil {
			continue
		}
		out = append(out, s.status(item, host))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

func (s *Service) status(item *runtime, host hosts.Host) Status {
	item.mu.Lock()
	defer item.mu.Unlock()
	return Status{Rule: item.rule, HostName: host.Name, ConnectionMode: host.ConnectionMode, Listening: item.listener != nil || item.packet != nil, ListenError: item.listenErr, Active: item.active.Load(), Total: item.total.Load(), Rejected: item.rejected.Load(), BytesIn: item.in.Load(), BytesOut: item.out.Load(), LastError: item.lastError, LastConnected: item.lastAt, Recovered: item.recovered, RecoveredAt: item.recoveredAt}
}

// Test dials the target once and reads whatever greeting it sends.
func (s *Service) Test(ctx context.Context, user hosts.User, id string) (TestResult, error) {
	item, host, err := s.get(user, id)
	if err != nil {
		return TestResult{}, err
	}
	transport := "ssh"
	if strings.EqualFold(host.ConnectionMode, "agent") {
		transport = "agent"
	}
	started := time.Now()
	conn, err := s.dial(ctx, item, host)
	if err != nil {
		return TestResult{OK: false, Error: err.Error(), Transport: transport, LatencyMs: time.Since(started).Milliseconds()}, nil
	}
	defer conn.Close()
	latency := time.Since(started).Milliseconds()
	if item.udp() {
		// Datagram services rarely greet; an opened channel is the signal.
		return TestResult{OK: true, LatencyMs: latency, Transport: transport + "/udp"}, nil
	}
	_ = conn.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	buffer := make([]byte, 256)
	n, _ := conn.Read(buffer)
	return TestResult{OK: true, LatencyMs: latency, Banner: printable(buffer[:n]), Transport: transport}, nil
}

func printable(data []byte) string {
	text := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || (unicode.IsPrint(r) && r != unicode.ReplacementChar) {
			return r
		}
		return -1
	}, string(data))
	return strings.TrimSpace(text)
}

func (s *Service) dial(ctx context.Context, item *runtime, host hosts.Host) (net.Conn, error) {
	if s.Dial == nil {
		return nil, errors.New("port forwarding transport unavailable")
	}
	item.mu.Lock()
	rule := item.rule
	item.mu.Unlock()
	target, lan, err := classifyTarget(rule.TargetHost)
	if err != nil {
		return nil, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// Connections act as the administrator who created the rule; access is
	// re-checked so a disabled host or revoked grant stops forwarding.
	user, err := s.mappingUser(dialCtx, rule.CreatedBy)
	if err != nil {
		return nil, err
	}
	if _, err := s.Hosts.AuthorizeHost(user, rule.HostID); err != nil {
		return nil, err
	}
	dialer := s.Dial
	if rule.Protocol == "udp" {
		if s.DialUDP == nil {
			return nil, errors.New("UDP forwarding transport unavailable")
		}
		dialer = s.DialUDP
	}
	return dialer(dialCtx, user, host, net.JoinHostPort(target, strconv.Itoa(rule.TargetPort)), lan)
}

func (item *runtime) udp() bool {
	item.mu.Lock()
	defer item.mu.Unlock()
	return item.rule.Protocol == "udp"
}

// listen must be called with s.mu held.
func (s *Service) listen(item *runtime) {
	address := net.JoinHostPort(bindOrAll(s.BindHost), strconv.Itoa(item.rule.ListenPort))
	if item.rule.Protocol == "udp" {
		pc, err := net.ListenPacket("udp", address)
		item.mu.Lock()
		defer item.mu.Unlock()
		if err != nil {
			item.listenErr = err.Error()
			return
		}
		item.packet, item.listenErr = pc, ""
		go s.serveUDP(item, pc)
		return
	}
	ln, err := net.Listen("tcp", address)
	item.mu.Lock()
	defer item.mu.Unlock()
	if err != nil {
		item.listenErr = err.Error()
		return
	}
	item.listener, item.listenErr = ln, ""
	go s.serve(item, ln)
}

// stop must be called with s.mu held.
func (s *Service) stop(item *runtime) {
	item.mu.Lock()
	ln, pc := item.listener, item.packet
	item.listener, item.packet = nil, nil
	for client, cancel := range item.tcp {
		cancel()
		_ = client.Close()
	}
	item.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	if pc != nil {
		_ = pc.Close()
	}
}

func (s *Service) allowed(item *runtime, addr net.Addr) bool {
	var raw net.IP
	switch value := addr.(type) {
	case *net.TCPAddr:
		raw = value.IP
	case *net.UDPAddr:
		raw = value.IP
	default:
		return false
	}
	ip, ok := netip.AddrFromSlice(raw)
	if !ok {
		return false
	}
	ip = ip.Unmap()
	for _, prefix := range item.allow {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func (s *Service) serve(item *runtime, ln net.Listener) {
	for {
		client, err := ln.Accept()
		if err != nil {
			// Closed by stop: nothing to do. Failed on its own: let
			// keepListening open the port again.
			item.mu.Lock()
			if item.listener == ln {
				item.listener, item.listenErr = nil, "listener stopped: "+err.Error()
				_ = ln.Close()
			}
			item.mu.Unlock()
			return
		}
		if !s.allowed(item, client.RemoteAddr()) {
			item.rejected.Add(1)
			_ = client.Close()
			continue
		}
		item.mu.Lock()
		if item.listener != ln || len(item.tcp) >= tcpMaxFlows {
			item.mu.Unlock()
			item.rejected.Add(1)
			_ = client.Close()
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		if item.tcp == nil {
			item.tcp = map[net.Conn]context.CancelFunc{}
		}
		item.tcp[client] = cancel
		item.mu.Unlock()
		go s.relay(ctx, item, client, cancel)
	}
}

const tcpMaxFlows = 128
const tcpIdleTimeout = 5 * time.Minute

func (s *Service) relay(ctx context.Context, item *runtime, client net.Conn, cancel context.CancelFunc) {
	defer func() {
		cancel()
		item.mu.Lock()
		delete(item.tcp, client)
		item.mu.Unlock()
	}()
	defer client.Close()
	item.total.Add(1)
	item.active.Add(1)
	defer item.active.Add(-1)
	now := time.Now().UTC()
	item.mu.Lock()
	item.lastAt = &now
	hostID := item.rule.HostID
	item.mu.Unlock()
	actor, err := s.mappingUser(ctx, item.rule.CreatedBy)
	var host hosts.Host
	if err == nil {
		host, err = s.Hosts.AuthorizeHost(actor, hostID)
	}
	var upstream net.Conn
	if err == nil {
		upstream, err = s.dial(ctx, item, host)
	}
	if err != nil {
		item.mu.Lock()
		item.lastError = err.Error()
		item.mu.Unlock()
		log.Printf("portmap %s: %v", item.rule.ID, err)
		return
	}
	defer upstream.Close()
	// Cancellation closes both directions, including a dial that completed
	// concurrently with disable/delete. It is scoped to this rule's flow.
	stop := context.AfterFunc(ctx, func() { _ = upstream.Close(); _ = client.Close() })
	defer stop()
	if ctx.Err() != nil {
		return
	}
	item.mu.Lock()
	item.lastError = ""
	item.mu.Unlock()
	done := make(chan struct{}, 2)
	var lastActivity atomic.Int64
	idleTimeout := s.idleTimeout
	if idleTimeout <= 0 {
		idleTimeout = tcpIdleTimeout
	}
	touch := func() { lastActivity.Store(time.Now().UnixNano()) }
	touch()
	// Agent tunnel connections cannot extend an already pending Receive by
	// SetDeadline. Track both directions and cancel only when neither moves.
	go func() {
		timer := time.NewTimer(idleTimeout)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				remaining := idleTimeout - time.Since(time.Unix(0, lastActivity.Load()))
				if remaining <= 0 {
					cancel()
					return
				}
				timer.Reset(remaining)
			}
		}
	}()
	go s.watchMappingAccess(ctx, item, cancel)
	go func() { n, _ := io.Copy(upstream, activityReader{client, touch}); item.in.Add(n); done <- struct{}{} }()
	go func() { n, _ := io.Copy(client, activityReader{upstream, touch}); item.out.Add(n); done <- struct{}{} }()
	<-done
}

type activityReader struct {
	io.Reader
	touch func()
}

func (r activityReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.touch()
	}
	return n, err
}

const (
	udpIdleTimeout = 120 * time.Second
	udpMaxFlows    = 512
)

// udpFlow is one client address's session: datagrams from the client are
// queued until the tunnel channel is open, replies go back to that address.
type udpFlow struct {
	queue    chan []byte
	lastSeen atomic.Int64
	done     chan struct{}
}

// serveUDP demultiplexes the listening socket into per-client flows, each
// carried over its own datagram channel through the Agent.
func (s *Service) serveUDP(item *runtime, pc net.PacketConn) {
	var mu sync.Mutex
	flows := map[string]*udpFlow{}
	buffer := make([]byte, 65535)
	for {
		n, addr, err := pc.ReadFrom(buffer)
		if err != nil {
			mu.Lock()
			for _, flow := range flows {
				close(flow.done)
			}
			flows = map[string]*udpFlow{}
			mu.Unlock()
			item.mu.Lock()
			if item.packet == pc {
				item.packet, item.listenErr = nil, "listener stopped: "+err.Error()
				_ = pc.Close()
			}
			item.mu.Unlock()
			return
		}
		if !s.allowed(item, addr) {
			item.rejected.Add(1)
			continue
		}
		key := addr.String()
		mu.Lock()
		flow := flows[key]
		if flow == nil {
			if len(flows) >= udpMaxFlows {
				mu.Unlock()
				item.rejected.Add(1)
				continue
			}
			flow = &udpFlow{queue: make(chan []byte, 64), done: make(chan struct{})}
			flow.lastSeen.Store(time.Now().UnixNano())
			flows[key] = flow
			go func(key string, client net.Addr, flow *udpFlow) {
				s.relayUDP(item, pc, client, flow)
				mu.Lock()
				if flows[key] == flow {
					delete(flows, key)
				}
				mu.Unlock()
			}(key, addr, flow)
		}
		mu.Unlock()
		flow.lastSeen.Store(time.Now().UnixNano())
		packet := append([]byte(nil), buffer[:n]...)
		select {
		case flow.queue <- packet:
		default:
			// The tunnel is slower than the client; UDP may drop.
		}
	}
}

func (s *Service) relayUDP(item *runtime, pc net.PacketConn, client net.Addr, flow *udpFlow) {
	item.total.Add(1)
	item.active.Add(1)
	defer item.active.Add(-1)
	now := time.Now().UTC()
	item.mu.Lock()
	item.lastAt = &now
	hostID := item.rule.HostID
	item.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	actor, err := s.mappingUser(ctx, item.rule.CreatedBy)
	var host hosts.Host
	if err == nil {
		host, err = s.Hosts.AuthorizeHost(actor, hostID)
	}
	var upstream net.Conn
	if err == nil {
		upstream, err = s.dial(ctx, item, host)
	}
	if err != nil {
		item.mu.Lock()
		item.lastError = err.Error()
		item.mu.Unlock()
		log.Printf("portmap %s: %v", item.rule.ID, err)
		return
	}
	defer upstream.Close()
	item.mu.Lock()
	item.lastError = ""
	item.mu.Unlock()
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		reply := make([]byte, 65535)
		for {
			_ = upstream.SetReadDeadline(time.Now().Add(udpIdleTimeout / 4))
			n, err := upstream.Read(reply)
			if n > 0 {
				flow.lastSeen.Store(time.Now().UnixNano())
				if written, werr := pc.WriteTo(reply[:n], client); werr == nil {
					item.out.Add(int64(written))
				}
			}
			if err != nil {
				var timeout interface{ Timeout() bool }
				if errors.As(err, &timeout) && timeout.Timeout() && time.Since(time.Unix(0, flow.lastSeen.Load())) < udpIdleTimeout {
					continue
				}
				return
			}
		}
	}()
	access := time.NewTicker(s.recheckInterval())
	defer access.Stop()
	idle := time.NewTicker(udpIdleTimeout / 4)
	defer idle.Stop()
	for {
		select {
		case <-access.C:
			if !s.mappingAccess(item) {
				s.revokeMapping(item)
				return
			}
		case packet := <-flow.queue:
			if _, err := upstream.Write(packet); err != nil {
				return
			}
			item.in.Add(int64(len(packet)))
		case <-idle.C:
			if time.Since(time.Unix(0, flow.lastSeen.Load())) >= udpIdleTimeout {
				return
			}
		case <-readerDone:
			return
		case <-flow.done:
			return
		}
	}
}
