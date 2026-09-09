package software

import (
	"regexp"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Platform is the normalized target description used by software resolution.
// Keeping this model in the software domain prevents OS-specific branches from
// leaking into HTTP handlers, React or the AI planner.
type Platform struct {
	OSFamily            string `json:"osFamily"`
	Distribution        string `json:"distribution"`
	DistributionVersion string `json:"distributionVersion"`
	Architecture        string `json:"architecture"`
	PackageManager      string `json:"packageManager"`
	Kernel              string `json:"kernel,omitempty"`
	InitSystem          string `json:"initSystem,omitempty"`
	ContainerRuntime    string `json:"containerRuntime,omitempty"`
}

var versionPattern = regexp.MustCompile(`(?:stream\s*)?(\d+(?:\.\d+)?)`)

// DetectPlatform normalizes the operator-entered host OS metadata. Live agent
// identity can enrich this value later; the resolver is deterministic when a
// host only has its persisted OS string, which keeps catalog rendering fast.
func DetectPlatform(host hosts.Host) Platform {
	raw := strings.TrimSpace(host.OS)
	lower := strings.ToLower(raw)
	p := Platform{OSFamily: "unknown", Distribution: "unknown", Architecture: "unknown", PackageManager: "unknown", InitSystem: "unknown"}
	switch {
	case strings.Contains(lower, "ubuntu"):
		p.OSFamily = "linux"
		p.Distribution = "ubuntu"
		p.PackageManager = "apt"
	case strings.Contains(lower, "debian"):
		p.OSFamily = "linux"
		p.Distribution = "debian"
		p.PackageManager = "apt"
	case strings.Contains(lower, "rocky"):
		p.OSFamily = "linux"
		p.Distribution = "rocky"
		p.PackageManager = "dnf"
	case strings.Contains(lower, "alma"):
		p.OSFamily = "linux"
		p.Distribution = "almalinux"
		p.PackageManager = "dnf"
	case strings.Contains(lower, "alibaba") || strings.Contains(lower, "alinux"):
		p.OSFamily = "linux"
		p.Distribution = "alibaba-cloud-linux"
		p.PackageManager = "dnf"
	case strings.Contains(lower, "rhel") || strings.Contains(lower, "red hat"):
		p.OSFamily = "linux"
		p.Distribution = "rhel"
		p.PackageManager = "dnf"
	case strings.Contains(lower, "centos"):
		p.OSFamily = "linux"
		p.Distribution = "centos"
		p.PackageManager = "yum"
	case strings.Contains(lower, "windows"):
		p.OSFamily = "windows"
		p.Distribution = "windows"
		p.PackageManager = "binary"
		p.InitSystem = "windows-service"
	}
	if match := versionPattern.FindStringSubmatch(lower); len(match) > 1 {
		p.DistributionVersion = match[1]
	}
	if strings.Contains(lower, "aarch64") || strings.Contains(lower, "arm64") {
		p.Architecture = "arm64"
	} else if strings.Contains(lower, "x86_64") || strings.Contains(lower, "amd64") {
		p.Architecture = "amd64"
	}
	return p
}

// SupportedVersions returns catalog versions that are valid for the detected
// platform. System packages are intentionally retained as a valid option; the
// executor remains responsible for the final live preflight.
func SupportedVersions(host hosts.Host, item Software) []string {
	p := DetectPlatform(host)
	if p.OSFamily == "unknown" || p.Architecture == "unknown" || p.OSFamily == "windows" {
		return nil
	}
	if len(item.SupportedArch) > 0 && !containsPlatform(item.SupportedArch, p.Architecture) {
		return nil
	}
	if len(item.OSVersions) > 0 && !containsPlatform(item.OSVersions, "all-supported-releases") {
		release := strings.ToLower(p.Distribution + p.DistributionVersion)
		if !containsPlatform(item.OSVersions, p.Distribution) && !containsPlatform(item.OSVersions, release) {
			return nil
		}
	}
	if len(item.SupportedOS) == 0 {
		return append([]string(nil), item.Versions...)
	}
	for _, family := range item.SupportedOS {
		if strings.EqualFold(family, p.OSFamily) || strings.EqualFold(family, p.Distribution) || (strings.EqualFold(family, "linux") && p.OSFamily == "linux") {
			return append([]string(nil), item.Versions...)
		}
	}
	return nil
}

func containsPlatform(values []string, wanted string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), wanted) {
			return true
		}
	}
	return false
}

type Compatibility struct {
	HostID         string   `json:"hostId"`
	Platform       Platform `json:"platform"`
	SoftwareID     string   `json:"softwareId,omitempty"`
	Supported      bool     `json:"supported"`
	Versions       []string `json:"versions"`
	Recommended    string   `json:"recommended,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	InstallMethod  string   `json:"installMethod,omitempty"`
	ArtifactSource string   `json:"artifactSource,omitempty"`
}

// ResolveVersion turns user-facing policies into a catalog version. The
// catalog remains the only source of truth; AI and UI never embed versions.
func ResolveVersion(item Software, requested string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(requested))
	if value == "" || value == "recommended" || value == "latest" || value == "lateststable" {
		if item.LatestVersion != "" && item.LatestVersion != "system" {
			return item.LatestVersion, nil
		}
		return item.DefaultVersion, nil
	}
	// Stable/LTS channels are accepted only when the catalog publishes a
	// concrete version for that channel. The current catalog has no channel
	// metadata, so silently treating them as latest would be misleading.
	if value == "stable" || value == "lts" {
		return "", ErrInvalidVersion
	}
	for _, candidate := range item.Versions {
		if candidate == strings.TrimSpace(requested) {
			return candidate, nil
		}
	}
	return "", ErrInvalidVersion
}

func ResolveCompatibility(host hosts.Host, softwareID, requestedVersion string) (Compatibility, error) {
	item, ok := GetSoftware(softwareID)
	if !ok {
		return Compatibility{}, ErrUnsupportedSoftware
	}
	result := Compatibility{HostID: host.ID, SoftwareID: item.ID, Platform: DetectPlatform(host), InstallMethod: item.InstallMethod}
	result.Versions = SupportedVersions(host, item)
	if len(result.Versions) == 0 {
		result.Reason = "software is not published for this platform"
		return result, nil
	}
	result.Recommended = item.LatestVersion
	if result.Recommended == "" {
		result.Recommended = item.DefaultVersion
	}
	if strings.TrimSpace(requestedVersion) != "" {
		for _, version := range result.Versions {
			if version == strings.TrimSpace(requestedVersion) {
				result.Supported = true
				return result, nil
			}
		}
		result.Reason = "requested version is not published for this platform"
		return result, nil
	}
	result.Supported = true
	return result, nil
}
