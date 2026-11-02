//go:build windows

package main

import (
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows/registry"
)

// The panel is reached directly unless the person chooses a proxy: the system
// proxy is often a local tool that would slow every request down. "system"
// follows Windows' own setting, and a URL names one proxy for the panel.

var proxySetting atomic.Value // string

func setProxySetting(setting string) { proxySetting.Store(setting) }

func currentProxySetting() string {
	setting, _ := proxySetting.Load().(string)
	return setting
}

// validProxySetting accepts what the settings page offers. A proxy that needs a
// password is refused: the client's settings never hold a credential.
func validProxySetting(setting string) bool {
	if setting == "" || setting == "system" {
		return true
	}
	parsed, err := url.Parse(setting)
	return err == nil && parsed.User == nil && parsed.Host != "" && (parsed.Path == "" || parsed.Path == "/") && parsed.RawQuery == "" &&
		(parsed.Scheme == "http" || parsed.Scheme == "https" || parsed.Scheme == "socks5")
}

// panelProxy is the proxy for one request to a panel, or nil to go directly.
func panelProxy(request *http.Request) (*url.URL, error) {
	switch setting := currentProxySetting(); setting {
	case "":
		return nil, nil
	case "system":
		server, bypass := windowsProxy()
		return pickWindowsProxy(server, bypass, request.URL), nil
	default:
		return url.Parse(setting)
	}
}

var (
	windowsProxyMu     sync.Mutex
	windowsProxyServer string
	windowsProxyBypass string
	windowsProxyRead   time.Time
)

// windowsProxy is the proxy Windows is set to, read again every half minute so
// a change there is followed without a restart.
func windowsProxy() (server, bypass string) {
	windowsProxyMu.Lock()
	defer windowsProxyMu.Unlock()
	if time.Since(windowsProxyRead) < 30*time.Second {
		return windowsProxyServer, windowsProxyBypass
	}
	windowsProxyRead = time.Now()
	windowsProxyServer, windowsProxyBypass = "", ""
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return "", ""
	}
	defer key.Close()
	if enabled, _, err := key.GetIntegerValue("ProxyEnable"); err != nil || enabled == 0 {
		return "", ""
	}
	windowsProxyServer, _, _ = key.GetStringValue("ProxyServer")
	windowsProxyBypass, _, _ = key.GetStringValue("ProxyOverride")
	return windowsProxyServer, windowsProxyBypass
}

// pickWindowsProxy reads Windows' proxy setting for one address: "host:port" for
// everything, or "http=host:port;https=host:port;socks=host:port" by scheme. The
// bypass list holds wildcards and <local> for names without a dot.
func pickWindowsProxy(server, bypass string, target *url.URL) *url.URL {
	if server == "" || target == nil {
		return nil
	}
	host := strings.ToLower(target.Hostname())
	if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return nil
	}
	for _, rule := range strings.Split(bypass, ";") {
		rule = strings.ToLower(strings.TrimSpace(rule))
		if rule == "<local>" && !strings.Contains(host, ".") && !strings.Contains(host, ":") {
			return nil
		}
		if matched, _ := path.Match(rule, host); rule != "" && matched {
			return nil
		}
	}
	if !strings.Contains(server, "=") {
		return proxyURL("http", server)
	}
	byScheme := map[string]string{}
	for _, part := range strings.Split(server, ";") {
		if scheme, address, ok := strings.Cut(strings.TrimSpace(part), "="); ok {
			byScheme[strings.ToLower(scheme)] = address
		}
	}
	scheme := "http"
	if target.Scheme == "https" || target.Scheme == "wss" {
		scheme = "https"
	}
	if address := byScheme[scheme]; address != "" {
		return proxyURL("http", address)
	}
	if address := byScheme["socks"]; address != "" {
		return proxyURL("socks5", address)
	}
	return nil
}

func proxyURL(scheme, address string) *url.URL {
	if strings.Contains(address, "://") {
		parsed, err := url.Parse(address)
		if err != nil || parsed.Host == "" {
			return nil
		}
		return parsed
	}
	return &url.URL{Scheme: scheme, Host: address}
}
