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
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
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
	// Domain checks.
	KindPollution = "pollution" // DNS poisoning on the path to foreign resolvers
	KindICP       = "icp"       // ICP filing number the site declares (one-off)
	KindIP        = "ip"        // IP location and network (one-off)

	PanelNode = "panel"
)

// panelOnly kinds ask third-party services from the panel; other nodes
// would only repeat the same question.
func panelOnly(kind string) bool {
	return kind == KindICP || kind == KindIP || kind == KindDomain || kind == KindHeartbeat
}

// oneOff kinds are lookups, not something to watch.
func oneOff(kind string) bool { return kind == KindTrace || kind == KindICP || kind == KindIP }

// Spec is what to probe and how to judge one node's answer.
type Spec struct {
	Kind   string `json:"kind"`
	Target string `json:"target"` // URL (http/ws/grpc), host (ping/dns/ssl/trace/tcp/udp/domain)
	Port   int    `json:"port,omitempty"`
	// HTTP / WS
	Method             string   `json:"method,omitempty"`             // GET | HEAD | POST | PUT | PATCH | DELETE | OPTIONS
	Headers            []string `json:"headers,omitempty"`            // "Name: value"
	Body               string   `json:"body,omitempty"`               // request body or WS/UDP probe payload
	NoRedirect         bool     `json:"noRedirect,omitempty"`         // judge the first response
	ExpectStatus       string   `json:"expectStatus,omitempty"`       // "2xx,3xx" (default) or codes "200,301"
	Keyword            string   `json:"keyword,omitempty"`
	KeywordAbsent      bool     `json:"keywordAbsent,omitempty"`      // fail when the keyword IS present
	InsecureSkipVerify bool     `json:"insecureSkipVerify,omitempty"` // allow self-signed TLS certs
	ResolveIP          string   `json:"resolveIp,omitempty"`          // pin origin IP while preserving Host & SNI (bypass CDN)
	// Heartbeat (Push monitor)
	GraceSec int `json:"graceSec,omitempty"` // grace period in seconds beyond interval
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
	// Assertions on the HTTP answer: JSON fields, headers, body, time.
	Assertions []Assertion `json:"assertions,omitempty"`
	// Steps run before the main HTTP request (log in, get a token); the
	// main request uses what they keep as {{name}}. Panel node only.
	Steps []Step `json:"steps,omitempty"`
}

// Rules decide when a scheduled check is down, slow or about to expire.
type Rules struct {
	FailCount int    `json:"failCount"`           // consecutive failing runs before an incident (default 2)
	Quorum    string `json:"quorum"`              // majority | any | all: how many nodes must fail for the run to fail
	LatencyMs int    `json:"latencyMs,omitempty"` // median above this for FailCount runs = slow
	TTFBMs    int    `json:"ttfbMs,omitempty"`    // HTTP TTFB above this = slow
	CertDays  int    `json:"certDays,omitempty"`  // certificate / domain expiring within this many days
	// Availability alerts when the 24-hour availability drops below it (percent).
	Availability float64 `json:"availability,omitempty"`
	// SLO is the 30-day availability promised (percent, e.g. 99.9); the
	// downtime it allows is the error budget.
	SLO float64 `json:"slo,omitempty"`
	// Notify lists the alert types to send: down, recover, slow, cert,
	// availability, schedule. Empty means all but schedule.
	Notify []string `json:"notify,omitempty"`
	// Channels limits alerts to these notification channels; empty means
	// every channel subscribed to probe alerts.
	Channels []string `json:"channels,omitempty"`
	// EscalateAfterMin sends an escalated critical alert if still down after N minutes.
	EscalateAfterMin int      `json:"escalateAfterMin,omitempty"`
	EscalateChannels []string `json:"escalateChannels,omitempty"`
	// RemediationWebhook fires a best-effort POST JSON webhook when a down incident opens.
	RemediationWebhook string `json:"remediationWebhook,omitempty"`
}

var alertTypes = map[string]bool{"down": true, "recover": true, "slow": true, "cert": true, "availability": true, "schedule": true}

// wants reports whether alerts of a type are sent.
func (r Rules) wants(kind string) bool {
	if len(r.Notify) == 0 {
		return kind != "schedule"
	}
	for _, item := range r.Notify {
		if item == kind {
			return true
		}
	}
	return false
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
	Site        string     `json:"site,omitempty"`  // website domain it was created from
	EndAt       *time.Time `json:"endAt,omitempty"` // stop watching after this time
	Maintenance []Window   `json:"maintenance,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	State       string     `json:"state"` // unknown | up | down | slow
	StateSince  *time.Time `json:"stateSince,omitempty"`
	LastRunAt   *time.Time `json:"lastRunAt,omitempty"`
	FailRuns    int        `json:"failRuns"`
	SlowRuns    int        `json:"slowRuns"`
	LastSummary string     `json:"lastSummary,omitempty"`
	CertNotice  string     `json:"certNotice,omitempty"`
	SkipRuns    int        `json:"skipRuns,omitempty"` // consecutive runs no node could execute
	AvailNotice string     `json:"availNotice,omitempty"`
	// Line marks a carrier line the panel set up for one host (see lines.go).
	// It is watched for the overview's latency and loss, never alerted on: a
	// server abroad losing packets to a carrier at night is not an outage.
	Line string `json:"line,omitempty"`
	// Tags group checks by service/environment (Stage 4).
	Tags []string `json:"tags,omitempty"`
	// HeartbeatToken & LastBeatAt power passive push monitors (Stage 1).
	HeartbeatToken string     `json:"heartbeatToken,omitempty"`
	LastBeatAt     *time.Time `json:"lastBeatAt,omitempty"`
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
	// Skipped means the node could not probe at all (offline host, quota,
	// unsupported); it does not count against the target.
	Skipped bool `json:"skipped,omitempty"`
	// Geo is where a public probe stands (own nodes are placed by the map).
	Geo *GeoPoint `json:"geo,omitempty"`
}

// Summary condenses one run over all nodes.
type Summary struct {
	Nodes    int     `json:"nodes"`
	OK       int     `json:"ok"`
	Failed   int     `json:"failed"`
	Skipped  int     `json:"skipped,omitempty"` // nodes that could not probe
	Fastest  string  `json:"fastest,omitempty"`
	Slowest  string  `json:"slowest,omitempty"`
	MinMs    float64 `json:"minMs"`
	AvgMs    float64 `json:"avgMs"`
	MaxMs    float64 `json:"maxMs"`
	MedianMs float64 `json:"medianMs"`
	P95Ms    float64 `json:"p95Ms,omitempty"`
	P99Ms    float64 `json:"p99Ms,omitempty"`
}

type Incident struct {
	ID         string     `json:"id"`
	CheckID    string     `json:"checkId"`
	Kind       string     `json:"kind"` // down | slow | cert | availability | schedule
	StartedAt  time.Time  `json:"startedAt"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
	Reason     string     `json:"reason"`
}

// Node is a place probes run from.
type Node struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"` // panel | host | public
	// Public nodes: probes per run and where they are.
	Limit  int    `json:"limit,omitempty"`
	Detail string `json:"detail,omitempty"`
	Online bool   `json:"online"`
	Group  string `json:"group,omitempty"`
}

var (
	hostnamePattern   = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*\.?$`)
	keywordPattern    = regexp.MustCompile(`^[^\x00-\x1f]{1,200}$`)
	statusPattern     = regexp.MustCompile(`^([1-5]xx|[1-5][0-9]{2})(,([1-5]xx|[1-5][0-9]{2}))*$`)
	headerNamePattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	recordTypes       = map[string]bool{"A": true, "AAAA": true, "CNAME": true, "MX": true, "TXT": true, "NS": true}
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
		switch s.Method {
		case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
		default:
			return s, fmt.Errorf("%w: method must be GET, HEAD, POST, PUT, PATCH, DELETE or OPTIONS", ErrInvalid)
		}
		if s.ResolveIP = strings.TrimSpace(s.ResolveIP); s.ResolveIP != "" {
			if net.ParseIP(s.ResolveIP) == nil {
				return s, fmt.Errorf("%w: resolveIp must be a valid IP address", ErrInvalid)
			}
		}
		headers := []string{}
		for _, line := range s.Headers {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			name, value, ok := strings.Cut(line, ":")
			if !ok || !headerNamePattern.MatchString(strings.TrimSpace(name)) || strings.ContainsAny(value, "\r\n") || len(line) > 1000 || len(headers) >= 20 {
				return s, fmt.Errorf("%w: headers are lines of Name: value", ErrInvalid)
			}
			headers = append(headers, strings.TrimSpace(name)+": "+strings.TrimSpace(value))
		}
		s.Headers = headers
		if s.Method != "POST" && s.Method != "PUT" && s.Method != "PATCH" && s.Method != "DELETE" {
			s.Body = ""
		}
		if len(s.Body) > 64<<10 {
			return s, fmt.Errorf("%w: body is limited to 64 KB", ErrInvalid)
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
		if s.Assertions, err = normalizeAssertions(s.Assertions); err != nil {
			return s, err
		}
		if s.Steps, err = normalizeSteps(s.Steps); err != nil {
			return s, err
		}
	case KindWebSocket:
		if !strings.Contains(s.Target, "://") {
			s.Target = "wss://" + s.Target
		}
		parsed, err := url.Parse(s.Target)
		if err != nil || (parsed.Scheme != "ws" && parsed.Scheme != "wss") || !validHost(parsed.Hostname()) || parsed.User != nil {
			return s, fmt.Errorf("%w: enter a ws:// or wss:// URL", ErrInvalid)
		}
		if len(s.Body) > 16<<10 {
			return s, fmt.Errorf("%w: websocket probe payload too large", ErrInvalid)
		}
	case KindGRPC:
		raw := s.Target
		if !strings.Contains(raw, "://") {
			raw = "https://" + raw
		}
		parsed, err := url.Parse(raw)
		if err != nil || !validHost(parsed.Hostname()) {
			return s, fmt.Errorf("%w: enter a gRPC host:port or http(s)://host:port", ErrInvalid)
		}
		if parsed.Port() == "" && s.Port == 0 {
			if parsed.Scheme == "http" {
				s.Port = 50051
			} else {
				s.Port = 443
			}
		}
	case KindHeartbeat:
		if s.Target == "" {
			s.Target = "heartbeat"
		}
		if s.GraceSec < 0 || s.GraceSec > 86400 {
			return s, fmt.Errorf("%w: graceSec must be 0..86400", ErrInvalid)
		}
		if s.GraceSec == 0 {
			s.GraceSec = 60
		}
	case KindPing, KindTrace, KindDNS, KindSSL, KindTCP, KindUDP, KindPollution, KindICP, KindIP, KindDomain:
		s.Target = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s.Target, "https://"), "http://"), "/")
		if host, port, err := net.SplitHostPort(s.Target); err == nil && s.Kind != KindDNS && s.Kind != KindDomain {
			s.Target = host
			if s.Port == 0 {
				fmt.Sscanf(port, "%d", &s.Port)
			}
		}
		if before, _, found := strings.Cut(s.Target, "/"); found {
			s.Target = before
		}
		if !validHost(s.Target) {
			return s, fmt.Errorf("%w: enter a domain or IP address", ErrInvalid)
		}
		if (s.Kind == KindPollution || s.Kind == KindICP || s.Kind == KindDomain) && net.ParseIP(s.Target) != nil {
			return s, fmt.Errorf("%w: enter a domain", ErrInvalid)
		}
		switch s.Kind {
		case KindTCP, KindUDP:
			if s.Port < 1 || s.Port > 65535 {
				return s, fmt.Errorf("%w: %s needs a port", ErrInvalid, strings.ToUpper(s.Kind))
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
	if s.Kind == KindHTTP || s.Kind == KindWebSocket || s.Kind == KindGRPC {
		raw := s.Target
		if !strings.Contains(raw, "://") {
			raw = "https://" + raw
		}
		if parsed, err := url.Parse(raw); err == nil {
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
	if oneOff(spec.Kind) {
		return c, fmt.Errorf("%w: %s is a one-off lookup", ErrInvalid, spec.Kind)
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
	hostNodes, publicNodes := false, false
	for _, node := range c.Nodes {
		if node = strings.TrimSpace(node); node != "" && !seen[node] {
			seen[node] = true
			nodes = append(nodes, node)
			hostNodes = hostNodes || node != PanelNode && !isPublic(node)
			publicNodes = publicNodes || isPublic(node)
		}
	}
	if panelOnly(spec.Kind) || len(spec.Steps) > 0 {
		nodes = []string{PanelNode}
		hostNodes, publicNodes = false, false
	}
	c.Nodes = nodes
	// Host nodes run through the host's shell channel; once a minute per
	// host is the floor there, the panel node can go down to 30 seconds.
	// Public nodes spend a shared hourly quota: every 10 minutes at most.
	minimum := 30
	if hostNodes {
		minimum = 60
	}
	if publicNodes {
		minimum = 600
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
	if c.Rules.LatencyMs < 0 || c.Rules.TTFBMs < 0 || c.Rules.CertDays < 0 || c.Rules.CertDays > 365 || c.Rules.Availability < 0 || c.Rules.Availability > 100 || c.Rules.SLO < 0 || c.Rules.SLO >= 100 || (c.Rules.SLO > 0 && c.Rules.SLO < 50) || c.Rules.EscalateAfterMin < 0 || c.Rules.EscalateAfterMin > 10080 {
		return c, ErrInvalid
	}
	if wh := strings.TrimSpace(c.Rules.RemediationWebhook); wh != "" {
		parsed, perr := url.Parse(wh)
		if perr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || !validHost(parsed.Hostname()) {
			return c, fmt.Errorf("%w: remediationWebhook must be an http(s) URL", ErrInvalid)
		}
		c.Rules.RemediationWebhook = wh
	}
	cleanTags := []string{}
	seenTag := map[string]bool{}
	for _, tg := range c.Tags {
		tg = strings.TrimSpace(tg)
		if tg == "" || len([]rune(tg)) > 32 || seenTag[tg] {
			continue
		}
		seenTag[tg] = true
		cleanTags = append(cleanTags, tg)
		if len(cleanTags) >= 10 {
			break
		}
	}
	c.Tags = cleanTags
	if c.Spec.Kind == KindHeartbeat && c.HeartbeatToken == "" {
		c.HeartbeatToken = newToken()
	}
	for _, kind := range c.Rules.Notify {
		if !alertTypes[kind] {
			return c, fmt.Errorf("%w: alert type %s", ErrInvalid, kind)
		}
	}
	if len(c.Rules.Channels) > 20 {
		return c, ErrInvalid
	}
	windows, err := normalizeWindows(c.Maintenance)
	if err != nil {
		return c, err
	}
	c.Maintenance = windows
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
		if err := blockedIP(ip, allowPrivate); err != nil {
			return err
		}
	}
	return nil
}

func blockedIP(ip net.IP, allowPrivate bool) error {
	switch {
	case netguard.Metadata(ip):
		return fmt.Errorf("%w: %s (link-local / metadata)", ErrBlocked, ip)
	// Probes treat reserved and benchmark ranges as public: 198.18.0.0/15
	// is what a fake-IP proxy hands out for real sites.
	case !allowPrivate && (ip.IsLoopback() || ip.IsPrivate() || inCGNAT(ip)):
		return fmt.Errorf("%w: %s is a private or loopback address; tick \"allow private\" to probe it from the panel", ErrBlocked, ip)
	}
	return nil
}

type guardKey struct{}

// withAddressGuard marks a panel-node probe: every connection it opens is
// checked again at dial time, so a redirect, or a DNS answer that changed
// after checkAddress, cannot reach metadata or (unless allowed) private
// ranges. Host nodes probe their own networks on purpose and are not marked.
func withAddressGuard(ctx context.Context, allowPrivate bool) context.Context {
	return context.WithValue(ctx, guardKey{}, allowPrivate)
}

// newDialer returns a dialer that enforces the context's address guard on
// the resolved address, before the connection is made.
func newDialer(ctx context.Context, timeout time.Duration) *net.Dialer {
	dialer := &net.Dialer{Timeout: timeout}
	if allowPrivate, guarded := ctx.Value(guardKey{}).(bool); guarded {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return fmt.Errorf("%w: %s", ErrBlocked, host)
			}
			return blockedIP(ip, allowPrivate)
		}
	}
	return dialer
}

func inCGNAT(ip net.IP) bool {
	_, block, _ := net.ParseCIDR("100.64.0.0/10")
	return block.Contains(ip)
}
