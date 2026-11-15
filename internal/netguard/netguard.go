// Package netguard is the one place that decides which addresses the
// panel's own outbound requests may reach. Addresses come from users or
// administrators (webhooks, AI providers, MCP servers, chart repositories,
// probes, web tools), so the check runs on the resolved address at connect
// time: a DNS answer that changes after validation cannot slip past it.
package netguard

import (
	"errors"
	"net"
	"syscall"
	"time"
)

// ErrBlocked refuses a connection the guard does not allow.
var ErrBlocked = errors.New("destination address is not allowed")

var metadataAddresses = []net.IP{
	net.ParseIP("100.100.100.200"), // Alibaba Cloud metadata
	net.ParseIP("fd00:ec2::254"),   // AWS metadata over IPv6
}

var internalNets = func() []*net.IPNet {
	var nets []*net.IPNet
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "2001:db8::/32"} {
		_, network, _ := net.ParseCIDR(cidr)
		nets = append(nets, network)
	}
	return nets
}()

// Metadata reports addresses no panel request should reach whatever the
// setting: link-local (169.254.169.254, the cloud metadata service, lives
// there), the other metadata addresses, unspecified and multicast.
func Metadata(ip net.IP) bool {
	if ip == nil || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, address := range metadataAddresses {
		if ip.Equal(address) {
			return true
		}
	}
	return false
}

// Internal reports loopback, private (RFC 1918, ULA), carrier-grade NAT and
// reserved or documentation ranges: addresses that are not the public
// internet.
func Internal(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() {
		return true
	}
	for _, network := range internalNets {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// Allowed reports whether ip may be reached: never Metadata, and Internal
// only when allowInternal.
func Allowed(ip net.IP, allowInternal bool) bool {
	return !Metadata(ip) && (allowInternal || !Internal(ip))
}

// Control is a net.Dialer Control function that enforces Allowed on the
// address actually being dialed.
func Control(allowInternal bool) func(network, address string, raw syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if !Allowed(net.ParseIP(host), allowInternal) {
			return ErrBlocked
		}
		return nil
	}
}

// Dialer returns a dialer with Control set.
func Dialer(timeout time.Duration, allowInternal bool) *net.Dialer {
	return &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, Control: Control(allowInternal)}
}
