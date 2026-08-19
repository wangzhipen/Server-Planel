package web

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// TrustedProxyPolicy controls which peers may supply forwarded request
// metadata. Direct callers can never make a request appear HTTPS by sending
// X-Forwarded-Proto themselves.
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

// IsHTTPS reports the external request scheme. It accepts forwarded protocol
// data only from the configured proxy allowlist. Go still serves HTTP/WS and
// does not load or manage TLS certificates itself.
func (p TrustedProxyPolicy) IsHTTPS(request *http.Request) bool {
	if request != nil && request.TLS != nil {
		return true
	}
	if !p.trusted(request) {
		return false
	}
	for _, value := range strings.Split(request.Header.Get("X-Forwarded-Proto"), ",") {
		if strings.EqualFold(strings.TrimSpace(value), "https") {
			return true
		}
		if strings.TrimSpace(value) != "" {
			return false
		}
	}
	return false
}

// ClientAddress returns the left-most client address from X-Forwarded-For
// only when the immediate peer is trusted. This keeps Agent enrollment audit
// metadata useful without accepting caller-controlled headers from the public
// network.
func (p TrustedProxyPolicy) ClientAddress(request *http.Request) string {
	if p.trusted(request) {
		for _, value := range strings.Split(request.Header.Get("X-Forwarded-For"), ",") {
			value = strings.TrimSpace(value)
			if address, err := netip.ParseAddr(value); err == nil {
				return address.String()
			}
		}
	}
	return observedRemoteAddress(request)
}
