package main

import (
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"
)

// Which addresses the AI browser opens (DA2, decision D5): this computer,
// the local network, the panel's workspace previews (through the client's
// preview relay) and outside sites the person allowed for this run of the
// client. Every page the browser loads — typed, clicked or redirected — is
// held to the same rule.

var errAIBrowserAddress = errors.New("the AI browser only opens http and https addresses")

// aiBrowserSites are outside hosts the person allowed while the client runs.
var aiBrowserSites = struct {
	sync.Mutex
	hosts map[string]bool
}{hosts: map[string]bool{}}

func allowAIBrowserSite(host string) {
	aiBrowserSites.Lock()
	aiBrowserSites.hosts[strings.ToLower(host)] = true
	aiBrowserSites.Unlock()
}

func aiBrowserSiteAllowed(host string) bool {
	aiBrowserSites.Lock()
	defer aiBrowserSites.Unlock()
	return aiBrowserSites.hosts[strings.ToLower(host)]
}

// privateNets are the local network's ranges (and the CGNAT range VPNs
// such as Tailscale use).
var privateNets = func() []*net.IPNet {
	var out []*net.IPNet
	for _, cidr := range []string{"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "::1/128", "fc00::/7", "fe80::/10"} {
		_, network, _ := net.ParseCIDR(cidr)
		out = append(out, network)
	}
	return out
}()

// localAddress: this computer or the local network.
func localAddress(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	for _, suffix := range []string{".local", ".lan", ".test", ".internal", ".home.arpa"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return false
	}
	for _, network := range privateNets {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// loopbackName: this computer itself.
func loopbackName(host string) bool {
	host = strings.TrimRight(strings.ToLower(strings.Trim(host, "[]")), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func safePreviewPath(cleanPath, rawPath string) bool {
	if strings.Contains(cleanPath, "..") || strings.Contains(rawPath, "..") || strings.Contains(cleanPath, `\`) || strings.Contains(rawPath, `\`) {
		return false
	}
	if strings.Contains(strings.ToLower(rawPath), "%2e") || strings.Contains(strings.ToLower(rawPath), "%5c") {
		return false
	}
	return strings.HasPrefix(cleanPath, "/ai-preview/")
}

// aiBrowserTarget resolves an address the assistant asked for: a preview
// path goes to the relay; a bare host gets http://.
func aiBrowserTarget(raw, relay string) (*url.URL, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, errors.New("no address")
	}
	if strings.HasPrefix(value, "/ai-preview/") {
		if relay == "" {
			return nil, errors.New("previews need a connected panel")
		}
		value = strings.TrimRight(relay, "/") + value
	} else if !strings.Contains(value, "://") {
		value = "http://" + value
	}
	target, err := url.Parse(value)
	if err != nil || target.Host == "" {
		return nil, errors.New("not an address: " + clipHead(raw, 120))
	}
	if target.Scheme != "http" && target.Scheme != "https" {
		return nil, errAIBrowserAddress
	}
	target.User = nil
	return target, nil
}

// aiBrowserVerdict says whether the browser may load an address: "local",
// "preview", "site" (an outside site already allowed) or "" (it may not).
// The relay serves only previews; the client's own gateways are never
// opened (their pages carry a panel session).
func aiBrowserVerdict(target *url.URL, relayHost string, gatewayPorts map[string]bool) string {
	if target == nil || (target.Scheme != "http" && target.Scheme != "https") {
		return ""
	}
	host := strings.ToLower(target.Host)
	if loopbackName(target.Hostname()) && gatewayPorts[target.Port()] && host != strings.ToLower(relayHost) {
		return ""
	}
	if relayHost != "" && host == strings.ToLower(relayHost) {
		if safePreviewPath(target.Path, target.RawPath) {
			return "preview"
		}
		return ""
	}
	if localAddress(target.Hostname()) {
		return "local"
	}
	if aiBrowserSiteAllowed(target.Hostname()) {
		return "site"
	}
	return ""
}
