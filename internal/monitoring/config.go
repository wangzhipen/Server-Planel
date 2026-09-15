package monitoring

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type PrometheusConfig struct {
	RetentionDays int
	ConfigPath    string
	TargetsPath   string
}

// RenderPrometheusConfig emits a small, panel-owned configuration. User
// supplied URLs are not interpolated into the file; discovery stays in the
// separate file_sd file managed by TargetRegistry.
func RenderPrometheusConfig(config PrometheusConfig) (string, error) {
	if config.RetentionDays != 7 && config.RetentionDays != 15 && config.RetentionDays != 30 {
		return "", errors.New("Prometheus retention must be 7, 15, or 30 days")
	}
	if !managedPath(config.ConfigPath) || !managedPath(config.TargetsPath) {
		return "", errors.New("Prometheus configuration paths must be absolute managed paths")
	}
	return fmt.Sprintf("global:\n  scrape_interval: 15s\n  evaluation_interval: 15s\n\nscrape_configs:\n  - job_name: server-panel-node\n    file_sd_configs:\n      - files: [%s]\n        refresh_interval: 30s\n", yamlPath(config.TargetsPath)), nil
}

func WritePrometheusConfig(path, content string) error {
	if !managedPath(path) || strings.TrimSpace(content) == "" || strings.ContainsRune(content, '\x00') {
		return errors.New("Prometheus configuration write is invalid")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, []byte(content), 0600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func ValidatePrometheusEndpoint(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("Prometheus endpoint is invalid")
	}
	return nil
}

// ValidateExternalPrometheusEndpoint is stricter than the managed endpoint
// validator. External URLs are administrator input and must not target cloud
// metadata, loopback, link-local or private addresses (SSRF protection). The
// managed 127.0.0.1 endpoint is only accepted through server-controlled mode.
func ValidateExternalPrometheusEndpoint(raw string) error {
	if err := ValidatePrometheusEndpoint(raw); err != nil {
		return err
	}
	parsed, _ := url.Parse(strings.TrimSpace(raw))
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "localhost" || host == "metadata.google.internal" || host == "metadata" || host == "instance-data" {
		return errors.New("external Prometheus endpoint targets a protected host")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalMulticast() {
			return errors.New("external Prometheus endpoint targets a private address")
		}
	}
	return nil
}

func managedPath(path string) bool {
	clean := filepath.Clean(strings.TrimSpace(path))
	return clean != "." && clean != "" && filepath.IsAbs(clean) && !strings.ContainsAny(clean, "\x00\r\n")
}
func yamlPath(path string) string {
	return "'" + strings.ReplaceAll(filepath.ToSlash(path), "'", "''") + "'"
}
