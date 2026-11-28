//go:build windows

package main

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// How the lab reaches download sources. Two routes are tried side by side:
//
//   - the computer's own: the proxy in the environment, else the one Windows
//     is set to (what a browser uses);
//   - around the proxy, when a proxy tool's virtual adapter (a TUN, as Clash
//     and sing-box make) is up: straight out of the physical adapter, with a
//     public DNS server asked the same way. A TUN in global mode sends mirrors
//     in China abroad and back, or breaks them outright, which made image
//     downloads slow and fail (2026-11-28).
//
// Whichever answers faster for a source is used for it.

// labDirectPrefix marks a source fetched around the proxy.
const labDirectPrefix = "direct:"

func plainSource(candidate string) string { return strings.TrimPrefix(candidate, labDirectPrefix) }

// labProxy is the computer's proxy for one request.
func labProxy(request *http.Request) (*url.URL, error) {
	if proxy, err := http.ProxyFromEnvironment(request); proxy != nil || err != nil {
		return proxy, err
	}
	server, bypass := windowsProxy()
	return pickWindowsProxy(server, bypass, request.URL), nil
}

var (
	tunAdapterName   = regexp.MustCompile(`(?i)meta|clash|mihomo|wintun|sing-?box|v2ray|xray|nekoray|hiddify|tun`)
	otherAdapterName = regexp.MustCompile(`(?i)vmware|virtualbox|vethernet|hyper-v|bluetooth|蓝牙|loopback|npcap|zerotier|tailscale|wireguard|vpn|tap`)
	physicalPrefer   = regexp.MustCompile(`(?i)wlan|wi-?fi|ethernet|以太网|本地连接`)
	fakeIPNet        = &net.IPNet{IP: net.IPv4(198, 18, 0, 0), Mask: net.CIDRMask(15, 32)}
)

type labAdapter struct {
	name string
	ips  []net.IP
}

// labAdapters lists the up adapters and their IPv4 addresses.
func labAdapters() []labAdapter {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []labAdapter
	for _, adapter := range interfaces {
		if adapter.Flags&net.FlagUp == 0 || adapter.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := adapter.Addrs()
		var ips []net.IP
		for _, address := range addresses {
			if network, ok := address.(*net.IPNet); ok {
				if ip := network.IP.To4(); ip != nil && !ip.IsLinkLocalUnicast() {
					ips = append(ips, ip)
				}
			}
		}
		if len(ips) > 0 {
			out = append(out, labAdapter{name: adapter.Name, ips: ips})
		}
	}
	return out
}

func isTunAdapter(adapter labAdapter) bool {
	for _, ip := range adapter.ips {
		if fakeIPNet.Contains(ip) {
			return true
		}
	}
	return tunAdapterName.MatchString(adapter.name) && !otherAdapterName.MatchString(adapter.name)
}

// directAddress picks the physical adapter's address to leave by when a proxy
// TUN is up; "" when there is none or no TUN.
func directAddress(adapters []labAdapter) (tun string, address net.IP) {
	var candidates []labAdapter
	for _, adapter := range adapters {
		if isTunAdapter(adapter) {
			if tun == "" {
				tun = adapter.name
			}
			continue
		}
		if otherAdapterName.MatchString(adapter.name) {
			continue
		}
		candidates = append(candidates, adapter)
	}
	if tun == "" || len(candidates) == 0 {
		return tun, nil
	}
	for _, adapter := range candidates {
		if physicalPrefer.MatchString(adapter.name) {
			return tun, adapter.ips[0]
		}
	}
	return tun, candidates[0].ips[0]
}

var (
	labRouteMu     sync.Mutex
	labRouteAt     time.Time
	labRouteTun    string
	labRouteDirect net.IP
)

// labRoute is the proxy TUN that is up and the address to go around it from,
// looked at again every half minute.
func labRoute() (tun string, direct net.IP) {
	labRouteMu.Lock()
	defer labRouteMu.Unlock()
	if time.Since(labRouteAt) > 30*time.Second {
		labRouteAt = time.Now()
		labRouteTun, labRouteDirect = directAddress(labAdapters())
	}
	return labRouteTun, labRouteDirect
}

// labDirectDNS are public resolvers in China, asked from the physical adapter
// when the system's answer is a proxy's fake address.
var labDirectDNS = []string{"223.5.5.5:53", "119.29.29.29:53"}

// directClient leaves by local and skips every proxy.
func directClient(local net.IP, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{LocalAddr: &net.TCPAddr{IP: local}, Timeout: 15 * time.Second}
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var lastErr error
		for _, server := range labDirectDNS {
			udp := &net.Dialer{LocalAddr: &net.UDPAddr{IP: local}, Timeout: 5 * time.Second}
			connection, err := udp.DialContext(ctx, "udp", server)
			if err == nil {
				return connection, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if net.ParseIP(host) == nil {
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
			if err != nil || len(ips) == 0 || fakeIPNet.Contains(ips[0]) {
				if ips, err = resolver.LookupIP(ctx, "ip4", host); err != nil {
					return nil, err
				}
			}
			host = ips[0].String()
		}
		return dialer.DialContext(ctx, "tcp4", net.JoinHostPort(host, port))
	}
	return &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: nil, DialContext: dial, ResponseHeaderTimeout: 20 * time.Second, TLSHandshakeTimeout: 15 * time.Second}}
}

// labClientFor is the client a candidate source is fetched with.
func labClientFor(candidate string, timeout time.Duration) *http.Client {
	if strings.HasPrefix(candidate, labDirectPrefix) {
		if _, direct := labRoute(); direct != nil {
			return directClient(direct, timeout)
		}
	}
	return labHTTP(timeout)
}

// labCandidates are the sources, each also around the proxy when a TUN is up.
func labCandidates(sources []string) []string {
	if _, direct := labRoute(); direct == nil {
		return sources
	}
	out := make([]string, 0, len(sources)*2)
	for _, source := range sources {
		out = append(out, source)
		if !isLocalSource(source) {
			out = append(out, labDirectPrefix+source)
		}
	}
	return out
}

// isLocalSource: the client's own gateway and addresses on this network are
// not behind the proxy's TUN.
func isLocalSource(source string) bool {
	parsed, err := url.Parse(source)
	if err != nil {
		return true
	}
	host := parsed.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast())
}
