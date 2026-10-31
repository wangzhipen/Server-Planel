package software

// This file contains the small, declarative runtime seams used by the
// software market.  The catalog remains the discovery source, while these
// modules decide whether a selected version can actually be delivered.

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Availability string

const (
	AvailabilityInstallable Availability = "INSTALLABLE"
	AvailabilityCatalogOnly Availability = "CATALOG_ONLY"
	AvailabilityBlocked     Availability = "BLOCKED"
	AvailabilityUnsupported Availability = "UNSUPPORTED"
)

type AdapterKind string

const (
	AdapterPackageManager AdapterKind = "PACKAGE_MANAGER"
	AdapterArchive        AdapterKind = "ARCHIVE"
	AdapterBinary         AdapterKind = "BINARY"
	AdapterContainer      AdapterKind = "CONTAINER"
)

type PackageAdapter struct {
	ID              string      `json:"id"`
	Kind            AdapterKind `json:"kind"`
	Operations      []string    `json:"operations"`
	HealthChecks    []string    `json:"healthChecks"`
	SupportsOffline bool        `json:"supportsOffline"`
}

type VersionManifest struct {
	Version      string            `json:"version"`
	Recommended  bool              `json:"recommended"`
	Platforms    []string          `json:"platforms"`
	Dependencies []DependencySpec  `json:"dependencies"`
	Artifacts    []ArtifactRecord  `json:"artifacts"`
	Adapters     map[string]string `json:"adapters"`
}

type PackageManifest struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	DisplayName        string            `json:"displayName"`
	Aliases            []string          `json:"aliases"`
	Description        string            `json:"description"`
	Category           string            `json:"category"`
	Tags               []string          `json:"tags"`
	Homepage           string            `json:"homepage"`
	Versions           []VersionManifest `json:"versions"`
	OSFamilies         []string          `json:"osFamilies"`
	Architectures      []string          `json:"architectures"`
	PackageManagers    []string          `json:"packageManagers"`
	MinimumCPU         int               `json:"minimumCPU"`
	MinimumMemoryBytes int64             `json:"minimumMemoryBytes"`
	MinimumDiskBytes   int64             `json:"minimumDiskBytes"`
	RequiredPorts      []int             `json:"requiredPorts"`
	Dependencies       []DependencySpec  `json:"dependencies"`
	Conflicts          []DependencySpec  `json:"conflicts"`
	Capabilities       []string          `json:"capabilities"`
	InstallAdapter     string            `json:"installAdapter"`
	UpgradeAdapter     string            `json:"upgradeAdapter"`
	UninstallAdapter   string            `json:"uninstallAdapter"`
	RepairAdapter      string            `json:"repairAdapter"`
	HealthCheckAdapter string            `json:"healthCheckAdapter"`
	OfflineSupported   bool              `json:"offlineSupported"`
	Deprecated         bool              `json:"deprecated"`
	RecommendedVersion string            `json:"recommendedVersion"`
}

type DependencyType string

const (
	DependencyRequired DependencyType = "REQUIRED"
	DependencyOptional DependencyType = "OPTIONAL"
	DependencyConflict DependencyType = "CONFLICT"
)

type DependencySpec struct {
	SoftwareID        string         `json:"softwareId"`
	VersionConstraint string         `json:"versionConstraint"`
	Type              DependencyType `json:"type"`
}

type DependencyState string

const (
	DependencySatisfied     DependencyState = "SATISFIED"
	DependencyMissing       DependencyState = "MISSING"
	DependencyIncompatible  DependencyState = "INCOMPATIBLE"
	DependencyConflictState DependencyState = "CONFLICT"
)

type DependencyNode struct {
	SoftwareID string          `json:"softwareId"`
	Version    string          `json:"version"`
	State      DependencyState `json:"state"`
	Type       DependencyType  `json:"type"`
	Reason     string          `json:"reason,omitempty"`
}

type DependencyResolution struct {
	Nodes      []DependencyNode `json:"nodes"`
	Order      []string         `json:"order"`
	Cycle      []string         `json:"cycle,omitempty"`
	Remediable bool             `json:"remediable"`
}

var (
	ErrDependencyCycle          = errors.New("dependency graph contains a cycle")
	ErrDependencyConflict       = errors.New("software dependency conflict")
	ErrDependencyMissing        = errors.New("software dependency is missing")
	ErrDependencyIncompatible   = errors.New("software dependency is incompatible")
	ErrArtifactChecksumMismatch = errors.New("artifact checksum mismatch")
	ErrArtifactSourceForbidden  = errors.New("artifact source is forbidden")
	ErrArtifactDownloadFailed   = errors.New("artifact download failed")
	ErrArtifactPathInvalid      = errors.New("artifact cache path is invalid")
	ErrDiskSpaceInsufficient    = errors.New("artifact disk space is insufficient")
)

// ArtifactRecord is intentionally independent from the legacy nginx Artifact
// type. It is the durable identity used by cache, transfer and verification.
type ArtifactRecord struct {
	ID              string           `json:"id"`
	SoftwareID      string           `json:"softwareId"`
	Version         string           `json:"version"`
	Platform        string           `json:"platform"`
	Architecture    string           `json:"architecture"`
	Type            string           `json:"type"`
	Sources         []ArtifactSource `json:"sources"`
	Size            int64            `json:"size"`
	SHA256          string           `json:"sha256"`
	SignatureStatus string           `json:"signatureStatus"`
	CachePath       string           `json:"cachePath,omitempty"`
	CreatedAt       time.Time        `json:"createdAt"`
	VerifiedAt      time.Time        `json:"verifiedAt,omitempty"`
	LastUsedAt      time.Time        `json:"lastUsedAt,omitempty"`
}

type ArtifactSource struct {
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	Priority int    `json:"priority"`
}

type MirrorProfile struct {
	ID        string `json:"id"`
	Ecosystem string `json:"ecosystem"`
	URL       string `json:"url"`
	Priority  int    `json:"priority"`
	AllowHTTP bool   `json:"allowHttp"`
}

type MirrorProbe struct {
	Profile   MirrorProfile `json:"profile"`
	Reachable bool          `json:"reachable"`
	LatencyMS int64         `json:"latencyMs"`
	Reason    string        `json:"reason,omitempty"`
}

type MirrorManager struct {
	Profiles []MirrorProfile
}

func NewMirrorManager(profiles []MirrorProfile) *MirrorManager {
	copyProfiles := append([]MirrorProfile(nil), profiles...)
	sort.SliceStable(copyProfiles, func(i, j int) bool { return copyProfiles[i].Priority < copyProfiles[j].Priority })
	return &MirrorManager{Profiles: copyProfiles}
}

func (m *MirrorManager) Probe(ctx context.Context, ecosystem string) []MirrorProbe {
	if m == nil {
		return nil
	}
	result := make([]MirrorProbe, 0)
	for _, profile := range m.Profiles {
		if ecosystem != "" && !strings.EqualFold(strings.TrimSpace(profile.Ecosystem), strings.TrimSpace(ecosystem)) {
			continue
		}
		probe := MirrorProbe{Profile: profile}
		if err := ValidateArtifactURL(profile.URL, profile.AllowHTTP); err != nil {
			probe.Reason = ErrArtifactSourceForbidden.Error()
			result = append(result, probe)
			continue
		}
		started := time.Now()
		request, err := http.NewRequestWithContext(ctx, http.MethodHead, profile.URL, nil)
		if err == nil {
			response, requestErr := (&http.Client{Timeout: 5 * time.Second}).Do(request)
			if requestErr == nil {
				probe.Reachable = response.StatusCode >= 200 && response.StatusCode < 400
				probe.LatencyMS = time.Since(started).Milliseconds()
				_ = response.Body.Close()
				if !probe.Reachable {
					probe.Reason = fmt.Sprintf("http %d", response.StatusCode)
				}
			} else {
				probe.Reason = requestErr.Error()
			}
		} else {
			probe.Reason = err.Error()
		}
		result = append(result, probe)
	}
	return result
}

func (m *MirrorManager) Select(ctx context.Context, ecosystem string) (MirrorProfile, MirrorProbe, error) {
	for _, probe := range m.Probe(ctx, ecosystem) {
		if probe.Reachable {
			return probe.Profile, probe, nil
		}
	}
	return MirrorProfile{}, MirrorProbe{}, ErrArtifactUnavailable
}

type ArtifactDeliveryPlan struct {
	Source                string `json:"source"`
	Target                string `json:"target"`
	NetworkMode           string `json:"networkMode"`
	RequiresTargetNetwork bool   `json:"requiresTargetNetwork"`
	Size                  int64  `json:"size"`
	SHA256                string `json:"sha256"`
}

func PlanArtifactDelivery(record ArtifactRecord, target string, networkMode string) (ArtifactDeliveryPlan, error) {
	if err := validateArtifactRecord(record); err != nil {
		return ArtifactDeliveryPlan{}, err
	}
	networkMode = normalizeNetworkMode(networkMode)
	if strings.EqualFold(networkMode, "OFFLINE") && len(record.Sources) == 0 {
		return ArtifactDeliveryPlan{}, ErrArtifactUnavailable
	}
	source := "panel-cache"
	if len(record.Sources) > 0 {
		source = "panel-cache"
	}
	return ArtifactDeliveryPlan{Source: source, Target: target, NetworkMode: networkMode, RequiresTargetNetwork: false, Size: record.Size, SHA256: strings.ToLower(record.SHA256)}, nil
}

// ValidateArchivePath is shared by tar/zip adapters before extraction. It
// rejects absolute paths, parent traversal and platform separator escapes.
func ValidateArchivePath(name string) error {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\x00") || (len(name) >= 2 && name[1] == ':') {
		return ErrArtifactPathInvalid
	}
	if name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "/../") || strings.HasSuffix(name, "/..") {
		return ErrArtifactPathInvalid
	}
	clean := filepath.ToSlash(filepath.Clean(name))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return ErrArtifactPathInvalid
	}
	return nil
}

func ValidateTarHeader(header *tar.Header) error {
	if err := ValidateArchivePath(header.Name); err != nil {
		return err
	}
	if header.Typeflag == tar.TypeSymlink || header.Typeflag == tar.TypeLink {
		return ErrArtifactPathInvalid
	}
	return nil
}

type CompatibilityCheck struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Expected    string `json:"expected,omitempty"`
	Actual      string `json:"actual,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Remediation string `json:"remediation,omitempty"`
}

type CompatibilityReport struct {
	Status       Availability         `json:"status"`
	Checks       []CompatibilityCheck `json:"checks"`
	Remediations []string             `json:"remediations,omitempty"`
	NetworkMode  string               `json:"networkMode,omitempty"`
}

type HostFacts struct {
	OSFamily            string
	Distribution        string
	DistributionVersion string
	Kernel              string
	Architecture        string
	CPUCores            int
	MemoryBytes         int64
	DiskBytes           int64
	PackageManager      string
	NetworkMode         string
	DNS                 bool
	Firewall            string
	RequiredPorts       []int
	OccupiedPorts       []int
	ExistingServices    []string
	ExistingSoftware    []string
	ContainerRuntime    string
	SwapEnabled         bool
	CgroupMode          string
	KernelModules       []string
	Capabilities        []string
}

var packageAdapterRegistry = map[string]PackageAdapter{
	"apache":         {ID: "apt-yum-apache", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service"}},
	"php":            {ID: "apt-yum-php", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service"}},
	"java":           {ID: "apt-yum-java", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory"}},
	"python":         {ID: "apt-yum-python", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory"}},
	"nodejs":         {ID: "apt-yum-nodejs", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory"}},
	"nginx":          {ID: "nginx-pinned-or-package", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"openresty":      {ID: "apt-yum-openresty", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service"}},
	"tomcat":         {ID: "apt-yum-tomcat", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service"}},
	"mysql":          {ID: "apt-yum-mysql", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"mariadb":        {ID: "apt-yum-mariadb", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"postgresql":     {ID: "apt-yum-postgresql", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"mongodb":        {ID: "apt-yum-mongodb", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"redis":          {ID: "apt-yum-redis", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"memcached":      {ID: "apt-yum-memcached", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service"}},
	"rabbitmq":       {ID: "apt-yum-rabbitmq", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"kafka":          {ID: "apt-yum-kafka", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"zookeeper":      {ID: "apt-yum-zookeeper", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"elasticsearch":  {ID: "apt-yum-elasticsearch", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"docker":         {ID: "apt-yum-docker", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "runtime"}},
	"go":             {ID: "apt-yum-go", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory"}},
	"bun":            {ID: "bun-package", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory"}},
	brokerSoftwareID: {ID: "verified-release-docker-broker", Kind: AdapterBinary, Operations: []string{"install", "upgrade", "repair", "uninstall"}, HealthChecks: []string{"authenticated-broker-status"}},
	"acl":            {ID: "apt-yum-acl", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory"}},
	"git":            {ID: "apt-yum-git", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory"}},
	"docker-compose": {ID: "compose-plugin", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "runtime"}},
	"supervisor":     {ID: "apt-yum-supervisor", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service"}},
	"pm2":            {ID: "npm-pm2", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service"}},
	"node-exporter":  {ID: "apt-yum-node-exporter", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"prometheus":     {ID: "apt-yum-prometheus", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
	"grafana":        {ID: "apt-yum-grafana", Kind: AdapterPackageManager, Operations: []string{"install", "upgrade", "uninstall", "repair"}, HealthChecks: []string{"inventory", "service", "port"}},
}

func PackageAdapterFor(softwareID string) (PackageAdapter, bool) {
	item, ok := packageAdapterRegistry[strings.TrimSpace(softwareID)]
	return item, ok
}

// BuildManifest creates a stable manifest from catalog-owned metadata. The
// returned copy is safe for callers to retain and serialize.
func BuildManifest(item Software) PackageManifest {
	manifest := PackageManifest{ID: item.ID, Name: item.Name, DisplayName: item.Name, Description: item.Description, Category: item.Category, Tags: append([]string(nil), item.Tags...), Homepage: item.Website, OSFamilies: append([]string(nil), item.SupportedOS...), Architectures: append([]string(nil), item.SupportedArch...), PackageManagers: []string{"apt", "dnf", "yum", "apk"}, RequiredPorts: append([]int(nil), item.Ports...), Dependencies: catalogDependencies(item), RecommendedVersion: item.LatestVersion, InstallAdapter: item.InstallAdapter, UpgradeAdapter: item.UpgradeAdapter, UninstallAdapter: item.UninstallAdapter, RepairAdapter: item.InstallAdapter, HealthCheckAdapter: item.HealthCheck, OfflineSupported: len(item.Artifacts) > 0}
	if manifest.RecommendedVersion == "" {
		manifest.RecommendedVersion = item.DefaultVersion
	}
	for _, version := range item.Versions {
		vm := VersionManifest{Version: version, Recommended: version == manifest.RecommendedVersion, Platforms: append([]string(nil), item.SupportedOS...), Dependencies: manifest.Dependencies, Adapters: map[string]string{"install": item.InstallAdapter, "upgrade": item.UpgradeAdapter, "uninstall": item.UninstallAdapter}}
		if artifact, ok := item.Artifacts[version]; ok {
			vm.Artifacts = []ArtifactRecord{{SoftwareID: item.ID, Version: version, Platform: "linux", Architecture: "any", Type: artifactType(artifact), SHA256: artifact.SHA256, Sources: []ArtifactSource{{Kind: "OFFICIAL", URL: artifact.ArtifactURL, Priority: 1}}}}
		}
		manifest.Versions = append(manifest.Versions, vm)
	}
	return manifest
}

func catalogDependencies(item Software) []DependencySpec {
	result := make([]DependencySpec, 0, len(item.Dependencies))
	for _, id := range item.Dependencies {
		result = append(result, DependencySpec{SoftwareID: strings.TrimSpace(id), VersionConstraint: "*", Type: DependencyRequired})
	}
	return result
}

func ManifestFor(softwareID string) (PackageManifest, bool) {
	item, ok := GetSoftware(softwareID)
	if !ok {
		return PackageManifest{}, false
	}
	return BuildManifest(item), true
}

func ValidateManifest(manifest PackageManifest) error {
	if strings.TrimSpace(manifest.ID) == "" || len(manifest.Versions) == 0 || strings.TrimSpace(manifest.InstallAdapter) == "" || strings.TrimSpace(manifest.HealthCheckAdapter) == "" {
		return ErrInvalidTask
	}
	if _, ok := PackageAdapterFor(manifest.ID); !ok {
		return ErrUnsupportedSoftware
	}
	seen := map[string]struct{}{}
	for _, version := range manifest.Versions {
		if strings.TrimSpace(version.Version) == "" {
			return ErrInvalidVersion
		}
		if _, exists := seen[version.Version]; exists {
			return ErrInvalidVersion
		}
		seen[version.Version] = struct{}{}
		for _, artifact := range version.Artifacts {
			if err := validateArtifactRecord(artifact); err != nil {
				return err
			}
		}
	}
	return nil
}

// EvaluateCompatibility is deterministic and never consults an LLM.
func EvaluateCompatibility(manifest PackageManifest, version string, facts HostFacts) CompatibilityReport {
	result := CompatibilityReport{Status: AvailabilityInstallable, NetworkMode: normalizeNetworkMode(facts.NetworkMode)}
	version = strings.TrimSpace(version)
	if version == "" {
		version = manifest.RecommendedVersion
	}
	if !manifestHasVersion(manifest, version) {
		return CompatibilityReport{Status: AvailabilityUnsupported, Checks: []CompatibilityCheck{{ID: "version", Name: "Version", Status: "UNSUPPORTED", Expected: version, Reason: "version is not published"}}, NetworkMode: result.NetworkMode}
	}
	add := func(check CompatibilityCheck) {
		result.Checks = append(result.Checks, check)
		if check.Status == "FAIL" {
			result.Status = AvailabilityUnsupported
		}
		if check.Status == "BLOCKED" && result.Status != AvailabilityUnsupported {
			result.Status = AvailabilityBlocked
		}
		if check.Remediation != "" {
			result.Remediations = append(result.Remediations, check.Remediation)
		}
	}
	if facts.OSFamily == "" {
		add(CompatibilityCheck{ID: "os", Name: "OS", Status: "BLOCKED", Reason: "host OS facts are unavailable", Remediation: "refresh_host_facts"})
	} else if !containsFold(manifest.OSFamilies, facts.OSFamily) && !containsFold(manifest.OSFamilies, facts.Distribution) {
		add(CompatibilityCheck{ID: "os", Name: "OS", Status: "FAIL", Expected: strings.Join(manifest.OSFamilies, ","), Actual: facts.OSFamily, Reason: "OS is not supported"})
	} else {
		add(CompatibilityCheck{ID: "os", Name: "OS", Status: "PASS", Actual: facts.Distribution})
	}
	if facts.Architecture == "" {
		add(CompatibilityCheck{ID: "arch", Name: "Architecture", Status: "BLOCKED", Reason: "host architecture facts are unavailable", Remediation: "refresh_host_facts"})
	} else if !containsFold(manifest.Architectures, facts.Architecture) {
		add(CompatibilityCheck{ID: "arch", Name: "Architecture", Status: "FAIL", Expected: strings.Join(manifest.Architectures, ","), Actual: facts.Architecture, Reason: "architecture is not supported"})
	} else {
		add(CompatibilityCheck{ID: "arch", Name: "Architecture", Status: "PASS", Actual: facts.Architecture})
	}
	if manifest.PackageManagers != nil && facts.PackageManager == "" {
		add(CompatibilityCheck{ID: "package-manager", Name: "Package manager", Status: "BLOCKED", Reason: "package manager facts are unavailable", Remediation: "refresh_host_facts"})
	} else if len(manifest.PackageManagers) > 0 && !containsFold(manifest.PackageManagers, facts.PackageManager) {
		add(CompatibilityCheck{ID: "package-manager", Name: "Package manager", Status: "FAIL", Expected: strings.Join(manifest.PackageManagers, ","), Actual: facts.PackageManager, Reason: "package manager is not supported"})
	} else {
		add(CompatibilityCheck{ID: "package-manager", Name: "Package manager", Status: "PASS", Actual: facts.PackageManager})
	}
	if facts.CPUCores > 0 {
		add(CompatibilityCheck{ID: "cpu", Name: "CPU", Status: "PASS", Actual: strconv.Itoa(facts.CPUCores)})
	}
	if facts.MemoryBytes > 0 && manifest.MinimumMemoryBytes > 0 && facts.MemoryBytes < manifest.MinimumMemoryBytes {
		add(CompatibilityCheck{ID: "memory", Name: "Memory", Status: "BLOCKED", Expected: strconv.FormatInt(manifest.MinimumMemoryBytes, 10), Actual: strconv.FormatInt(facts.MemoryBytes, 10), Reason: "memory is insufficient", Remediation: "increase_memory"})
	}
	if strings.EqualFold(result.NetworkMode, "OFFLINE") && !manifestOfflineSupported(manifest, version) {
		add(CompatibilityCheck{ID: "network", Name: "Network", Status: "BLOCKED", Actual: "OFFLINE", Reason: "software has no verified offline artifact", Remediation: "configure_internal_mirror"})
	}
	for _, port := range facts.OccupiedPorts {
		if containsInt(manifest.RequiredPorts, port) {
			add(CompatibilityCheck{ID: "port-" + strconv.Itoa(port), Name: "Port " + strconv.Itoa(port), Status: "BLOCKED", Actual: "occupied", Reason: "required port is already in use", Remediation: "free_port"})
		}
	}
	if result.Status == AvailabilityInstallable {
		if adapter, ok := PackageAdapterFor(manifest.ID); !ok || !containsString(adapter.Operations, "install") || len(adapter.HealthChecks) == 0 {
			result.Status = AvailabilityCatalogOnly
		}
	}
	return result
}

func manifestOfflineSupported(manifest PackageManifest, version string) bool {
	for _, candidate := range manifest.Versions {
		if candidate.Version == version {
			return len(candidate.Artifacts) > 0
		}
	}
	return false
}

func manifestHasVersion(manifest PackageManifest, version string) bool {
	for _, v := range manifest.Versions {
		if v.Version == version {
			return true
		}
	}
	return false
}
func normalizeNetworkMode(mode string) string {
	mode = strings.ToUpper(strings.TrimSpace(mode))
	if mode == "" {
		return "ONLINE"
	}
	if mode != "LIMITED" && mode != "OFFLINE" {
		return "ONLINE"
	}
	return mode
}
func containsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
}
func containsInt(values []int, target int) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// DependencyGraph keeps the graph small and deterministic. Optional edges are
// reported but do not block topological ordering.
type DependencyGraph struct{ manifests map[string]PackageManifest }

func NewDependencyGraph() *DependencyGraph {
	return &DependencyGraph{manifests: map[string]PackageManifest{}}
}
func (g *DependencyGraph) Add(manifest PackageManifest) error {
	if err := ValidateManifest(manifest); err != nil {
		return err
	}
	g.manifests[manifest.ID] = manifest
	return nil
}
func (g *DependencyGraph) Resolve(rootID, version string, installed map[string]string) (DependencyResolution, error) {
	if g == nil {
		return DependencyResolution{}, ErrUnsupportedSoftware
	}
	rootID = strings.TrimSpace(rootID)
	if _, ok := g.manifests[rootID]; !ok {
		return DependencyResolution{}, ErrUnsupportedSoftware
	}
	state := map[string]int{}
	order := []string{}
	nodes := map[string]DependencyNode{}
	stack := []string{}
	var visit func(string, string, DependencyType) error
	visit = func(id, requested string, kind DependencyType) error {
		if state[id] == 1 {
			cycle := append(append([]string(nil), stack...), id)
			return fmt.Errorf("%w: %s", ErrDependencyCycle, strings.Join(cycle, " -> "))
		}
		if state[id] == 2 {
			return nil
		}
		manifest, ok := g.manifests[id]
		if !ok {
			nodes[id] = DependencyNode{SoftwareID: id, State: DependencyMissing, Type: kind, Reason: "catalog entry is missing"}
			return ErrDependencyMissing
		}
		state[id] = 1
		stack = append(stack, id)
		selected := requested
		if selected == "" || selected == "*" {
			selected = manifest.RecommendedVersion
		}
		if !manifestHasVersion(manifest, selected) {
			nodes[id] = DependencyNode{SoftwareID: id, Version: selected, State: DependencyIncompatible, Type: kind, Reason: "version is not published"}
			return ErrDependencyIncompatible
		}
		for _, dep := range manifest.Dependencies {
			if dep.Type == DependencyConflict {
				if _, exists := installed[dep.SoftwareID]; exists {
					nodes[dep.SoftwareID] = DependencyNode{SoftwareID: dep.SoftwareID, State: DependencyConflictState, Type: dep.Type}
					return ErrDependencyConflict
				}
				continue
			}
			if err := visit(dep.SoftwareID, dep.VersionConstraint, dep.Type); err != nil && dep.Type == DependencyRequired {
				return err
			}
		}
		state[id] = 2
		stack = stack[:len(stack)-1]
		nodeState := DependencySatisfied
		if installed != nil {
			if got, exists := installed[id]; !exists || (selected != "*" && got != selected) {
				nodeState = DependencyMissing
			}
		}
		nodes[id] = DependencyNode{SoftwareID: id, Version: selected, State: nodeState, Type: kind}
		order = append(order, id)
		return nil
	}
	err := visit(rootID, version, DependencyRequired)
	result := DependencyResolution{Order: order}
	for _, node := range nodes {
		result.Nodes = append(result.Nodes, node)
		if node.State == DependencyMissing {
			result.Remediable = true
		}
	}
	sort.Slice(result.Nodes, func(i, j int) bool { return result.Nodes[i].SoftwareID < result.Nodes[j].SoftwareID })
	if err != nil {
		return result, err
	}
	return result, nil
}

func DefaultDependencyGraph() *DependencyGraph {
	g := NewDependencyGraph()
	for _, item := range ListCatalog() {
		_ = g.Add(BuildManifest(item))
	}
	return g
}

func validateArtifactRecord(value ArtifactRecord) error {
	if strings.TrimSpace(value.SoftwareID) == "" || strings.TrimSpace(value.Version) == "" || len(value.SHA256) != 64 {
		return ErrArtifactInvalid
	}
	for _, source := range value.Sources {
		// Catalogue validation is metadata-only. DNS availability must not
		// change whether a published version exists; execution still resolves
		// every selected source and redirect before making network requests.
		if _, err := validateArtifactURLSyntax(source.URL, source.Kind == "CUSTOM"); err != nil {
			return err
		}
	}
	return nil
}

// ValidateArtifactURL rejects local, link-local, metadata and non HTTP(S)
// targets. DNS is resolved before a download and redirects are revalidated.
func ValidateArtifactURL(raw string, allowHTTP bool) error {
	host, err := validateArtifactURLSyntax(raw, allowHTTP)
	if err != nil {
		return err
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return ErrArtifactSourceForbidden
	}
	for _, ip := range ips {
		if isPrivateOrLocalIP(ip) {
			return ErrArtifactSourceForbidden
		}
	}
	return nil
}

func validateArtifactURLSyntax(raw string, allowHTTP bool) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.User != nil || parsed.Hostname() == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", ErrArtifactSourceForbidden
	}
	if parsed.Scheme != "https" && !(allowHTTP && parsed.Scheme == "http") {
		return "", ErrArtifactSourceForbidden
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "metadata.google.internal" {
		return "", ErrArtifactSourceForbidden
	}
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateOrLocalIP(ip) {
			return "", ErrArtifactSourceForbidden
		}
	}
	return host, nil
}

func isPrivateOrLocalIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 169 && ip4[1] == 254 {
		return true
	}
	return false
}

type ArtifactManager struct {
	Root           string
	MaxBytes       int64
	MaxAge         time.Duration
	mu             sync.Mutex
	active         map[string]int
	flights        map[string]chan struct{}
	slots          chan struct{}
	downloadPolicy *artifactDownloadPolicy
}

func NewArtifactManager(root string, maxBytes int64, maxAge time.Duration) (*ArtifactManager, error) {
	if strings.TrimSpace(root) == "" {
		return nil, ErrArtifactPathInvalid
	}
	if maxBytes <= 0 {
		maxBytes = 20 << 30
	}
	if maxAge <= 0 {
		maxAge = 30 * 24 * time.Hour
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, err
	}
	return &ArtifactManager{Root: filepath.Clean(root), MaxBytes: maxBytes, MaxAge: maxAge, active: map[string]int{}, flights: map[string]chan struct{}{}, slots: make(chan struct{}, 2)}, nil
}

func ArtifactCacheKey(record ArtifactRecord) string {
	payload, _ := json.Marshal([]string{record.SoftwareID, record.Version, record.Platform, record.Architecture, record.Type, strings.ToLower(record.SHA256)})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
func (m *ArtifactManager) Acquire(record ArtifactRecord) string {
	key := ArtifactCacheKey(record)
	m.mu.Lock()
	m.active[key]++
	m.mu.Unlock()
	return key
}
func (m *ArtifactManager) Release(key string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.active[key] > 1 {
		m.active[key]--
	} else {
		delete(m.active, key)
	}
	m.mu.Unlock()
}

func (m *ArtifactManager) Download(ctx context.Context, record ArtifactRecord) (string, error) {
	if m == nil || strings.TrimSpace(m.Root) == "" {
		return "", ErrArtifactPathInvalid
	}
	if err := validateArtifactRecord(record); err != nil {
		return "", err
	}
	key := m.Acquire(record)
	defer m.Release(key)
	release, err := m.lockDownload(ctx, key)
	if err != nil {
		return "", err
	}
	defer release()
	destination := filepath.Join(m.Root, key+".artifact")
	if !pathWithin(m.Root, destination) {
		return "", ErrArtifactPathInvalid
	}
	if info, err := os.Stat(destination); err == nil && info.Mode().IsRegular() {
		if err := VerifyArtifactFile(destination, record); err == nil {
			return destination, nil
		} else {
			_ = os.Remove(destination)
		}
	}
	var last error
	sources := append([]ArtifactSource(nil), record.Sources...)
	sort.SliceStable(sources, func(i, j int) bool { return sources[i].Priority < sources[j].Priority })
	for _, source := range sources {
		if err := ValidateArtifactURL(source.URL, strings.EqualFold(source.Kind, "CUSTOM")); err != nil {
			last = err
			continue
		}
		if err := m.downloadOne(ctx, source.URL, destination+".part", record); err != nil {
			last = err
			continue
		}
		return destination, nil
	}
	if last == nil {
		last = ErrArtifactUnavailable
	}
	return "", last
}

func VerifyArtifactFile(path string, record ArtifactRecord) error {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ErrArtifactUnavailable
	}
	if record.Size > 0 && info.Size() != record.Size {
		return ErrArtifactChecksumMismatch
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), record.SHA256) {
		return ErrArtifactChecksumMismatch
	}
	return nil
}

func (m *ArtifactManager) Cleanup(now time.Time) error {
	if m == nil {
		return nil
	}
	entries, err := os.ReadDir(m.Root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(m.Root, entry.Name())
		info, statErr := entry.Info()
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		name := entry.Name()
		key := ""
		for _, suffix := range []string{".artifact.part.json", ".artifact.part", ".artifact"} {
			if strings.HasSuffix(name, suffix) {
				key = strings.TrimSuffix(name, suffix)
				break
			}
		}
		// Ignore unowned files; maintenance only manages digest-keyed artifacts.
		if len(key) != 64 {
			continue
		}
		if _, decodeErr := hex.DecodeString(key); decodeErr != nil {
			continue
		}
		m.mu.Lock()
		busy := m.active[key] > 0
		if busy || now.Sub(info.ModTime()) < m.MaxAge {
			m.mu.Unlock()
			continue
		}
		removeErr := os.Remove(path)
		m.mu.Unlock()
		if removeErr != nil {
			return removeErr
		}
	}
	return m.trimToLimit()
}

// trimToLimit removes the oldest idle packages while the cache is over MaxBytes.
func (m *ArtifactManager) trimToLimit() error {
	entries, err := os.ReadDir(m.Root)
	if err != nil {
		return err
	}
	type cached struct {
		name, key string
		size      int64
		modified  time.Time
	}
	var files []cached
	total := int64(0)
	for _, entry := range entries {
		info, statErr := entry.Info()
		if statErr != nil || !info.Mode().IsRegular() || !strings.HasSuffix(entry.Name(), ".artifact") {
			continue
		}
		key := strings.TrimSuffix(entry.Name(), ".artifact")
		if len(key) != 64 {
			continue
		}
		total += info.Size()
		files = append(files, cached{name: entry.Name(), key: key, size: info.Size(), modified: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modified.Before(files[j].modified) })
	for _, file := range files {
		if total <= m.MaxBytes {
			break
		}
		m.mu.Lock()
		if m.active[file.key] > 0 {
			m.mu.Unlock()
			continue
		}
		removeErr := os.Remove(filepath.Join(m.Root, file.name))
		m.mu.Unlock()
		if removeErr != nil {
			return removeErr
		}
		total -= file.size
	}
	return nil
}

func pathWithin(root, candidate string) bool {
	root, candidate = filepath.Clean(root), filepath.Clean(candidate)
	relative, err := filepath.Rel(root, candidate)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator)) && !filepath.IsAbs(relative)
}
