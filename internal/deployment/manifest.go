// Package deployment contains the declarative, Agent-only deployment runtime.
// A deployment manifest describes an allowlisted operation; it never contains
// shell text, scripts, credentials, or executable plugin code.
package deployment

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/goccy/go-yaml"
)

const PluginID = "deployment"

var (
	ErrInvalidManifest        = errors.New("deployment manifest is invalid")
	ErrUnsupportedMode        = errors.New("deployment install mode is unsupported")
	ErrDeploymentTargetExists = errors.New("deployment target already exists; refusing to overwrite")
)

type Requirements struct {
	OS              []string `yaml:"os" json:"os"`
	PackageManagers []string `yaml:"packageManagers" json:"packageManagers"`
	Docker          string   `yaml:"docker" json:"docker"`
}

type InstallSpec struct {
	Mode        string `yaml:"mode" json:"mode"`
	Software    string `yaml:"software" json:"software"`
	Version     string `yaml:"version" json:"version"`
	ComposeFile string `yaml:"composeFile" json:"composeFile"`
}

type HealthSpec struct {
	Checks  []string      `yaml:"checks" json:"checks"`
	Service string        `yaml:"service" json:"service"`
	Probes  []HealthProbe `yaml:"probes" json:"probes"`
}

// HealthProbe is a declarative, Agent-executed health check. URLs are
// restricted to loopback targets so a deployment manifest cannot become an
// SSRF primitive or probe an unrelated internal service.
type HealthProbe struct {
	Type           string `yaml:"type" json:"type"`
	URL            string `yaml:"url" json:"url"`
	Method         string `yaml:"method" json:"method"`
	ExpectedStatus int    `yaml:"expectedStatus" json:"expectedStatus"`
	Timeout        int    `yaml:"timeout" json:"timeout"`
	Interval       int    `yaml:"interval" json:"interval"`
	Retries        int    `yaml:"retries" json:"retries"`
}

type RollbackSpec struct {
	Mode        string `yaml:"mode" json:"mode"`
	Description string `yaml:"description" json:"description"`
}

type Manifest struct {
	ID           string       `yaml:"id" json:"id"`
	Name         string       `yaml:"name" json:"name"`
	Version      string       `yaml:"version" json:"version"`
	Description  string       `yaml:"description" json:"description"`
	Requirements Requirements `yaml:"requirements" json:"requirements"`
	Install      InstallSpec  `yaml:"install" json:"install"`
	Health       HealthSpec   `yaml:"health" json:"health"`
	Rollback     RollbackSpec `yaml:"rollback" json:"rollback"`
}

func ParseManifest(data []byte) (Manifest, error) {
	if containsUnsafeKey(string(data)) {
		return Manifest{}, ErrInvalidManifest
	}
	var manifest Manifest
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func (m Manifest) Validate() error {
	m.ID, m.Name, m.Version = strings.TrimSpace(m.ID), strings.TrimSpace(m.Name), strings.TrimSpace(m.Version)
	if m.ID == "" || len(m.ID) > 64 || m.Name == "" || len(m.Name) > 120 || m.Version == "" || len(m.Version) > 64 {
		return ErrInvalidManifest
	}
	if strings.ContainsAny(m.ID, " /\\") || containsUnsafe(m.Description) {
		return ErrInvalidManifest
	}
	switch strings.ToLower(strings.TrimSpace(m.Install.Mode)) {
	case "native-package":
		if strings.TrimSpace(m.Install.Software) == "" || strings.TrimSpace(m.Install.Version) == "" || m.Install.ComposeFile != "" {
			return ErrInvalidManifest
		}
	case "docker-compose":
		path := filepath.Clean(strings.TrimSpace(m.Install.ComposeFile))
		if path == "." || filepath.IsAbs(path) || !strings.HasPrefix(filepath.ToSlash(path), "deployments/") {
			return ErrInvalidManifest
		}
		if m.Install.Software != "" || m.Install.Version != "" {
			return ErrInvalidManifest
		}
	default:
		return ErrUnsupportedMode
	}
	if docker := strings.ToLower(strings.TrimSpace(m.Requirements.Docker)); docker != "" && docker != "required" && docker != "optional" {
		return ErrInvalidManifest
	}
	if err := validateHealth(m.Health); err != nil {
		return err
	}
	if mode := strings.ToLower(strings.TrimSpace(m.Rollback.Mode)); mode != "uninstall" && mode != "compose-down" && mode != "none" {
		return ErrInvalidManifest
	}
	for _, value := range append(append([]string{}, m.Requirements.OS...), m.Requirements.PackageManagers...) {
		if strings.TrimSpace(value) == "" || containsUnsafe(value) {
			return ErrInvalidManifest
		}
	}
	return nil
}

func validateHealth(health HealthSpec) error {
	hasHTTPCheck, hasTCPCheck, hasHTTPProbe, hasTCPProbe := false, false, false, false
	for _, check := range health.Checks {
		check = strings.ToLower(strings.TrimSpace(check))
		switch check {
		case "", "docker.status", "service.status", "service", "container", "http", "tcp":
			if check == "http" {
				hasHTTPCheck = true
			}
			if check == "tcp" {
				hasTCPCheck = true
			}
		default:
			return ErrInvalidManifest
		}
	}
	for _, probe := range health.Probes {
		probe.Type = strings.ToLower(strings.TrimSpace(probe.Type))
		if probe.Type != "http" && probe.Type != "tcp" {
			return ErrInvalidManifest
		}
		if probe.Timeout < 0 || probe.Timeout > 60 || probe.Interval < 0 || probe.Interval > 60 || probe.Retries < 0 || probe.Retries > 10 {
			return ErrInvalidManifest
		}
		if probe.Type == "http" {
			hasHTTPProbe = true
			if !validHealthURL(probe.URL) || (probe.Method != "" && !strings.EqualFold(probe.Method, "GET") && !strings.EqualFold(probe.Method, "HEAD")) {
				return ErrInvalidManifest
			}
			if probe.ExpectedStatus < 100 || probe.ExpectedStatus > 599 {
				return ErrInvalidManifest
			}
		} else if !validHealthTCPURL(probe.URL) {
			return ErrInvalidManifest
		} else {
			hasTCPProbe = true
		}
	}
	if hasHTTPCheck && !hasHTTPProbe || hasTCPCheck && !hasTCPProbe {
		return ErrInvalidManifest
	}
	return nil
}

func validHealthURL(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.Hostname() == "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func validHealthTCPURL(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme != "tcp" || parsed.User != nil || parsed.Hostname() == "" || parsed.Port() == "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return (host == "localhost" || host == "127.0.0.1" || host == "::1") && parsed.Path == "" && parsed.RawQuery == "" && parsed.Fragment == ""
}

func containsUnsafe(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range []string{"shell", "exec", "command", "script", "password", "token", "secret", "credential", "authorization"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func containsUnsafeKey(document string) bool {
	for _, line := range strings.Split(document, "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.ToLower(strings.Trim(strings.TrimSpace(parts[0]), "\"'"))
		switch key {
		case "shell", "exec", "command", "script", "password", "token", "secret", "credential", "authorization":
			return true
		}
	}
	return false
}
