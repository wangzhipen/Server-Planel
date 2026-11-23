package web

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// TrustedProxyPolicy controls which peers may supply forwarded request
// metadata. The Go listener remains HTTP-only; a trusted reverse proxy may
// describe the external HTTPS scheme for cookie and browser transport state.
type TrustedProxyPolicy struct {
	prefixes []netip.Prefix
}

// ParseTrustedProxyPolicy parses a comma, semicolon, or newline separated
// allowlist of proxy IPs or CIDRs. An empty value intentionally trusts no
// proxy, which is the secure default for direct HTTP/WS deployments.
func ParseTrustedProxyPolicy(raw string) (TrustedProxyPolicy, error) {
	policy := TrustedProxyPolicy{}
	for _, entry := range strings.FieldsFunc(raw, func(value rune) bool {
		return value == ',' || value == ';' || value == '\n' || value == '\r'
	}) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			address, addressErr := netip.ParseAddr(entry)
			if addressErr != nil {
				return TrustedProxyPolicy{}, errors.New("trusted proxy must be an IP address or CIDR")
			}
			prefix = netip.PrefixFrom(address, address.BitLen())
		}
		policy.prefixes = append(policy.prefixes, prefix.Masked())
	}
	return policy, nil
}

// IsHTTPS reports the externally visible scheme. TLS terminated by the Go
// server is not required; only a directly observed TLS request or an
// X-Forwarded-Proto value from a configured proxy can enable HTTPS state.
func (p TrustedProxyPolicy) IsHTTPS(request *http.Request) bool {
	if request != nil && request.TLS != nil {
		return true
	}
	if !p.trusted(request) {
		return false
	}
	values := strings.Split(request.Header.Get("X-Forwarded-Proto"), ",")
	if len(values) == 0 || strings.TrimSpace(values[0]) == "" {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(values[0]), "https")
}

func (p TrustedProxyPolicy) trusted(request *http.Request) bool {
	if len(p.prefixes) == 0 || request == nil {
		return false
	}
	remote := strings.TrimSpace(request.RemoteAddr)
	if host, _, err := net.SplitHostPort(remote); err == nil {
		remote = host
	}
	address, err := netip.ParseAddr(remote)
	if err != nil {
		return false
	}
	for _, prefix := range p.prefixes {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

func (p TrustedProxyPolicy) containsAddr(address netip.Addr) bool {
	for _, prefix := range p.prefixes {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

// ClientAddress returns the right-most untrusted client address from
// X-Forwarded-For only when the immediate peer is trusted. Walking from right
// to left skips trusted reverse proxies and prevents spoofed left-most headers
// from bypassing IP allowlists and rate limiters.
func (p TrustedProxyPolicy) ClientAddress(request *http.Request) string {
	if p.trusted(request) {
		parts := strings.Split(request.Header.Get("X-Forwarded-For"), ",")
		var fallback string
		for i := len(parts) - 1; i >= 0; i-- {
			value := strings.TrimSpace(parts[i])
			address, err := netip.ParseAddr(value)
			if err != nil {
				continue
			}
			fallback = address.String()
			if !p.containsAddr(address) {
				return address.String()
			}
		}
		if fallback != "" {
			return fallback
		}
	}
	return observedRemoteAddress(request)
}
