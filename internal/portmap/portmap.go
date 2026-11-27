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
	ErrDomainInUse  = errors.New("domain is already used by another mapping")
)

// Dialer opens a stream from the managed host to target ("ip:port").
type Dialer func(ctx context.Context, user hosts.User, host hosts.Host, target string, lan bool) (net.Conn, error)

type Rule struct {
	ID             string     `json:"id"`
	HostID         string     `json:"hostId"`
	Name           string     `json:"name"`
	Mode           string     `json:"mode,omitempty"` // "" | "port" | "domain"
	Domains        []string   `json:"domains,omitempty"`
	TargetScheme   string     `json:"targetScheme,omitempty"` // "http" | "https"
	PreserveHost   *bool      `json:"preserveHost,omitempty"`
	SkipTLSVerify  bool       `json:"skipTlsVerify,omitempty"`
	AuthMode       string     `json:"authMode,omitempty"` // "" | "none" | "basic"
	BasicUser      string     `json:"basicUser,omitempty"`
	BasicPass      string     `json:"basicPass,omitempty"`
	TargetHost     string     `json:"targetHost"`
	TargetPort     int        `json:"targetPort"`
	Protocol       string     `json:"protocol,omitempty"`
	ListenPort     int        `json:"listenPort"`
	AllowFrom      []string   `json:"allowFrom"`
	Enabled        bool       `json:"enabled"`
	ExpiresAt      *time.Time `json:"expiresAt,omitempty"`
	RateLimitKbps  int        `json:"rateLimitKbps,omitempty"`
	IdleTimeoutSec int        `json:"idleTimeoutSec,omitempty"`
	MaxFlows       int        `json:"maxFlows,omitempty"`
	CreatedBy      string     `json:"createdBy"`
	CreatedAt      time.Time  `json:"createdAt"`
}

// Event records a recent accepted/rejected/error/expired event for audit & troubleshooting.
type Event struct {
	Time     time.Time `json:"time"`
	ClientIP string    `json:"clientIp"`
	Action   string    `json:"action"` // accepted | rejected | error | expired
	Detail   string    `json:"detail,omitempty"`
}

type Status struct {
	Rule
	HasBasicAuth   bool       `json:"hasBasicAuth,omitempty"`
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
	OK           bool   `json:"ok"`
	LatencyMs    int64  `json:"latencyMs"`
	Banner       string `json:"banner,omitempty"`
	Error        string `json:"error,omitempty"`
	Transport    string `json:"transport"`
	FirewallHint string `json:"firewallHint,omitempty"`
}

const maxRecentEvents = 50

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
	events      []Event
}

func (item *runtime) recordEvent(clientIP, action, detail string) {
	item.mu.Lock()
	defer item.mu.Unlock()
	item.events = append(item.events, Event{
		Time:     time.Now().UTC(),
		ClientIP: clientIP,
		Action:   action,
		Detail:   detail,
	})
	if len(item.events) > maxRecentEvents {
		item.events = item.events[len(item.events)-maxRecentEvents:]
	}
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
	s.watchOnce.Do(func() { go s.keepListening() })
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
	now := time.Now().UTC()
	changed := false
	for _, rule := range rules {
		if rule.Enabled && rule.ExpiresAt != nil && now.After(*rule.ExpiresAt) {
			rule.Enabled = false
			changed = true
		}
		item := &runtime{rule: rule, allow: parseAllow(rule.AllowFrom)}
		s.rules[rule.ID] = item
		if rule.Enabled && rule.Mode != "domain" {
			s.listen(item)
		}
	}
	if changed {
		_ = s.saveLocked()
	}
	s.watchOnce.Do(func() { go s.keepListening() })
	return nil
}

// keepListening brings back enabled mappings whose port could not be opened
// (still held after a restart, say) or whose listener stopped, and automatically
// disables mappings whose TTL (ExpiresAt) has elapsed.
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
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	expiredAny := false
	for _, item := range s.rules {
		item.mu.Lock()
		expired := item.rule.Enabled && item.rule.ExpiresAt != nil && now.After(*item.rule.ExpiresAt)
		if expired {
			item.rule.Enabled = false
			expiredAny = true
		}
		down := item.rule.Enabled && item.rule.Mode != "domain" && !item.revoked && item.listener == nil && item.packet == nil
		item.mu.Unlock()
		if expired {
			s.stop(item)
			item.recordEvent("system", "expired", "TTL reached; mapping automatically disabled")
			continue
		}
		if !down {
			continue
		}
		s.listen(item)
		item.mu.Lock()
		if item.listener != nil || item.packet != nil {
			t := time.Now().UTC()
			item.recovered++
			item.recoveredAt = &t
		}
		item.mu.Unlock()
	}
	if expiredAny {
		_ = s.saveLocked()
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
	HostID         string   `json:"hostId"`
	Name           string   `json:"name"`
	Mode           string   `json:"mode,omitempty"` // "" | "port" | "domain"
	Domains        []string `json:"domains,omitempty"`
	TargetScheme   string   `json:"targetScheme,omitempty"`
	PreserveHost   *bool    `json:"preserveHost,omitempty"`
	SkipTLSVerify  bool     `json:"skipTlsVerify,omitempty"`
	AuthMode       string   `json:"authMode,omitempty"`
	BasicUser      string   `json:"basicUser,omitempty"`
	BasicPass      string   `json:"basicPass,omitempty"`
	TargetHost     string   `json:"targetHost"`
	TargetPort     int      `json:"targetPort"`
	Protocol       string   `json:"protocol"`
	ListenPort     int      `json:"listenPort"`
	AllowFrom      []string `json:"allowFrom"`
	Enabled        *bool    `json:"enabled"`
	TTLMinutes     int      `json:"ttlMinutes,omitempty"`
	ExpiresAt      string   `json:"expiresAt,omitempty"`
	RateLimitKbps  int      `json:"rateLimitKbps,omitempty"`
	IdleTimeoutSec int      `json:"idleTimeoutSec,omitempty"`
	MaxFlows       int      `json:"maxFlows,omitempty"`
}

type UpdateInput struct {
	Enabled        *bool     `json:"enabled,omitempty"`
	Name           *string   `json:"name,omitempty"`
	TargetHost     *string   `json:"targetHost,omitempty"`
	TargetPort     *int      `json:"targetPort,omitempty"`
	AllowFrom      *[]string `json:"allowFrom,omitempty"`
	TTLMinutes     *int      `json:"ttlMinutes,omitempty"` // 0 = clear expiry, >0 = now + N minutes
	ExpiresAt      *string   `json:"expiresAt,omitempty"`  // "" = clear expiry, RFC3339 = set
	RateLimitKbps  *int      `json:"rateLimitKbps,omitempty"`
	IdleTimeoutSec *int      `json:"idleTimeoutSec,omitempty"`
	MaxFlows       *int      `json:"maxFlows,omitempty"`
	Domains        *[]string `json:"domains,omitempty"`
	TargetScheme   *string   `json:"targetScheme,omitempty"`
	PreserveHost   *bool     `json:"preserveHost,omitempty"`
	SkipTLSVerify  *bool     `json:"skipTlsVerify,omitempty"`
	AuthMode       *string   `json:"authMode,omitempty"`
	BasicUser      *string   `json:"basicUser,omitempty"`
	BasicPass      *string   `json:"basicPass,omitempty"`
}

func parseExpiry(ttlMinutes int, expiresAt string) (*time.Time, error) {
	if ttlMinutes > 0 {
		if ttlMinutes > 60*24*90 {
			return nil, fmt.Errorf("%w: ttlMinutes max is 90 days", ErrInvalid)
		}
		t := time.Now().UTC().Add(time.Duration(ttlMinutes) * time.Minute)
		return &t, nil
	}
	raw := strings.TrimSpace(expiresAt)
	if raw == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid expiresAt", ErrInvalid)
	}
	u := parsed.UTC()
	return &u, nil
}

func validateLimits(rateKbps, idleSec, maxFlows int) error {
	if rateKbps < 0 || rateKbps > 10*1024*1024 {
		return fmt.Errorf("%w: rateLimitKbps out of range", ErrInvalid)
	}
	if idleSec < 0 || (idleSec > 0 && (idleSec < 10 || idleSec > 86400)) {
		return fmt.Errorf("%w: idleTimeoutSec must be 0 or 10..86400", ErrInvalid)
	}
	if maxFlows < 0 || maxFlows > 2048 {
		return fmt.Errorf("%w: maxFlows must be 0..2048", ErrInvalid)
	}
	return nil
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
	mode := strings.ToLower(strings.TrimSpace(input.Mode))
	if mode == "" {
		mode = "port"
	}
	if mode != "port" && mode != "domain" {
		return Status{}, fmt.Errorf("%w: mode must be port or domain", ErrInvalid)
	}
	var domains []string
	targetScheme := "http"
	authMode := "none"
	basicUser := strings.TrimSpace(input.BasicUser)
	basicPass := input.BasicPass
	if mode == "domain" {
		domains, err = normalizeDomains(input.Domains)
		if err != nil {
			return Status{}, err
		}
		ts := strings.ToLower(strings.TrimSpace(input.TargetScheme))
		if ts == "https" {
			targetScheme = "https"
		} else if ts != "" && ts != "http" {
			return Status{}, fmt.Errorf("%w: targetScheme must be http or https", ErrInvalid)
		}
		am := strings.ToLower(strings.TrimSpace(input.AuthMode))
		if am == "basic" {
			if basicUser == "" || basicPass == "" {
				return Status{}, fmt.Errorf("%w: basic auth requires username and password", ErrInvalid)
			}
			authMode = "basic"
		} else if am != "" && am != "none" {
			return Status{}, fmt.Errorf("%w: authMode must be none or basic", ErrInvalid)
		}
	}
	protocol := strings.ToLower(strings.TrimSpace(input.Protocol))
	if mode == "domain" {
		protocol = "tcp"
	} else {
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
	}
	if len(input.AllowFrom) == 0 {
		return Status{}, fmt.Errorf("%w: allowFrom needs at least one address or CIDR", ErrInvalid)
	}
	for _, value := range input.AllowFrom {
		if _, err := parseCIDR(value); err != nil {
			return Status{}, fmt.Errorf("%w: allowFrom %q", ErrInvalid, value)
		}
	}
	if err := validateLimits(input.RateLimitKbps, input.IdleTimeoutSec, input.MaxFlows); err != nil {
		return Status{}, err
	}
	expiresAt, err := parseExpiry(input.TTLMinutes, input.ExpiresAt)
	if err != nil {
		return Status{}, err
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		if mode == "domain" && len(domains) > 0 {
			name = domains[0]
		} else {
			name = fmt.Sprintf("%s:%d", target, input.TargetPort)
		}
	}
	if len([]rune(name)) > 64 {
		return Status{}, fmt.Errorf("%w: name too long", ErrInvalid)
	}
	low, high := s.portRange()
	s.mu.Lock()
	defer s.mu.Unlock()
	used := map[int]bool{}
	usedDomains := map[string]bool{}
	for _, item := range s.rules {
		if item.rule.ListenPort > 0 {
			used[item.rule.ListenPort] = true
		}
		for _, d := range item.rule.Domains {
			usedDomains[d] = true
		}
	}
	for _, d := range domains {
		if usedDomains[d] {
			return Status{}, fmt.Errorf("%w: %s", ErrDomainInUse, d)
		}
	}
	port := input.ListenPort
	if mode == "domain" {
		port = 0
	} else if port == 0 {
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
	rule := Rule{
		ID:             "pm-" + hex.EncodeToString(idBytes),
		HostID:         host.ID,
		Name:           name,
		Mode:           mode,
		Domains:        domains,
		TargetScheme:   targetScheme,
		PreserveHost:   input.PreserveHost,
		SkipTLSVerify:  input.SkipTLSVerify,
		AuthMode:       authMode,
		BasicUser:      basicUser,
		BasicPass:      basicPass,
		TargetHost:     target,
		TargetPort:     input.TargetPort,
		Protocol:       protocol,
		ListenPort:     port,
		AllowFrom:      input.AllowFrom,
		Enabled:        enabled,
		ExpiresAt:      expiresAt,
		RateLimitKbps:  input.RateLimitKbps,
		IdleTimeoutSec: input.IdleTimeoutSec,
		MaxFlows:       input.MaxFlows,
		CreatedBy:      user.ID,
		CreatedAt:      time.Now().UTC(),
	}
	if mode == "port" {
		rule.Mode = ""
		rule.TargetScheme = ""
		rule.AuthMode = ""
	}
	item := &runtime{rule: rule, allow: parseAllow(rule.AllowFrom)}
	s.rules[rule.ID] = item
	if enabled && mode != "domain" {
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
	return s.Update(user, id, UpdateInput{Enabled: &enabled})
}

// Update hot-updates an existing mapping's fields (allowFrom, name, target,
// TTL, rate/flow/idle limits, domain settings, enabled) without requiring
// delete-and-recreate.
func (s *Service) Update(user hosts.User, id string, patch UpdateInput) (Status, error) {
	item, host, err := s.get(user, id)
	if err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	item.mu.Lock()
	next := item.rule
	item.mu.Unlock()

	if patch.Name != nil {
		name := strings.TrimSpace(*patch.Name)
		if name == "" || len([]rune(name)) > 64 {
			return Status{}, fmt.Errorf("%w: name invalid", ErrInvalid)
		}
		next.Name = name
	}
	if patch.TargetHost != nil {
		target, _, err := classifyTarget(*patch.TargetHost)
		if err != nil {
			return Status{}, err
		}
		next.TargetHost = target
	}
	if patch.TargetPort != nil {
		if *patch.TargetPort < 1 || *patch.TargetPort > 65535 {
			return Status{}, fmt.Errorf("%w: target port", ErrInvalid)
		}
		next.TargetPort = *patch.TargetPort
	}
	var nextAllow []netip.Prefix
	if patch.AllowFrom != nil {
		if len(*patch.AllowFrom) == 0 {
			return Status{}, fmt.Errorf("%w: allowFrom needs at least one address or CIDR", ErrInvalid)
		}
		for _, value := range *patch.AllowFrom {
			if _, err := parseCIDR(value); err != nil {
				return Status{}, fmt.Errorf("%w: allowFrom %q", ErrInvalid, value)
			}
		}
		next.AllowFrom = append([]string(nil), (*patch.AllowFrom)...)
		nextAllow = parseAllow(next.AllowFrom)
	}
	if patch.TTLMinutes != nil {
		if *patch.TTLMinutes <= 0 {
			next.ExpiresAt = nil
		} else {
			exp, err := parseExpiry(*patch.TTLMinutes, "")
			if err != nil {
				return Status{}, err
			}
			next.ExpiresAt = exp
		}
	} else if patch.ExpiresAt != nil {
		exp, err := parseExpiry(0, *patch.ExpiresAt)
		if err != nil {
			return Status{}, err
		}
		next.ExpiresAt = exp
	}
	if patch.RateLimitKbps != nil {
		next.RateLimitKbps = *patch.RateLimitKbps
	}
	if patch.IdleTimeoutSec != nil {
		next.IdleTimeoutSec = *patch.IdleTimeoutSec
	}
	if patch.MaxFlows != nil {
		next.MaxFlows = *patch.MaxFlows
	}
	if err := validateLimits(next.RateLimitKbps, next.IdleTimeoutSec, next.MaxFlows); err != nil {
		return Status{}, err
	}
	if next.Mode == "domain" {
		if patch.Domains != nil {
			doms, err := normalizeDomains(*patch.Domains)
			if err != nil {
				return Status{}, err
			}
			for otherID, other := range s.rules {
				if otherID == id {
					continue
				}
				for _, od := range other.rule.Domains {
					for _, nd := range doms {
						if od == nd {
							return Status{}, fmt.Errorf("%w: %s", ErrDomainInUse, nd)
						}
					}
				}
			}
			next.Domains = doms
		}
		if patch.TargetScheme != nil {
			ts := strings.ToLower(strings.TrimSpace(*patch.TargetScheme))
			if ts != "http" && ts != "https" {
				return Status{}, fmt.Errorf("%w: targetScheme must be http or https", ErrInvalid)
			}
			next.TargetScheme = ts
		}
		if patch.PreserveHost != nil {
			next.PreserveHost = patch.PreserveHost
		}
		if patch.SkipTLSVerify != nil {
			next.SkipTLSVerify = *patch.SkipTLSVerify
		}
		if patch.AuthMode != nil {
			am := strings.ToLower(strings.TrimSpace(*patch.AuthMode))
			if am != "" && am != "none" && am != "basic" {
				return Status{}, fmt.Errorf("%w: authMode must be none or basic", ErrInvalid)
			}
			next.AuthMode = am
		}
		if patch.BasicUser != nil {
			next.BasicUser = strings.TrimSpace(*patch.BasicUser)
		}
		if patch.BasicPass != nil && *patch.BasicPass != "" {
			next.BasicPass = *patch.BasicPass
		}
		if next.AuthMode == "basic" && (next.BasicUser == "" || next.BasicPass == "") {
			return Status{}, fmt.Errorf("%w: basic auth requires username and password", ErrInvalid)
		}
	}
	if patch.Enabled != nil {
		next.Enabled = *patch.Enabled
	}

	item.mu.Lock()
	item.rule = next
	if nextAllow != nil {
		item.allow = nextAllow
	}
	listening := item.listener != nil || item.packet != nil
	item.mu.Unlock()

	if next.Mode != "domain" {
		if next.Enabled && !listening {
			s.listen(item)
		}
		if !next.Enabled {
			s.stop(item)
		}
	}
	if err := s.saveLocked(); err != nil {
		return Status{}, err
	}
	return s.status(item, host), nil
}

// Events returns recent accepted/rejected/error/expired events for a mapping, newest first.
func (s *Service) Events(user hosts.User, id string) ([]Event, error) {
	item, _, err := s.get(user, id)
	if err != nil {
		return nil, err
	}
	item.mu.Lock()
	defer item.mu.Unlock()
	out := make([]Event, len(item.events))
	for i := range item.events {
		out[i] = item.events[len(item.events)-1-i]
	}
	return out, nil
}

// DisableAll is an emergency kill-switch that stops all accessible enabled mappings.
func (s *Service) DisableAll(user hosts.User) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	disabled := 0
	for _, item := range s.rules {
		if _, err := s.Hosts.AuthorizeHost(user, item.rule.HostID); err != nil {
			continue
		}
		item.mu.Lock()
		wasEnabled := item.rule.Enabled
		item.rule.Enabled = false
		item.mu.Unlock()
		if wasEnabled {
			s.stop(item)
			disabled++
		}
	}
	if disabled > 0 {
		if err := s.saveLocked(); err != nil {
			return disabled, err
		}
	}
	return disabled, nil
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
	ruleCopy := item.rule
	hasBasic := ruleCopy.AuthMode == "basic" && ruleCopy.BasicUser != "" && ruleCopy.BasicPass != ""
	ruleCopy.BasicPass = "" // never expose plaintext password in API responses
	listening := item.listener != nil || item.packet != nil
	if ruleCopy.Mode == "domain" {
		listening = ruleCopy.Enabled && !item.revoked
	}
	return Status{
		Rule:           ruleCopy,
		HasBasicAuth:   hasBasic,
		HostName:       host.Name,
		ConnectionMode: host.ConnectionMode,
		Listening:      listening,
		ListenError:    item.listenErr,
		Active:         item.active.Load(),
		Total:          item.total.Load(),
		Rejected:       item.rejected.Load(),
		BytesIn:        item.in.Load(),
		BytesOut:       item.out.Load(),
		LastError:      item.lastError,
		LastConnected:  item.lastAt,
		Recovered:      item.recovered,
		RecoveredAt:    item.recoveredAt,
	}
}

func firewallHintFor(rule Rule) string {
	if rule.Mode == "domain" {
		return "ufw allow 80/tcp && ufw allow 443/tcp"
	}
	proto := rule.Protocol
	if proto == "" {
		proto = "tcp"
	}
	return fmt.Sprintf("ufw allow %d/%s  # firewalld: firewall-cmd --permanent --add-port=%d/%s && firewall-cmd --reload", rule.ListenPort, proto, rule.ListenPort, proto)
}

// Test dials the target once and reads whatever greeting it sends.
func (s *Service) Test(ctx context.Context, user hosts.User, id string) (TestResult, error) {
	item, host, err := s.get(user, id)
	if err != nil {
		return TestResult{}, err
	}
	item.mu.Lock()
	ruleSnap := item.rule
	item.mu.Unlock()
	fwHint := firewallHintFor(ruleSnap)
	transport := "ssh"
	if strings.EqualFold(host.ConnectionMode, "agent") {
		transport = "agent"
	}
	started := time.Now()
	dialCtx, dialCancel := context.WithTimeout(ctx, 8*time.Second)
	defer dialCancel()
	conn, err := s.dial(dialCtx, item, host)
	if err != nil {
		return TestResult{OK: false, Error: err.Error(), Transport: transport, LatencyMs: time.Since(started).Milliseconds(), FirewallHint: fwHint}, nil
	}
	defer conn.Close()
	latency := time.Since(started).Milliseconds()
	if item.udp() {
		// Datagram services rarely greet; an opened channel is the signal.
		return TestResult{OK: true, LatencyMs: latency, Transport: transport + "/udp", FirewallHint: fwHint}, nil
	}
	_ = conn.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	buffer := make([]byte, 256)
	n, _ := conn.Read(buffer)
	return TestResult{OK: true, LatencyMs: latency, Banner: printable(buffer[:n]), Transport: transport, FirewallHint: fwHint}, nil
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

func (s *Service) allowedAddr(item *runtime, ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	item.mu.Lock()
	allow := item.allow
	item.mu.Unlock()
	for _, prefix := range allow {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func remoteAddrIP(addr net.Addr) (netip.Addr, string) {
	var raw net.IP
	switch value := addr.(type) {
	case *net.TCPAddr:
		raw = value.IP
	case *net.UDPAddr:
		raw = value.IP
	default:
		if addr != nil {
			return netip.Addr{}, addr.String()
		}
		return netip.Addr{}, ""
	}
	ip, ok := netip.AddrFromSlice(raw)
	if !ok {
		return netip.Addr{}, raw.String()
	}
	ip = ip.Unmap()
	return ip, ip.String()
}

func (s *Service) allowed(item *runtime, addr net.Addr) bool {
	ip, _ := remoteAddrIP(addr)
	return s.allowedAddr(item, ip)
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
		clientIP, clientIPStr := remoteAddrIP(client.RemoteAddr())
		if !s.allowedAddr(item, clientIP) {
			item.rejected.Add(1)
			item.recordEvent(clientIPStr, "rejected", "source IP not in allowFrom")
			_ = client.Close()
			continue
		}
		item.mu.Lock()
		expired := item.rule.ExpiresAt != nil && time.Now().UTC().After(*item.rule.ExpiresAt)
		maxFlows := item.rule.MaxFlows
		if maxFlows <= 0 {
			maxFlows = tcpMaxFlows
		}
		if expired || item.listener != ln || len(item.tcp) >= maxFlows {
			item.mu.Unlock()
			item.rejected.Add(1)
			if expired {
				item.recordEvent(clientIPStr, "expired", "mapping TTL expired")
			} else {
				item.recordEvent(clientIPStr, "rejected", "max concurrent flows reached")
			}
			_ = client.Close()
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		if item.tcp == nil {
			item.tcp = map[net.Conn]context.CancelFunc{}
		}
		item.tcp[client] = cancel
		item.mu.Unlock()
		item.recordEvent(clientIPStr, "accepted", "tcp connected")
		go s.relay(ctx, item, client, clientIPStr, cancel)
	}
}

const tcpMaxFlows = 128
const tcpIdleTimeout = 5 * time.Minute

func (s *Service) relay(ctx context.Context, item *runtime, client net.Conn, clientIPStr string, cancel context.CancelFunc) {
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
	ruleIdleSec := item.rule.IdleTimeoutSec
	ruleRateKbps := item.rule.RateLimitKbps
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
		item.recordEvent(clientIPStr, "error", err.Error())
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
	if ruleIdleSec > 0 {
		idleTimeout = time.Duration(ruleIdleSec) * time.Second
	} else if idleTimeout <= 0 {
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
	upBucket := newTokenBucket(ruleRateKbps)
	downBucket := newTokenBucket(ruleRateKbps)
	var inReader io.Reader = activityReader{client, touch}
	var outReader io.Reader = activityReader{upstream, touch}
	if upBucket != nil {
		inReader = &rateLimitedReader{ctx: ctx, reader: inReader, bucket: upBucket}
		outReader = &rateLimitedReader{ctx: ctx, reader: outReader, bucket: downBucket}
	}
	go func() { n, _ := io.Copy(upstream, inReader); item.in.Add(n); done <- struct{}{} }()
	go func() { n, _ := io.Copy(client, outReader); item.out.Add(n); done <- struct{}{} }()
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
		clientIP, clientIPStr := remoteAddrIP(addr)
		if !s.allowedAddr(item, clientIP) {
			item.rejected.Add(1)
			item.recordEvent(clientIPStr, "rejected", "udp source IP not in allowFrom")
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
