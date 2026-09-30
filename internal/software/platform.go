package software

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var ErrPlatformSnapshotUnavailable = errors.New("platform snapshot store is unavailable")

// Platform is the normalized target description used by software resolution.
// Keeping this model in the software domain prevents OS-specific branches from
// leaking into HTTP handlers, React or the AI planner.
type Platform struct {
	HostID              string `json:"hostId,omitempty"`
	OSFamily            string `json:"osFamily"`
	Distribution        string `json:"distribution"`
	DistributionVersion string `json:"distributionVersion"`
	Architecture        string `json:"architecture"`
	PackageManager      string `json:"packageManager"`
	Kernel              string `json:"kernel,omitempty"`
	InitSystem          string `json:"initSystem,omitempty"`
	ContainerRuntime    string `json:"containerRuntime,omitempty"`
	CheckedAt           string `json:"checkedAt,omitempty"`
	Source              string `json:"source,omitempty"`
}

// PlatformFacts is the small live identity payload supplied by an Agent or a
// bounded SSH probe. It intentionally excludes inventories and command output.
type PlatformFacts struct {
	OS               string
	OSVersion        string
	Architecture     string
	Kernel           string
	PackageManager   string
	InitSystem       string
	ContainerRuntime string
}

var versionPattern = regexp.MustCompile(`(?:stream\s*)?(\d+(?:\.\d+)?)`)

// DetectPlatform normalizes the operator-entered host OS metadata. Live agent
// identity can enrich this value later; the resolver is deterministic when a
// host only has its persisted OS string, which keeps catalog rendering fast.
func DetectPlatform(host hosts.Host) Platform {
	return DetectPlatformFromFacts(host, PlatformFacts{}, "host")
}

func DetectPlatformFromFacts(host hosts.Host, facts PlatformFacts, source string) Platform {
	raw := strings.TrimSpace(facts.OS)
	if raw == "" {
		raw = strings.TrimSpace(host.OS)
	}
	if strings.TrimSpace(facts.OSVersion) != "" && !strings.Contains(strings.ToLower(raw), strings.ToLower(strings.TrimSpace(facts.OSVersion))) {
		raw += " " + strings.TrimSpace(facts.OSVersion)
	}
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
	if strings.TrimSpace(facts.Architecture) != "" {
		arch := strings.ToLower(strings.TrimSpace(facts.Architecture))
		if strings.Contains(arch, "aarch64") || strings.Contains(arch, "arm64") {
			p.Architecture = "arm64"
		} else if strings.Contains(arch, "x86_64") || strings.Contains(arch, "amd64") || strings.Contains(arch, "x86") {
			p.Architecture = "amd64"
		}
	}
	if strings.TrimSpace(facts.PackageManager) != "" {
		p.PackageManager = strings.ToLower(strings.TrimSpace(facts.PackageManager))
	}
	if strings.TrimSpace(facts.Kernel) != "" {
		p.Kernel = strings.TrimSpace(facts.Kernel)
	}
	if strings.TrimSpace(facts.InitSystem) != "" {
		p.InitSystem = strings.TrimSpace(facts.InitSystem)
	}
	if strings.TrimSpace(facts.ContainerRuntime) != "" {
		p.ContainerRuntime = strings.TrimSpace(facts.ContainerRuntime)
	}
	p.HostID = host.ID
	p.Source = strings.TrimSpace(source)
	if p.Source == "" {
		p.Source = "host"
	}
	p.CheckedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return p
}

func parseDirectPlatformProbe(output string, host hosts.Host) (Platform, error) {
	fields := strings.Split(strings.TrimSpace(output), "\t")
	if len(fields) != 7 || fields[0] != "SP_PLATFORM" {
		return Platform{}, errors.New("direct platform probe response is invalid")
	}
	platform := DetectPlatformFromFacts(host, PlatformFacts{
		OS:             strings.TrimSpace(fields[1]),
		OSVersion:      strings.TrimSpace(fields[2]),
		Architecture:   strings.TrimSpace(fields[3]),
		Kernel:         strings.TrimSpace(fields[4]),
		PackageManager: strings.TrimSpace(fields[5]),
		InitSystem:     strings.TrimSpace(fields[6]),
	}, "ssh")
	if platform.OSFamily == "unknown" || platform.Architecture == "unknown" || platform.PackageManager == "unknown" {
		return Platform{}, errors.New("direct platform probe returned unsupported host facts")
	}
	return platform, nil
}

type platformSnapshot struct {
	value     Platform
	checkedAt time.Time
}

// PlatformSnapshotCache avoids repeating OS identity probes while a user moves
// between Software, Docker and workspace pages. Callers can force a refresh
// after reconnect or an explicit operator refresh action.
type PlatformSnapshotCache struct {
	mu    sync.Mutex
	ttl   time.Duration
	items map[string]platformSnapshot
}

// PlatformSnapshotStore persists the last bounded platform probe so a process
// restart does not force every Software page to probe the same host again.
type PlatformSnapshotStore interface {
	Load(context.Context, string) (Platform, bool, error)
	Save(context.Context, Platform) error
}

type SQLitePlatformSnapshotStore struct{ db *sql.DB }

func NewSQLitePlatformSnapshotStore(db *sql.DB) *SQLitePlatformSnapshotStore {
	return &SQLitePlatformSnapshotStore{db: db}
}

func (s *SQLitePlatformSnapshotStore) Load(ctx context.Context, hostID string) (Platform, bool, error) {
	if s == nil || s.db == nil {
		return Platform{}, false, ErrPlatformSnapshotUnavailable
	}
	var value Platform
	var checkedAt, source string
	err := s.db.QueryRowContext(ctx, `SELECT distribution, distribution_version, architecture, package_manager, kernel, init_system, container_runtime, checked_at, source FROM host_platform_snapshots WHERE host_id=?`, strings.TrimSpace(hostID)).Scan(&value.Distribution, &value.DistributionVersion, &value.Architecture, &value.PackageManager, &value.Kernel, &value.InitSystem, &value.ContainerRuntime, &checkedAt, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return Platform{}, false, nil
	}
	if err != nil {
		return Platform{}, false, err
	}
	value.HostID = strings.TrimSpace(hostID)
	value.CheckedAt = checkedAt
	value.Source = source
	value.OSFamily = platformFamily(value.Distribution)
	return value, true, nil
}

func (s *SQLitePlatformSnapshotStore) Save(ctx context.Context, value Platform) error {
	if s == nil || s.db == nil {
		return ErrPlatformSnapshotUnavailable
	}
	if strings.TrimSpace(value.HostID) == "" {
		return ErrPlatformSnapshotUnavailable
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO host_platform_snapshots(host_id, distribution, distribution_version, architecture, package_manager, kernel, init_system, container_runtime, checked_at, source) VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(host_id) DO UPDATE SET distribution=excluded.distribution, distribution_version=excluded.distribution_version, architecture=excluded.architecture, package_manager=excluded.package_manager, kernel=excluded.kernel, init_system=excluded.init_system, container_runtime=excluded.container_runtime, checked_at=excluded.checked_at, source=excluded.source`, value.HostID, value.Distribution, value.DistributionVersion, value.Architecture, value.PackageManager, value.Kernel, value.InitSystem, value.ContainerRuntime, value.CheckedAt, value.Source)
	return err
}

func platformFamily(distribution string) string {
	if strings.EqualFold(distribution, "windows") {
		return "windows"
	}
	for _, linux := range []string{"ubuntu", "debian", "rocky", "almalinux", "alibaba-cloud-linux", "rhel", "centos"} {
		if strings.EqualFold(distribution, linux) {
			return "linux"
		}
	}
	return "unknown"
}

func NewPlatformSnapshotCache(ttl time.Duration) *PlatformSnapshotCache {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &PlatformSnapshotCache{ttl: ttl, items: map[string]platformSnapshot{}}
}

func (c *PlatformSnapshotCache) Resolve(host hosts.Host, facts PlatformFacts, source string, refresh bool) Platform {
	if c == nil {
		return DetectPlatformFromFacts(host, facts, source)
	}
	now := time.Now()
	c.mu.Lock()
	if !refresh {
		if item, ok := c.items[host.ID]; ok && now.Sub(item.checkedAt) < c.ttl {
			c.mu.Unlock()
			return item.value
		}
	}
	value := DetectPlatformFromFacts(host, facts, source)
	c.items[host.ID] = platformSnapshot{value: value, checkedAt: now}
	c.mu.Unlock()
	return value
}

func (c *PlatformSnapshotCache) Invalidate(hostID string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	delete(c.items, strings.TrimSpace(hostID))
	c.mu.Unlock()
}

// SupportedVersions returns catalog versions that are valid for the detected
// platform. System packages are intentionally retained as a valid option; the
// executor remains responsible for the final live preflight.
func SupportedVersions(host hosts.Host, item Software) []string {
	return SupportedVersionsOnPlatform(item, DetectPlatform(host))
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
	HostID         string               `json:"hostId"`
	Platform       Platform             `json:"platform"`
	SoftwareID     string               `json:"softwareId,omitempty"`
	Supported      bool                 `json:"supported"`
	Status         Availability         `json:"status"`
	Checks         []CompatibilityCheck `json:"checks,omitempty"`
	Remediations   []string             `json:"remediations,omitempty"`
	NetworkMode    string               `json:"networkMode,omitempty"`
	Versions       []string             `json:"versions"`
	Recommended    string               `json:"recommended,omitempty"`
	Reason         string               `json:"reason,omitempty"`
	InstallMethod  string               `json:"installMethod,omitempty"`
	ArtifactSource string               `json:"artifactSource,omitempty"`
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
	return ResolveCompatibilityOnPlatform(host, softwareID, requestedVersion, DetectPlatform(host))
}

// ResolveCompatibilityOnPlatform uses an authorized, current platform probe
// when available. The persisted Host OS string alone may not contain
// architecture or distribution version and must not make supported software
// appear unavailable.
func ResolveCompatibilityOnPlatform(host hosts.Host, softwareID, requestedVersion string, platform Platform) (Compatibility, error) {
	item, ok := GetSoftware(softwareID)
	if !ok {
		return Compatibility{}, ErrUnsupportedSoftware
	}
	if platform.HostID == "" {
		platform.HostID = host.ID
	}
	result := Compatibility{HostID: host.ID, SoftwareID: item.ID, Platform: platform, InstallMethod: item.InstallMethod, NetworkMode: "ONLINE"}
	result.Versions = SupportedVersionsOnPlatform(item, platform)
	if len(result.Versions) == 0 {
		result.Status = AvailabilityUnsupported
		result.Reason = "software is not published for this platform"
		return result, nil
	}
	result.Recommended = item.LatestVersion
	if result.Recommended == "" {
		result.Recommended = item.DefaultVersion
	}
	selected := strings.TrimSpace(requestedVersion)
	if selected == "" {
		selected = result.Recommended
	}
	facts := HostFacts{OSFamily: platform.OSFamily, Distribution: platform.Distribution, DistributionVersion: platform.DistributionVersion, Kernel: platform.Kernel, Architecture: platform.Architecture, PackageManager: platform.PackageManager, NetworkMode: "ONLINE"}
	report := EvaluateCompatibility(BuildManifest(item), selected, facts)
	result.Status, result.Checks, result.Remediations, result.NetworkMode = report.Status, report.Checks, report.Remediations, report.NetworkMode
	result.Supported = report.Status == AvailabilityInstallable
	if !result.Supported && result.Reason == "" {
		result.Reason = "software compatibility checks did not pass"
	}
	return result, nil
}

func SupportedVersionsOnPlatform(item Software, platform Platform) []string {
	if platform.OSFamily == "unknown" || platform.Architecture == "unknown" || platform.OSFamily == "windows" {
		return nil
	}
	if len(item.SupportedArch) > 0 && !containsPlatform(item.SupportedArch, platform.Architecture) {
		return nil
	}
	if len(item.OSVersions) > 0 && !containsPlatform(item.OSVersions, "all-supported-releases") {
		release := strings.ToLower(platform.Distribution + platform.DistributionVersion)
		if !containsPlatform(item.OSVersions, platform.Distribution) && !containsPlatform(item.OSVersions, release) {
			return nil
		}
	}
	if len(item.SupportedOS) == 0 {
		return append([]string(nil), item.Versions...)
	}
	for _, family := range item.SupportedOS {
		if strings.EqualFold(family, platform.OSFamily) || strings.EqualFold(family, platform.Distribution) || (strings.EqualFold(family, "linux") && platform.OSFamily == "linux") {
			return append([]string(nil), item.Versions...)
		}
	}
	return nil
}
