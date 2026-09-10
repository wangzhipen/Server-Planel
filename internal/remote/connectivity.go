package remote

// This file contains the transport-neutral security primitives shared by
// Direct SSH, Agent and Relay sessions.  Keeping the policy here means a new
// transport cannot accidentally bypass the same target, proxy or error rules.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type NetworkErrorCode string

const (
	DNSFailed          NetworkErrorCode = "DNS_FAILED"
	TCPFailed          NetworkErrorCode = "TCP_FAILED"
	ProxyFailed        NetworkErrorCode = "PROXY_FAILED"
	TLSFailed          NetworkErrorCode = "TLS_FAILED"
	TLSUntrustedCA     NetworkErrorCode = "TLS_UNTRUSTED_CA"
	WSBlocked          NetworkErrorCode = "WS_BLOCKED"
	AuthFailed         NetworkErrorCode = "AUTH_FAILED"
	RelayUnavailable   NetworkErrorCode = "RELAY_UNAVAILABLE"
	NetworkRestricted  NetworkErrorCode = "NETWORK_RESTRICTED"
	ClockSkew          NetworkErrorCode = "CLOCK_SKEW"
	TargetUnavailable  NetworkErrorCode = "TARGET_UNAVAILABLE"
	ACLDenied          NetworkErrorCode = "ACL_DENIED"
	ConnectionCanceled NetworkErrorCode = "CANCELED"
	UnknownNetwork     NetworkErrorCode = "NETWORK_ERROR"
)

// NetworkError deliberately exposes a stable code and keeps the underlying
// error available for logs/tests. Callers should return Code, never the URL or
// credentials embedded in the cause.
type NetworkError struct {
	Code NetworkErrorCode
	Err  error
}

func (e *NetworkError) Error() string {
	if e == nil {
		return string(UnknownNetwork)
	}
	if e.Err == nil {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Err.Error()
}
func (e *NetworkError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func WithNetworkCode(code NetworkErrorCode, err error) error {
	if err == nil {
		return nil
	}
	return &NetworkError{Code: code, Err: err}
}

func NetworkCode(err error) NetworkErrorCode {
	if err == nil {
		return ""
	}
	var coded *NetworkError
	if errors.As(err, &coded) && coded.Code != "" {
		return coded.Code
	}
	if errors.Is(err, context.Canceled) {
		return ConnectionCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return TargetUnavailable
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return DNSFailed
	}
	var certErr x509.UnknownAuthorityError
	if errors.As(err, &certErr) {
		return TLSUntrustedCA
	}
	var tlsErr *tls.CertificateVerificationError
	if errors.As(err, &tlsErr) {
		return TLSFailed
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return TCPFailed
	}
	value := strings.ToLower(err.Error())
	switch {
	case strings.Contains(value, "proxy"):
		return ProxyFailed
	case strings.Contains(value, "websocket") && (strings.Contains(value, "upgrade") || strings.Contains(value, "bad gateway")):
		return WSBlocked
	case strings.Contains(value, "unauthorized") || strings.Contains(value, "authentication"):
		return AuthFailed
	case strings.Contains(value, "tls") || strings.Contains(value, "certificate"):
		return TLSFailed
	case strings.Contains(value, "relay"):
		return RelayUnavailable
	case strings.Contains(value, "acl") || strings.Contains(value, "forbidden"):
		return ACLDenied
	case strings.Contains(value, "connection refused") || strings.Contains(value, "network is unreachable"):
		return TCPFailed
	default:
		return UnknownNetwork
	}
}

// PortRange is inclusive. A zero-value range is invalid and never matches.
type PortRange struct{ Min, Max int }

func (r PortRange) valid() bool            { return r.Min >= 1 && r.Max >= r.Min && r.Max <= 65535 }
func (r PortRange) contains(port int) bool { return r.valid() && port >= r.Min && port <= r.Max }

// TargetPolicy is fail-closed for non-loopback addresses. Public and private
// targets require an explicit CIDR allowlist; metadata/link-local/multicast
// addresses remain blocked even when a broad private range is allowed.
type TargetPolicy struct {
	AllowedCIDRs  []netip.Prefix
	AllowedPorts  []PortRange
	BlockedCIDRs  []netip.Prefix
	BlockedPorts  []PortRange
	AllowLoopback bool
	AllowPrivate  bool
	AllowMetadata bool
	Resolver      *net.Resolver
	LookupIP      func(context.Context, string) ([]netip.Addr, error)
}

type ResolvedTarget struct {
	Host       string       `json:"host"`
	Port       int          `json:"port"`
	Address    netip.Addr   `json:"address"`
	Candidates []netip.Addr `json:"candidates,omitempty"`
}

func DefaultTargetPolicy() TargetPolicy {
	return TargetPolicy{AllowLoopback: true, Resolver: net.DefaultResolver}
}

func (p TargetPolicy) ValidateTarget(ctx context.Context, raw string) (ResolvedTarget, error) {
	host, port, err := parseTarget(raw)
	if err != nil {
		return ResolvedTarget{}, err
	}
	if !p.portAllowed(port) {
		return ResolvedTarget{}, &NetworkError{Code: ACLDenied, Err: errors.New("target port is not allowed")}
	}
	ip, parseErr := netip.ParseAddr(host)
	if parseErr == nil {
		if err := p.validateAddr(ip); err != nil {
			return ResolvedTarget{}, err
		}
		return ResolvedTarget{Host: host, Port: port, Address: ip, Candidates: []netip.Addr{ip}}, nil
	}
	lookup := p.LookupIP
	if lookup == nil {
		resolver := p.Resolver
		if resolver == nil {
			resolver = net.DefaultResolver
		}
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return resolver.LookupNetIP(ctx, "ip", host)
		}
	}
	addresses, err := lookup(ctx, host)
	if err != nil {
		return ResolvedTarget{}, &NetworkError{Code: DNSFailed, Err: err}
	}
	if len(addresses) == 0 {
		return ResolvedTarget{}, &NetworkError{Code: DNSFailed, Err: errors.New("hostname has no addresses")}
	}
	// Validate every answer. Accepting the first public answer while ignoring a
	// private answer lets an attacker win the next DNS lookup (rebinding).
	for _, candidate := range addresses {
		if err := p.validateAddr(candidate); err != nil {
			return ResolvedTarget{}, err
		}
	}
	return ResolvedTarget{Host: host, Port: port, Address: addresses[0], Candidates: append([]netip.Addr(nil), addresses...)}, nil
}

func (p TargetPolicy) Revalidate(ctx context.Context, target ResolvedTarget) error {
	if target.Host == "" || target.Port < 1 {
		return &NetworkError{Code: ACLDenied, Err: errors.New("resolved target is invalid")}
	}
	if _, err := p.ValidateTarget(ctx, net.JoinHostPort(target.Host, strconv.Itoa(target.Port))); err != nil {
		return err
	}
	return nil
}

func (p TargetPolicy) validateAddr(value netip.Addr) error {
	if !value.IsValid() {
		return &NetworkError{Code: ACLDenied, Err: errors.New("target address is invalid")}
	}
	value = value.Unmap()
	if isMetadataAddress(value) && !p.AllowMetadata {
		return &NetworkError{Code: ACLDenied, Err: errors.New("cloud metadata address is blocked")}
	}
	privateBlocked := isPrivateAddress(value) && !value.IsLoopback() && !p.AllowPrivate && !containsPrefix(p.AllowedCIDRs, value)
	if containsPrefix(p.BlockedCIDRs, value) || privateBlocked {
		return &NetworkError{Code: ACLDenied, Err: errors.New("private or blocked target address")}
	}
	if value.IsLoopback() {
		if !p.AllowLoopback {
			return &NetworkError{Code: ACLDenied, Err: errors.New("loopback target is not allowed")}
		}
		return nil
	}
	if value.IsUnspecified() || value.IsMulticast() || (value.IsLinkLocalUnicast() && !p.AllowMetadata) {
		return &NetworkError{Code: ACLDenied, Err: errors.New("special target address is blocked")}
	}
	if len(p.AllowedCIDRs) == 0 {
		if p.AllowPrivate && isPrivateAddress(value) {
			return nil
		}
		return &NetworkError{Code: ACLDenied, Err: errors.New("target address is outside the allowlist")}
	}
	if !containsPrefix(p.AllowedCIDRs, value) {
		return &NetworkError{Code: ACLDenied, Err: errors.New("target address is outside the allowlist")}
	}
	return nil
}

func (p TargetPolicy) portAllowed(port int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	for _, blocked := range p.BlockedPorts {
		if blocked.contains(port) {
			return false
		}
	}
	if len(p.AllowedPorts) == 0 {
		return true
	}
	for _, allowed := range p.AllowedPorts {
		if allowed.contains(port) {
			return true
		}
	}
	return false
}

func parseTarget(raw string) (string, int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\r\n") {
		return "", 0, &NetworkError{Code: ACLDenied, Err: errors.New("target is empty or contains control characters")}
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return "", 0, &NetworkError{Code: ACLDenied, Err: errors.New("target URL is invalid")}
		}
		raw = u.Host
	}
	host, portText, err := net.SplitHostPort(raw)
	if err != nil {
		// A bare hostname is not a target: requiring an explicit port avoids
		// silently routing a request to a dangerous protocol default.
		return "", 0, &NetworkError{Code: ACLDenied, Err: errors.New("target must include host and port")}
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 || strings.TrimSpace(host) == "" {
		return "", 0, &NetworkError{Code: ACLDenied, Err: errors.New("target port is invalid")}
	}
	return strings.Trim(host, "[]"), port, nil
}

func containsPrefix(prefixes []netip.Prefix, address netip.Addr) bool {
	address = address.Unmap()
	for _, prefix := range prefixes {
		if prefix.IsValid() && prefix.Contains(address) {
			return true
		}
	}
	return false
}

func isMetadataAddress(address netip.Addr) bool {
	address = address.Unmap()
	return address == netip.MustParseAddr("169.254.169.254") || address.IsLinkLocalUnicast()
}

func isPrivateAddress(address netip.Addr) bool {
	address = address.Unmap()
	return address.IsPrivate() || address.IsLinkLocalUnicast() || address.IsUnspecified() || address.IsMulticast() || address.IsLoopback()
}

// ProxyConfig creates a standard HTTP transport without weakening TLS. Proxy
// credentials may be present in the URL at runtime, but the type deliberately
// has no String or JSON representation so callers cannot accidentally log it.
type ProxyConfig struct {
	URL          string
	NoProxy      []string
	TrustedCAPEM string
}

func (p ProxyConfig) Validate() error {
	if strings.TrimSpace(p.URL) == "" {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(p.URL))
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("proxy must use HTTP or HTTPS")
	}
	return nil
}

func (p ProxyConfig) ProxyFunc() (func(*http.Request) (*url.URL, error), error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.URL) == "" {
		return http.ProxyFromEnvironment, nil
	}
	proxyURL, _ := url.Parse(strings.TrimSpace(p.URL))
	noProxy := append([]string(nil), p.NoProxy...)
	return func(request *http.Request) (*url.URL, error) {
		if request != nil && proxyMatches(request.URL, noProxy) {
			return nil, nil
		}
		return proxyURL, nil
	}, nil
}

func NewHTTPTransport(proxyConfig ProxyConfig) (*http.Transport, error) {
	proxy, err := proxyConfig.ProxyFunc()
	if err != nil {
		return nil, err
	}
	rootCAs := (*x509.CertPool)(nil)
	if strings.TrimSpace(proxyConfig.TrustedCAPEM) != "" {
		rootCAs, err = x509.SystemCertPool()
		if err != nil || rootCAs == nil {
			rootCAs = x509.NewCertPool()
		}
		if !rootCAs.AppendCertsFromPEM([]byte(proxyConfig.TrustedCAPEM)) {
			return nil, errors.New("trusted CA bundle is invalid")
		}
	}
	return &http.Transport{Proxy: proxy, ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: rootCAs}}, nil
}

func proxyMatches(target *url.URL, entries []string) bool {
	if target == nil {
		return false
	}
	host := strings.ToLower(target.Hostname())
	for _, entry := range entries {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if strings.TrimPrefix(entry, ".") == host || strings.HasSuffix(host, "."+strings.TrimPrefix(entry, ".")) {
			return true
		}
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			if address, err := netip.ParseAddr(host); err == nil && prefix.Contains(address) {
				return true
			}
		}
	}
	return false
}

func CheckClockSkew(now, reference time.Time, max time.Duration) error {
	if max <= 0 {
		max = 5 * time.Minute
	}
	if now.IsZero() || reference.IsZero() || now.Sub(reference) > max || reference.Sub(now) > max {
		return &NetworkError{Code: ClockSkew, Err: errors.New("clock difference exceeds allowed skew")}
	}
	return nil
}

func ValidateRelayEndpoint(raw string) (url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "wss") {
		return url.URL{}, &NetworkError{Code: RelayUnavailable, Err: errors.New("relay endpoint must use HTTPS or WSS")}
	}
	if u.Port() != "" && u.Port() != "443" {
		return url.URL{}, &NetworkError{Code: RelayUnavailable, Err: errors.New("relay endpoint must use port 443")}
	}
	return *u, nil
}

func FormatTarget(target ResolvedTarget) string {
	if !target.Address.IsValid() {
		return ""
	}
	return net.JoinHostPort(target.Address.String(), strconv.Itoa(target.Port))
}
