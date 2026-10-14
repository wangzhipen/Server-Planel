// Package probe is the panel's synthetic monitoring (拨测): one-off and
// scheduled HTTP, PING, TCP, DNS and SSL checks run from the panel server and
// from managed hosts, with availability statistics, incidents and alerts.
package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	ErrInvalid  = errors.New("probe request is invalid")
	ErrNotFound = errors.New("probe check not found")
	ErrBlocked  = errors.New("target address is not allowed")
)

const (
	KindHTTP  = "http"
	KindPing  = "ping"
	KindTCP   = "tcp"
	KindDNS   = "dns"
	KindSSL   = "ssl"
	KindTrace = "trace" // one-off only

	PanelNode = "panel"
)

// Spec is what to probe and how to judge one node's answer.
type Spec struct {
	Kind   string `json:"kind"`
	Target string `json:"target"` // URL (http), host (ping/dns/ssl/trace), host (tcp)
	Port   int    `json:"port,omitempty"`
	// HTTP
	Method        string `json:"method,omitempty"`       // GET | HEAD
	ExpectStatus  string `json:"expectStatus,omitempty"` // "2xx,3xx" (default) or codes "200,301"
	Keyword       string `json:"keyword,omitempty"`
	KeywordAbsent bool   `json:"keywordAbsent,omitempty"` // fail when the keyword IS present
	// DNS
	RecordType string   `json:"recordType,omitempty"` // A AAAA CNAME MX TXT NS
	DNSServer  string   `json:"dnsServer,omitempty"`  // IP; empty = the node's resolver
	Expect     []string `json:"expect,omitempty"`     // expected answers (any match)
	// PING
	Count int `json:"count,omitempty"`
	// Timeout per node in seconds.
	Timeout int `json:"timeout,omitempty"`
	// AllowPrivate lets the panel node reach private and loopback ranges.
	AllowPrivate bool `json:"allowPrivate,omitempty"`
}

// Rules decide when a scheduled check is down, slow or about to expire.
type Rules struct {
	FailCount int    `json:"failCount"`           // consecutive failing runs before an incident (default 2)
	Quorum    string `json:"quorum"`              // majority | any | all: how many nodes must fail for the run to fail
	LatencyMs int    `json:"latencyMs,omitempty"` // median above this for FailCount runs = slow
	CertDays  int    `json:"certDays,omitempty"`  // certificate expiring within this many days
}

type Check struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Spec        Spec       `json:"spec"`
	Nodes       []string   `json:"nodes"`
	Interval    int        `json:"interval"` // seconds
	Rules       Rules      `json:"rules"`
	Enabled     bool       `json:"enabled"`
	MutedUntil  *time.Time `json:"mutedUntil,omitempty"`
	Site        string     `json:"site,omitempty"` // website domain it was created from
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	State       string     `json:"state"` // unknown | up | down | slow
	StateSince  *time.Time `json:"stateSince,omitempty"`
	LastRunAt   *time.Time `json:"lastRunAt,omitempty"`
	FailRuns    int        `json:"failRuns"`
	SlowRuns    int        `json:"slowRuns"`
	LastSummary string     `json:"lastSummary,omitempty"`
	CertNotice  string     `json:"certNotice,omitempty"`
}

// Result is one node's answer to one probe.
type Result struct {
	CheckID  string         `json:"checkId,omitempty"`
	Node     string         `json:"node"`
	NodeName string         `json:"nodeName"`
	At       time.Time      `json:"at"`
	OK       bool           `json:"ok"`
	Latency  float64        `json:"latencyMs"`        // the headline time of the kind
	Code     int            `json:"code,omitempty"`   // HTTP status
	Error    string         `json:"error,omitempty"`  // why it failed
	Detail   map[string]any `json:"detail,omitempty"` // timings, answers, certificate, hops
	CertDays *int           `json:"certDays,omitempty"`
}

// Summary condenses one run over all nodes.
type Summary struct {
	Nodes    int     `json:"nodes"`
	OK       int     `json:"ok"`
	Failed   int     `json:"failed"`
	Fastest  string  `json:"fastest,omitempty"`
	Slowest  string  `json:"slowest,omitempty"`
	MinMs    float64 `json:"minMs"`
	AvgMs    float64 `json:"avgMs"`
	MaxMs    float64 `json:"maxMs"`
	MedianMs float64 `json:"medianMs"`
}

type Incident struct {
	ID         string     `json:"id"`
	CheckID    string     `json:"checkId"`
	Kind       string     `json:"kind"` // down | slow | cert
	StartedAt  time.Time  `json:"startedAt"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
	Reason     string     `json:"reason"`
}

// Node is a place probes run from.
type Node struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"` // panel | host
	Online bool   `json:"online"`
	Group  string `json:"group,omitempty"`
}

var (
	hostnamePattern = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*\.?$`)
	keywordPattern  = regexp.MustCompile(`^[^\x00-\x1f]{1,200}$`)
	statusPattern   = regexp.MustCompile(`^([1-5]xx|[1-5][0-9]{2})(,([1-5]xx|[1-5][0-9]{2}))*$`)
	recordTypes     = map[string]bool{"A": true, "AAAA": true, "CNAME": true, "MX": true, "TXT": true, "NS": true}
)

func validHost(value string) bool {
	if net.ParseIP(value) != nil {
		return true
	}
	return len(value) <= 253 && hostnamePattern.MatchString(value) && strings.Contains(strings.TrimSuffix(value, "."), ".") || value == "localhost"
}

// Normalize validates a spec and fills its defaults.
func (s Spec) Normalize() (Spec, error) {
	s.Kind = strings.ToLower(strings.TrimSpace(s.Kind))
	s.Target = strings.TrimSpace(s.Target)
	if s.Timeout <= 0 {
		s.Timeout = 10
	}
	if s.Timeout > 60 {
		s.Timeout = 60
	}
	switch s.Kind {
	case KindHTTP:
		if !strings.Contains(s.Target, "://") {
			s.Target = "http://" + s.Target
		}
		parsed, err := url.Parse(s.Target)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || !validHost(parsed.Hostname()) || parsed.User != nil || strings.ContainsAny(s.Target, " '\"`$\\<>") {
			return s, fmt.Errorf("%w: enter an http(s) URL without credentials", ErrInvalid)
		}
		s.Method = strings.ToUpper(strings.TrimSpace(s.Method))
		if s.Method == "" {
			s.Method = "GET"
		}
		if s.Method != "GET" && s.Method != "HEAD" {
			return s, fmt.Errorf("%w: method must be GET or HEAD", ErrInvalid)
		}
		s.ExpectStatus = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s.ExpectStatus)), " ", "")
		if s.ExpectStatus == "" {
			s.ExpectStatus = "2xx,3xx"
		}
		if !statusPattern.MatchString(s.ExpectStatus) {
			return s, fmt.Errorf("%w: expected status like 2xx,3xx or 200,301", ErrInvalid)
		}
		if s.Keyword != "" && !keywordPattern.MatchString(s.Keyword) {
			return s, fmt.Errorf("%w: keyword", ErrInvalid)
		}
	case KindPing, KindTrace, KindDNS, KindSSL, KindTCP:
		s.Target = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s.Target, "https://"), "http://"), "/")
		if host, port, err := net.SplitHostPort(s.Target); err == nil && s.Kind != KindDNS {
			s.Target = host
			if s.Port == 0 {
				fmt.Sscanf(port, "%d", &s.Port)
			}
		}
		if !validHost(s.Target) {
			return s, fmt.Errorf("%w: enter a domain or IP address", ErrInvalid)
		}
		switch s.Kind {
		case KindTCP:
			if s.Port < 1 || s.Port > 65535 {
				return s, fmt.Errorf("%w: TCP needs a port", ErrInvalid)
			}
		case KindSSL:
			if s.Port == 0 {
				s.Port = 443
			}
			if s.Port < 1 || s.Port > 65535 {
				return s, ErrInvalid
			}
		case KindPing:
			if s.Count <= 0 {
				s.Count = 4
			}
			if s.Count > 20 {
				s.Count = 20
			}
		case KindDNS:
			s.RecordType = strings.ToUpper(strings.TrimSpace(s.RecordType))
			if s.RecordType == "" {
				s.RecordType = "A"
			}
			if !recordTypes[s.RecordType] {
				return s, fmt.Errorf("%w: record type", ErrInvalid)
			}
			if s.DNSServer != "" && net.ParseIP(s.DNSServer) == nil {
				return s, fmt.Errorf("%w: DNS server must be an IP address", ErrInvalid)
			}
			if net.ParseIP(s.Target) != nil {
				return s, fmt.Errorf("%w: DNS needs a domain", ErrInvalid)
			}
		}
	default:
		return s, fmt.Errorf("%w: unknown kind", ErrInvalid)
	}
	clean := []string{}
	for _, value := range s.Expect {
		value = strings.TrimSpace(value)
		if value != "" {
			if !keywordPattern.MatchString(value) || len(clean) >= 20 {
				return s, fmt.Errorf("%w: expected answers", ErrInvalid)
			}
			clean = append(clean, value)
		}
	}
	s.Expect = clean
	return s, nil
}

// Host is the name the spec connects to.
func (s Spec) Host() string {
	if s.Kind == KindHTTP {
		if parsed, err := url.Parse(s.Target); err == nil {
			return parsed.Hostname()
		}
	}
	return s.Target
}

func (c Check) normalize() (Check, error) {
	spec, err := c.Spec.Normalize()
	if err != nil {
		return c, err
	}
	if spec.Kind == KindTrace {
		return c, fmt.Errorf("%w: route tracing is a one-off tool", ErrInvalid)
	}
	c.Spec = spec
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		c.Name = spec.Kind + " " + spec.Target
	}
	if len([]rune(c.Name)) > 80 {
		return c, fmt.Errorf("%w: name too long", ErrInvalid)
	}
	if len(c.Nodes) == 0 {
		c.Nodes = []string{PanelNode}
	}
	if len(c.Nodes) > 20 {
		return c, fmt.Errorf("%w: at most 20 nodes", ErrInvalid)
	}
	seen := map[string]bool{}
	nodes := []string{}
	hostNodes := false
	for _, node := range c.Nodes {
		if node = strings.TrimSpace(node); node != "" && !seen[node] {
			seen[node] = true
			nodes = append(nodes, node)
			hostNodes = hostNodes || node != PanelNode
		}
	}
	c.Nodes = nodes
	// Host nodes run through the host's shell channel; once a minute per
	// host is the floor there, the panel node can go down to 30 seconds.
	minimum := 30
	if hostNodes {
		minimum = 60
	}
	if c.Interval == 0 {
		c.Interval = 60
	}
	if c.Interval < minimum {
		c.Interval = minimum
	}
	if c.Interval > 86400 {
		c.Interval = 86400
	}
	if c.Rules.FailCount <= 0 {
		c.Rules.FailCount = 2
	}
	if c.Rules.FailCount > 10 {
		c.Rules.FailCount = 10
	}
	switch c.Rules.Quorum {
	case "majority", "any", "all":
	default:
		c.Rules.Quorum = "majority"
	}
	if c.Rules.LatencyMs < 0 || c.Rules.CertDays < 0 || c.Rules.CertDays > 365 {
		return c, ErrInvalid
	}
	return c, nil
}

// checkAddress refuses link-local/metadata, unspecified and multicast
// addresses always, and loopback and private ranges unless allowed. Only the
// panel node is guarded: a host node probing its own network is the point.
func checkAddress(ctx context.Context, host string, allowPrivate bool) error {
	ips := []net.IP{}
	if ip := net.ParseIP(host); ip != nil {
		ips = append(ips, ip)
	} else {
		resolved, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
		if err != nil {
			return nil // resolution failures are reported by the probe itself
		}
		ips = resolved
	}
	for _, ip := range ips {
		switch {
		case ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(), ip.IsUnspecified(), ip.IsMulticast(), ip.Equal(net.ParseIP("100.100.100.200")):
			return fmt.Errorf("%w: %s (link-local / metadata)", ErrBlocked, ip)
		case !allowPrivate && (ip.IsLoopback() || ip.IsPrivate() || inCGNAT(ip)):
			return fmt.Errorf("%w: %s is a private or loopback address; tick \"allow private\" to probe it from the panel", ErrBlocked, ip)
		}
	}
	return nil
}

func inCGNAT(ip net.IP) bool {
	_, block, _ := net.ParseCIDR("100.64.0.0/10")
	return block.Contains(ip)
}
