//go:build windows

package main

import (
	"archive/zip"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// A diagnostics file is made to be handed to someone else, so it says what the
// client saw without saying whose servers they are: logs lose addresses and
// anything secret-shaped, and neither the settings file nor a login goes in.

var diagnosticLogs = []string{"desktop.log", "desktop.log.1", "crash.log", "crash.log.1"}

var (
	secretPairs = regexp.MustCompile(`(?i)\b(password|passwd|pwd|token|secret|api[_-]?key|apikey|authorization|cookie|session|ticket|key)(["']?\s*[=:]\s*["']?)(?:(?:bearer|basic)\s+)?[^\s"'&,;]+`)
	longHex     = regexp.MustCompile(`\b[A-Fa-f0-9]{32,}\b`)
	longTokens  = regexp.MustCompile(`\b[A-Za-z0-9+/_-]{40,}={0,2}`)
	urlHosts    = regexp.MustCompile(`(?i)\b(https?|wss?)://[^\s/"'<>]+`)
	ipv4s       = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	userPaths   = regexp.MustCompile(`(?i)\b([A-Z]:\\Users\\)[^\\\s"']+`)
)

// redactLog takes out what shouldn't leave this computer. Panel addresses become
// names first, so the log can still say which panel a line was about.
func redactLog(text string, names map[string]string) string {
	for address, name := range names {
		text = strings.ReplaceAll(text, address, name)
	}
	text = userPaths.ReplaceAllString(text, "${1}[user]")
	text = secretPairs.ReplaceAllString(text, "${1}${2}[removed]")
	text = urlHosts.ReplaceAllString(text, "${1}://[host]")
	text = ipv4s.ReplaceAllStringFunc(text, func(ip string) string {
		if strings.HasPrefix(ip, "127.") {
			return ip
		}
		return "[ip]"
	})
	text = longHex.ReplaceAllString(text, "[removed]")
	// A token mixes cases and digits; a source path in a stack trace doesn't.
	return longTokens.ReplaceAllStringFunc(text, func(token string) string {
		if strings.ContainsAny(token, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") && strings.ContainsAny(token, "abcdefghijklmnopqrstuvwxyz") && strings.ContainsAny(token, "0123456789") {
			return "[removed]"
		}
		return token
	})
}

// addressKind says what kind of address it was, which is what troubleshooting
// needs from it.
func addressKind(origin string) string {
	parsed, err := url.Parse(origin)
	if err != nil {
		return "unknown"
	}
	kind := "public"
	if ip := net.ParseIP(parsed.Hostname()); ip != nil {
		if ip.IsLoopback() {
			kind = "loopback"
		} else if ip.IsPrivate() || ip.IsLinkLocalUnicast() {
			kind = "private"
		}
	} else {
		kind = "name"
	}
	return parsed.Scheme + ", " + kind
}

// diagnosticsAddress is one address in the summary, reached for real.
type diagnosticsAddress struct {
	name, origin, pin string
	active            bool
}

type diagnosticsPanel struct {
	name      string
	addresses []diagnosticsAddress
}

// describeAddress asks the address the way connecting does.
func describeAddress(address diagnosticsAddress) string {
	started := time.Now()
	code, _ := probePanel(address.origin, address.pin)
	result := code
	if result == "" {
		result = "answers"
	}
	line := fmt.Sprintf("  %s (%s): %s, %d ms", address.name, addressKind(address.origin), result, time.Since(started).Milliseconds())
	if address.pin != "" {
		line += ", pinned certificate"
	}
	if address.active {
		line += ", in use"
	}
	return line
}

// panelVersionLine is the version the panel reports on its unauthenticated health check.
func panelVersionLine(address diagnosticsAddress) string {
	transport := newPanelTransport(address.pin)
	defer transport.CloseIdleConnections()
	request, err := http.NewRequest(http.MethodGet, address.origin+"/health", nil)
	if err != nil {
		return ""
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		return ""
	}
	defer response.Body.Close()
	return fmt.Sprintf("  panel version %s, api %s", response.Header.Get("X-Serverpanel-Version"), response.Header.Get("X-Api-Version"))
}

// proxyKind says how the panel is reached without naming the proxy.
func proxyKind(setting string) string {
	switch setting {
	case "":
		return "none"
	case "system":
		if server, _ := windowsProxy(); server != "" {
			return "system (Windows has one set)"
		}
		return "system (Windows has none set)"
	}
	if parsed, err := url.Parse(setting); err == nil {
		return parsed.Scheme + " proxy"
	}
	return "set"
}

func diagnosticsFileName(now time.Time) string {
	return "ServerPanel-diagnostics-" + now.Format("20060102-150405") + ".zip"
}

// writeDiagnostics writes the file. Logs still being written are read as they are.
func writeDiagnostics(dest, summary string, names map[string]string) error {
	temporary := dest + ".tmp"
	file, err := os.OpenFile(temporary, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(temporary)
	archive := zip.NewWriter(file)
	add := func(name, content string) error {
		entry, err := archive.Create(name)
		if err != nil {
			return err
		}
		_, err = entry.Write([]byte(content))
		return err
	}
	err = add("summary.txt", summary)
	for _, name := range diagnosticLogs {
		if err != nil {
			break
		}
		raw, readErr := os.ReadFile(filepath.Join(dataDir(), name))
		if readErr != nil {
			continue
		}
		err = add(name, redactLog(string(raw), names))
	}
	if closeErr := archive.Close(); err == nil {
		err = closeErr
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temporary, dest)
}

func windowsVersion() string {
	info := windows.RtlGetVersion()
	return fmt.Sprintf("%d.%d.%d", info.MajorVersion, info.MinorVersion, info.BuildNumber)
}

// exportDiagnostics asks where to save, then gathers and writes in the background:
// asking a panel that doesn't answer takes seconds.
func (a *App) exportDiagnostics(w *Window) {
	reply := func(ok bool) { w.emit(map[string]any{"t": "diagnostics", "ok": ok}) }
	dest, chosen := a.askSavePath(w, diagnosticsFileName(time.Now()))
	if !chosen {
		w.emit(map[string]any{"t": "diagnostics", "cancelled": true})
		return
	}
	collect := a.diagnosticsCollector()
	go func() {
		summary, names := collect()
		err := writeDiagnostics(dest, summary, names)
		ui(func() {
			if err != nil {
				logf("diagnostics: %v", err)
				reply(false)
				return
			}
			a.lastDiagnostics = dest
			reply(true)
		})
	}()
}

// diagnosticsCollector reads the client's state now (on the UI thread) and
// returns what gathers the summary in the background: asking a panel that
// doesn't answer takes seconds.
func (a *App) diagnosticsCollector() func() (string, map[string]string) {
	webview, _ := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	var lines strings.Builder
	fmt.Fprintf(&lines, "Server Panel %s (build %s)\nWindows %s, %s\nWebView2 %s\nCreated %s\n", displayVersion(), Version, windowsVersion(), runtime.GOARCH, webview, time.Now().Format(time.RFC3339))
	fmt.Fprintf(&lines, "Language %s, zoom %.2f, update channel %s, windows open %d\nUpdate state %v\nProxy %s\n", a.config.Lang, a.config.Zoom, channelName(a.config.UpdateChannel), len(a.order), a.updater.status()["state"], proxyKind(a.config.Proxy))
	names := map[string]string{}
	panels := []diagnosticsPanel{}
	for panelIndex, panel := range a.config.Panels {
		entry := diagnosticsPanel{name: fmt.Sprintf("panel-%d", panelIndex+1)}
		for addressIndex, address := range panel.addressList() {
			name := fmt.Sprintf("%s-address-%d", entry.name, addressIndex+1)
			names[address.URL] = name
			names[strings.TrimPrefix(strings.TrimPrefix(address.URL, "https://"), "http://")] = name
			entry.addresses = append(entry.addresses, diagnosticsAddress{name: name, origin: address.URL, pin: address.CertPin, active: address.URL == panel.URL})
		}
		panels = append(panels, entry)
	}
	summary := lines.String()
	return func() (string, map[string]string) {
		var out strings.Builder
		out.WriteString(summary)
		for _, panel := range panels {
			out.WriteString("\n" + panel.name + "\n")
			for _, address := range panel.addresses {
				out.WriteString(describeAddress(address) + "\n")
				if address.active {
					if version := panelVersionLine(address); version != "" {
						out.WriteString(version + "\n")
					}
				}
			}
		}
		return out.String(), names
	}
}

// revealDiagnostics shows the file in Explorer: only the one this program just wrote.
func (a *App) revealDiagnostics() {
	if a.lastDiagnostics != "" {
		revealFile(a.lastDiagnostics)
	}
}

// serveDiagnostics answers GET /__local/diagnostics with the same redacted
// zip the export writes, for the page to upload to this panel.
func (g *Gateway) serveDiagnostics(writer http.ResponseWriter) {
	summary, names := g.diagnostics()
	file, err := os.CreateTemp("", "sp-diagnostics-*.zip")
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	path := file.Name()
	file.Close()
	defer os.Remove(path)
	if err := writeDiagnostics(path, summary, names); err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/zip")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Client-Version", Version)
	_, _ = writer.Write(data)
}
