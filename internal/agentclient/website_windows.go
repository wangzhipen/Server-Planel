//go:build windows

package agentclient

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"golang.org/x/sys/windows"
)

// Websites on Windows run on the official nginx for Windows, which the Agent
// installs under ProgramData and supervises (nginx has no Windows service of
// its own). The layout and the generated server blocks match the Linux
// module, so the website page, its list and its forms are the same on both.
//
//	%ProgramData%\ServerPanel\nginx\nginx.exe
//	                              \conf\nginx.conf           (panel-managed)
//	                              \conf\conf.d\server-panel-<slug>.conf[.disabled]
//	                              \conf\server-panel.d\<slug>\*.conf   (per-site extras)
//	                              \logs\<slug>.access.log / .error.log

const (
	windowsNginxVersion = "1.26.3"
	// Official SHA-256 of https://nginx.org/download/nginx-1.26.3.zip
	windowsNginxSHA256 = "f3e5959c03f25583a2335449f2818928d888236f651789c2e820f24b7f82a4e8"
)

var (
	windowsNginxMu     sync.Mutex
	windowsNginxURL    = "https://nginx.org/download/nginx-" + windowsNginxVersion + ".zip"
	nginxServerName    = regexp.MustCompile(`(?m)^\s*server_name\s+([^;]+);`)
	nginxListen        = regexp.MustCompile(`(?m)^\s*listen\s+(\d+)`)
	nginxRoot          = regexp.MustCompile(`(?m)^\s*root\s+([^;]+);`)
	nginxProxyPass     = regexp.MustCompile(`proxy_pass\s+([^;]+);`)
	windowsSiteRootPat = regexp.MustCompile(`^[A-Za-z]:/[A-Za-z0-9._\-/]+$`)
)

func windowsNginxDir() string {
	return filepath.Join(os.Getenv("ProgramData"), "ServerPanel", "nginx")
}

// nginxPrefix is the -p argument: forward slashes and a trailing slash.
func nginxPrefix() string { return filepath.ToSlash(windowsNginxDir()) + "/" }

func windowsNginxExe() string { return filepath.Join(windowsNginxDir(), "nginx.exe") }

func windowsSiteFile(slug string) string {
	return filepath.Join(windowsNginxDir(), "conf", "conf.d", "server-panel-"+slug+".conf")
}

// windowsSiteRoot maps the website module's roots to this host: drive paths
// stay, and the Linux defaults (/var/www/..., /opt/server-panel/www/...) land
// under <SystemDrive>\www.
func windowsSiteRoot(root string) (string, error) {
	root = strings.TrimSpace(strings.ReplaceAll(root, `\`, "/"))
	drive := strings.TrimSuffix(os.Getenv("SystemDrive"), `\`)
	if drive == "" {
		drive = "C:"
	}
	for _, prefix := range []string{"/var/www/", "/opt/server-panel/www/"} {
		if rest, ok := strings.CutPrefix(root, prefix); ok && rest != "" {
			root = drive + "/www/" + rest
		}
	}
	if !windowsSiteRootPat.MatchString(root) || strings.Contains(root, "..") {
		return "", errors.New("website root must be a drive path such as C:/www/example.com")
	}
	return strings.TrimRight(root, "/"), nil
}

func windowsWebsiteOperation(request protocol.OperationRequest) (string, error) {
	windowsNginxMu.Lock()
	defer windowsNginxMu.Unlock()
	action := strings.ToLower(strings.TrimSpace(request.Action))
	domain := strings.ToLower(strings.TrimSpace(request.Domain))
	slug := strings.ReplaceAll(domain, ".", "-")
	installed := fileExists(windowsNginxExe())
	switch action {
	case "list":
		return windowsWebsiteList(), nil
	case "install":
		return installWindowsNginx()
	}
	if !installed {
		return "", errors.New("nginx is not installed; install it from the website page first")
	}
	switch action {
	case "status":
		return windowsNginx("-t")
	case "access_logs", "error_logs":
		kind := strings.TrimSuffix(action, "_logs")
		for _, name := range []string{slug + "." + kind + ".log", kind + ".log"} {
			if slug == "" && name != kind+".log" {
				continue
			}
			if text, err := tailLog(filepath.Join(windowsNginxDir(), "logs", name), 100); err == nil {
				return text, nil
			}
		}
		return "", nil
	case "config":
		file := windowsSiteFile(slug)
		content, err := os.ReadFile(file)
		if err != nil {
			content, err = os.ReadFile(file + ".disabled")
		}
		if err != nil {
			return "", errors.New("website config not found")
		}
		return string(content), nil
	case "ssl_status":
		return "", nil
	case "create", "update":
		if file := windowsSiteFile(slug); action == "create" && (fileExists(file) || fileExists(file+".disabled")) {
			// The panel matches this text to tell the user to edit the site.
			return "", errors.New("website already exists; edit it instead")
		}
		return writeWindowsSite(request, domain, slug)
	case "enable", "disable":
		file := windowsSiteFile(slug)
		from, to := file+".disabled", file
		if action == "disable" {
			from, to = file, file+".disabled"
		}
		if fileExists(to) && !fileExists(from) {
			return "", reloadWindowsNginx() // already in that state
		}
		if fileExists(to) {
			return "", errors.New("conflicting enabled and disabled website configs")
		}
		if err := os.Rename(from, to); err != nil {
			return "", errors.New("website config not found")
		}
		if output, err := windowsNginx("-t"); err != nil {
			_ = os.Rename(to, from)
			return output, errors.New("nginx rejected the configuration: " + lastLine(output))
		}
		return "", reloadWindowsNginx()
	case "delete":
		file := windowsSiteFile(slug)
		removed := false
		for _, candidate := range []string{file, file + ".disabled"} {
			if fileExists(candidate) {
				if err := os.Remove(candidate); err != nil {
					return "", err
				}
				removed = true
			}
		}
		_ = os.RemoveAll(filepath.Join(windowsNginxDir(), "conf", "server-panel.d", slug))
		if !removed {
			return "", nil
		}
		return "", reloadWindowsNginx()
	}
	return "", errOperationInvalid
}

// windowsWebsiteList prints the same rows as the Linux list script, plus an
// "iis" row when IIS (which usually holds port 80) is running.
func windowsWebsiteList() string {
	var rows []string
	matches, _ := filepath.Glob(filepath.Join(windowsNginxDir(), "conf", "conf.d", "server-panel-*.conf*"))
	sort.Strings(matches)
	for _, file := range matches {
		name := filepath.Base(file)
		enabled := "1"
		if strings.HasSuffix(name, ".disabled") {
			enabled = "0"
		} else if !strings.HasSuffix(name, ".conf") {
			continue
		}
		content, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		text := string(content)
		field := func(pattern *regexp.Regexp) string {
			if match := pattern.FindStringSubmatch(text); match != nil {
				return strings.TrimSpace(match[1])
			}
			return ""
		}
		rows = append(rows, strings.Join([]string{"site", field(nginxServerName), enabled, field(nginxListen), field(nginxRoot), field(nginxProxyPass), name}, "\t"))
	}
	state := "inactive"
	if windowsNginxRunning() {
		state = "active"
	}
	installed := "missing"
	if fileExists(windowsNginxExe()) {
		installed = "installed"
	}
	rows = append(rows, "nginx\t"+installed+"\t"+state+"\t")
	if windowsServiceRunning("W3SVC") {
		rows = append(rows, "iis\trunning")
	}
	return strings.Join(rows, "\n") + "\n"
}

func writeWindowsSite(request protocol.OperationRequest, domain, slug string) (string, error) {
	port := request.Port
	if port == 0 {
		port = 80
	}
	root := ""
	if request.Proxy == "" {
		mapped, err := windowsSiteRoot(request.Root)
		if err != nil {
			return "", err
		}
		root = mapped
		if err := os.MkdirAll(filepath.FromSlash(root), 0o755); err != nil {
			return "", fmt.Errorf("create the website root: %w", err)
		}
		index := filepath.Join(filepath.FromSlash(root), "index.html")
		if !fileExists(index) {
			page := "<!doctype html><meta charset=utf-8><title>" + domain + "</title><h1>" + domain + "</h1><p>Site created by Server Panel.</p>\n"
			_ = os.WriteFile(index, []byte(page), 0o644)
		}
	}
	extras := filepath.Join(windowsNginxDir(), "conf", "server-panel.d", slug)
	if err := os.MkdirAll(extras, 0o755); err != nil {
		return "", err
	}
	// nginx for Windows fails on an include glob that matches nothing.
	placeholder := filepath.Join(extras, "00-panel.conf")
	if !fileExists(placeholder) {
		_ = os.WriteFile(placeholder, []byte("# Per-site settings managed by Server Panel.\n"), 0o644)
	}
	content := "server {\n    listen " + strconv.Itoa(port) + ";\n    server_name " + domain + ";\n" +
		"    access_log logs/" + slug + ".access.log;\n    error_log logs/" + slug + ".error.log;\n" +
		"    include server-panel.d/" + slug + "/*.conf;\n"
	if request.Proxy != "" {
		content += "    location / { proxy_pass " + request.Proxy + "; proxy_set_header Host $host; proxy_set_header X-Real-IP $remote_addr; }\n"
	} else {
		content += "    root " + root + ";\n    index index.html;\n"
	}
	content += "}\n"
	file := windowsSiteFile(slug)
	target := file
	if !fileExists(file) && fileExists(file+".disabled") {
		target = file + ".disabled" // editing a disabled site keeps it disabled
	}
	previous, readErr := os.ReadFile(target)
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		return "", err
	}
	rollback := func() {
		if readErr == nil {
			_ = os.WriteFile(target, previous, 0o644)
		} else {
			_ = os.Remove(target)
		}
	}
	if output, err := windowsNginx("-t"); err != nil {
		rollback()
		return output, errors.New("nginx rejected the configuration: " + lastLine(output))
	}
	if err := reloadWindowsNginx(); err != nil {
		rollback()
		_ = reloadWindowsNginx()
		return "", err
	}
	return "site saved", nil
}

// windowsNginx runs nginx.exe with the panel prefix and returns its output.
func windowsNginx(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, windowsNginxExe(), append([]string{"-p", nginxPrefix()}, args...)...)
	cmd.Dir = windowsNginxDir()
	output, err := cmd.CombinedOutput()
	return string(output), err
}

// reloadWindowsNginx reloads a running nginx or starts it.
func reloadWindowsNginx() error {
	if windowsNginxRunning() {
		if output, err := windowsNginx("-s", "reload"); err != nil {
			return errors.New("nginx reload failed: " + lastLine(output))
		}
		return nil
	}
	return startWindowsNginx()
}

func startWindowsNginx() error {
	cmd := exec.Command(windowsNginxExe(), "-p", nginxPrefix())
	cmd.Dir = windowsNginxDir()
	const detachedProcess, newProcessGroup = 0x00000008, 0x00000200
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | newProcessGroup, HideWindow: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start nginx: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
		// The master exited at once: usually a port held by IIS or another
		// web server.
		text, _ := tailLog(filepath.Join(windowsNginxDir(), "logs", "error.log"), 3)
		return errors.New("nginx stopped right after starting: " + lastLine(text))
	case <-time.After(1500 * time.Millisecond):
		go func() { <-done }()
		return nil
	}
}

// windowsNginxRunning checks the master recorded in logs\nginx.pid.
func windowsNginxRunning() bool {
	raw, err := os.ReadFile(filepath.Join(windowsNginxDir(), "logs", "nginx.pid"))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if windows.GetExitCodeProcess(handle, &code) != nil || code != 259 { // STILL_ACTIVE
		return false
	}
	buffer := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buffer))
	if windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size) != nil {
		return false
	}
	return strings.EqualFold(windows.UTF16ToString(buffer[:size]), windowsNginxExe())
}

func windowsServiceRunning(name string) bool {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(manager)
	namePtr, _ := windows.UTF16PtrFromString(name)
	service, err := windows.OpenService(manager, namePtr, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(service)
	var status windows.SERVICE_STATUS
	return windows.QueryServiceStatus(service, &status) == nil && status.CurrentState == windows.SERVICE_RUNNING
}

// installWindowsNginx downloads the official nginx for Windows, writes the
// panel's nginx.conf, opens it in Windows Firewall and starts it.
func installWindowsNginx() (string, error) {
	dir := windowsNginxDir()
	if !fileExists(filepath.Join(dir, "nginx.exe")) {
		archive, digest, err := downloadToTemp(windowsNginxURL, 64<<20)
		if err != nil {
			return "", fmt.Errorf("download nginx %s: %w", windowsNginxVersion, err)
		}
		defer os.Remove(archive)
		expected := strings.TrimSpace(os.Getenv("PANEL_WINDOWS_NGINX_SHA256"))
		if expected == "" {
			expected = windowsNginxSHA256
		}
		if !strings.EqualFold(digest, expected) {
			return "", fmt.Errorf("nginx %s checksum mismatch: got %s", windowsNginxVersion, digest)
		}
		if err := unzipStripped(archive, dir); err != nil {
			return "", fmt.Errorf("unpack nginx: %w", err)
		}
	}
	for _, sub := range []string{"conf/conf.d", "conf/server-panel.d", "logs", "temp"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(sub)), 0o755); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "conf", "nginx.conf"), []byte(windowsNginxConf), 0o644); err != nil {
		return "", err
	}
	exe := windowsNginxExe()
	firewall := exec.Command("netsh", "advfirewall", "firewall", "add", "rule", "name=ServerPanel nginx", "dir=in", "action=allow", "program="+exe, "enable=yes", "profile=any")
	if output, err := exec.Command("netsh", "advfirewall", "firewall", "show", "rule", "name=ServerPanel nginx").CombinedOutput(); err != nil || !strings.Contains(string(output), "ServerPanel nginx") {
		_ = firewall.Run()
	}
	if output, err := windowsNginx("-t"); err != nil {
		return output, errors.New("nginx configuration test failed: " + lastLine(output))
	}
	if err := reloadWindowsNginx(); err != nil {
		return "", err
	}
	return "nginx " + windowsNginxVersion + " installed in " + dir, nil
}

const windowsNginxConf = `# Managed by Server Panel. Sites live in conf.d\server-panel-*.conf.
worker_processes  1;
events {
    worker_connections  1024;
}
http {
    include       mime.types;
    default_type  application/octet-stream;
    sendfile      on;
    keepalive_timeout  65;
    server_names_hash_bucket_size  128;
    client_max_body_size  100m;
    include conf.d/*.conf;
}
`

func downloadToTemp(url string, limit int64) (string, string, error) {
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: 5 * time.Minute, Transport: transport}
	response, err := client.Get(url)
	if err != nil {
		return "", "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("HTTP %d", response.StatusCode)
	}
	file, err := os.CreateTemp("", "server-panel-nginx-*.zip")
	if err != nil {
		return "", "", err
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(response.Body, limit+1))
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil || written > limit {
		os.Remove(file.Name())
		return "", "", errors.Join(copyErr, closeErr, errors.New("download incomplete or too large"))
	}
	return file.Name(), hex.EncodeToString(hash.Sum(nil)), nil
}

// unzipStripped extracts an archive whose entries share one top directory
// (nginx-1.26.3/...) into dir without that directory.
func unzipStripped(archive, dir string) error {
	const (
		maxZipEntries = 500
		maxZipBytes   = 256 << 20
	)
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	if len(reader.File) > maxZipEntries {
		return fmt.Errorf("archive has too many entries (%d)", len(reader.File))
	}
	cleanDir := filepath.Clean(dir)
	var totalWritten int64
	for _, entry := range reader.File {
		name := filepath.FromSlash(entry.Name)
		if _, rest, ok := strings.Cut(name, string(filepath.Separator)); ok {
			name = rest
		} else {
			continue
		}
		if name == "" || strings.Contains(name, "..") {
			continue
		}
		target := filepath.Join(cleanDir, name)
		rel, relErr := filepath.Rel(cleanDir, target)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("archive entry escapes target directory: %s", entry.Name)
		}
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		source, err := entry.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		var written int64
		if err == nil {
			remaining := maxZipBytes - totalWritten
			if remaining < 0 {
				remaining = 0
			}
			written, err = io.Copy(out, io.LimitReader(source, remaining+1))
			if err == nil && written > remaining {
				err = errors.New("archive exceeds maximum extracted size")
			}
			totalWritten += written
			err = errors.Join(err, out.Close())
		}
		source.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// StartWindowsNginx keeps the panel's nginx running while it has enabled
// sites, including after a reboot (nginx has no Windows service).
func StartWindowsNginx(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
			}
			windowsNginxMu.Lock()
			if fileExists(windowsNginxExe()) && !windowsNginxRunning() {
				if sites, _ := filepath.Glob(filepath.Join(windowsNginxDir(), "conf", "conf.d", "server-panel-*.conf")); len(sites) > 0 {
					_ = startWindowsNginx()
				}
			}
			windowsNginxMu.Unlock()
		}
	}()
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(text, "\r", "")), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func tailLog(path string, lines int) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	const window = 64 << 10
	offset := info.Size() - window
	if offset < 0 {
		offset = 0
	}
	buffer := make([]byte, info.Size()-offset)
	if _, err := file.ReadAt(buffer, offset); err != nil && err != io.EOF {
		return "", err
	}
	all := strings.Split(strings.TrimRight(strings.ReplaceAll(string(buffer), "\r", ""), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n"), nil
}
