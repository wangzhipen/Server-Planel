// Package installer contains the V1.1 bootstrap lifecycle.  It deliberately
// keeps platform side effects behind small interfaces so a fresh-machine
// installer can be exercised in a disposable fixture without touching the
// developer's host.
package installer

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"
)

type ErrorCode string

const (
	ErrUnsupportedOS           ErrorCode = "UNSUPPORTED_OS"
	ErrUnsupportedArch         ErrorCode = "UNSUPPORTED_ARCH"
	ErrInsufficientMemory      ErrorCode = "INSUFFICIENT_MEMORY"
	ErrInsufficientDisk        ErrorCode = "INSUFFICIENT_DISK"
	ErrPortInUse               ErrorCode = "PORT_IN_USE"
	ErrFirewallBlocked         ErrorCode = "FIREWALL_BLOCKED"
	ErrMirrorUnavailable       ErrorCode = "MIRROR_UNAVAILABLE"
	ErrDependencyInstallFailed ErrorCode = "DEPENDENCY_INSTALL_FAILED"
	ErrPostgresInstallFailed   ErrorCode = "POSTGRES_INSTALL_FAILED"
	ErrPostgresInitFailed      ErrorCode = "POSTGRES_INIT_FAILED"
	ErrDatabaseCreateFailed    ErrorCode = "DATABASE_CREATE_FAILED"
	ErrSchemaMigrationFailed   ErrorCode = "SCHEMA_MIGRATION_FAILED"
	ErrReleaseDownloadFailed   ErrorCode = "RELEASE_DOWNLOAD_FAILED"
	ErrReleaseChecksumFailed   ErrorCode = "RELEASE_CHECKSUM_FAILED"
	ErrPrometheusInstallFailed ErrorCode = "PROMETHEUS_INSTALL_FAILED"
	ErrPanelStartFailed        ErrorCode = "PANEL_START_FAILED"
	ErrPanelHealthFailed       ErrorCode = "PANEL_HEALTH_FAILED"
	ErrPanelReadyFailed        ErrorCode = "PANEL_READY_FAILED"
	ErrBackupFailed            ErrorCode = "BACKUP_FAILED"
	ErrRestoreFailed           ErrorCode = "RESTORE_FAILED"
	ErrRollbackFailed          ErrorCode = "ROLLBACK_FAILED"
	ErrInvalidConfiguration    ErrorCode = "INVALID_CONFIGURATION"
	ErrConfirmationRequired    ErrorCode = "CONFIRMATION_REQUIRED"
	ErrPreexistingResource     ErrorCode = "PREEXISTING_RESOURCE_PROTECTED"
	ErrNotImplemented          ErrorCode = "NOT_IMPLEMENTED"
)

type InstallerError struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
	Cause   error     `json:"-"`
}

func (e *InstallerError) Error() string {
	if e == nil {
		return ""
	}
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *InstallerError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func wrap(code ErrorCode, message string, cause error) error {
	return &InstallerError{Code: code, Message: message, Cause: cause}
}

type Status string

const (
	StatusPending    Status = "PENDING"
	StatusRunning    Status = "RUNNING"
	StatusSuccess    Status = "SUCCESS"
	StatusFailed     Status = "FAILED"
	StatusRolledBack Status = "ROLLED_BACK"
)

type Operation string

const (
	OperationInstall    Operation = "install"
	OperationUpdate     Operation = "update"
	OperationInitialize Operation = "initialize"
	OperationUninstall  Operation = "uninstall"
	OperationBackup     Operation = "backup"
	OperationRestore    Operation = "restore"
)

type Step struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Number      int    `json:"number"`
	Total       int    `json:"total"`
	Destructive bool   `json:"destructive,omitempty"`
}

type JournalEntry struct {
	InstallationID string    `json:"installationId"`
	Operation      Operation `json:"operation"`
	Version        string    `json:"version,omitempty"`
	Step           string    `json:"step"`
	Status         Status    `json:"status"`
	StartedAt      time.Time `json:"startedAt,omitempty"`
	FinishedAt     time.Time `json:"finishedAt,omitempty"`
	ErrorCode      ErrorCode `json:"errorCode,omitempty"`
	ErrorMessage   string    `json:"errorMessage,omitempty"`
}

type InventoryRecord struct {
	Component        string    `json:"component"`
	Version          string    `json:"version,omitempty"`
	InstalledByPanel bool      `json:"installedByPanel"`
	Preexisting      bool      `json:"preexisting"`
	Path             string    `json:"path,omitempty"`
	Service          string    `json:"service,omitempty"`
	ConfigPath       string    `json:"configPath,omitempty"`
	PackageName      string    `json:"packageName,omitempty"`
	RecordedAt       time.Time `json:"recordedAt"`
}

type Config struct {
	ListenAddress  string `json:"listenAddress"`
	HTTPPort       int    `json:"httpPort"`
	HTTPSPort      int    `json:"httpsPort"`
	AdminUsername  string `json:"adminUsername"`
	DatabaseMode   string `json:"databaseMode"`
	PrometheusMode string `json:"prometheusMode"`
	MirrorProfile  string `json:"mirrorProfile"`
	RelayEnabled   bool   `json:"relayEnabled"`
	ReleaseChannel string `json:"releaseChannel"`
}

var safeIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func (c Config) Validate() error {
	if strings.TrimSpace(c.ListenAddress) == "" {
		c.ListenAddress = "0.0.0.0"
	}
	if net.ParseIP(strings.TrimSpace(c.ListenAddress)) == nil && !safeIdentifier.MatchString(strings.TrimSpace(c.ListenAddress)) {
		return wrap(ErrInvalidConfiguration, "监听地址格式不安全", nil)
	}
	if c.HTTPPort < 1 || c.HTTPPort > 65535 || c.HTTPSPort < 1 || c.HTTPSPort > 65535 {
		return wrap(ErrInvalidConfiguration, "端口必须在 1-65535 范围内", nil)
	}
	if c.HTTPPort == c.HTTPSPort {
		return wrap(ErrInvalidConfiguration, "HTTP 与 HTTPS 端口不能相同", nil)
	}
	if !safeIdentifier.MatchString(strings.TrimSpace(c.AdminUsername)) || strings.EqualFold(c.AdminUsername, "root") {
		return wrap(ErrInvalidConfiguration, "管理员用户名格式不安全", nil)
	}
	if c.DatabaseMode == "" {
		c.DatabaseMode = "managed"
	}
	if c.PrometheusMode == "" {
		c.PrometheusMode = "managed"
	}
	if c.ReleaseChannel == "" {
		c.ReleaseChannel = "stable"
	}
	if !containsFold([]string{"managed", "existing"}, c.DatabaseMode) {
		return wrap(ErrInvalidConfiguration, "数据库模式不支持", nil)
	}
	if !containsFold([]string{"managed", "external"}, c.PrometheusMode) {
		return wrap(ErrInvalidConfiguration, "Prometheus 模式不支持", nil)
	}
	if !containsFold([]string{"stable", "beta", "dev"}, c.ReleaseChannel) {
		return wrap(ErrInvalidConfiguration, "发布通道不支持", nil)
	}
	return nil
}

func (c Config) WithDefaults() Config {
	if strings.TrimSpace(c.ListenAddress) == "" {
		c.ListenAddress = "0.0.0.0"
	}
	if c.HTTPPort == 0 {
		c.HTTPPort = 8080
	}
	if c.HTTPSPort == 0 {
		c.HTTPSPort = 8443
	}
	if strings.TrimSpace(c.AdminUsername) == "" {
		c.AdminUsername = "admin"
	}
	if c.DatabaseMode == "" {
		c.DatabaseMode = "managed"
	}
	if c.PrometheusMode == "" {
		c.PrometheusMode = "managed"
	}
	if c.MirrorProfile == "" {
		c.MirrorProfile = "CN_FAST"
	}
	if c.ReleaseChannel == "" {
		c.ReleaseChannel = "stable"
	}
	return c
}

func containsFold(values []string, value string) bool {
	for _, v := range values {
		if strings.EqualFold(v, strings.TrimSpace(value)) {
			return true
		}
	}
	return false
}

type OSInfo struct {
	Distribution string `json:"distribution"`
	Version      string `json:"version"`
	Kernel       string `json:"kernel"`
	Architecture string `json:"architecture"`
	Supported    bool   `json:"supported"`
}

type ResourceInfo struct {
	CPUCores    int   `json:"cpuCores"`
	MemoryBytes int64 `json:"memoryBytes"`
	DiskBytes   int64 `json:"diskBytes"`
}

type PreflightReport struct {
	OS                OSInfo             `json:"os"`
	Resources         ResourceInfo       `json:"resources"`
	DNSReachable      bool               `json:"dnsReachable"`
	InternetReachable bool               `json:"internetReachable"`
	PackageManager    string             `json:"packageManager"`
	Systemd           bool               `json:"systemd"`
	Ports             map[int]PortStatus `json:"ports"`
	Firewall          FirewallStatus     `json:"firewall"`
	Checks            []Check            `json:"checks"`
	Status            string             `json:"status"`
}

type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}
type PortStatus struct {
	Port      int    `json:"port"`
	Available bool   `json:"available"`
	Owner     string `json:"owner,omitempty"`
}
type FirewallStatus struct {
	Managed           bool         `json:"managed"`
	Allowed           map[int]bool `json:"allowed"`
	NeedsConfirmation bool         `json:"needsConfirmation"`
	// ChangesConfirmed is set when the ports needed confirmation and the
	// operator explicitly consented, so the installer must open them.
	ChangesConfirmed bool `json:"changesConfirmed,omitempty"`
}

type ReleaseManifest struct {
	Version                 string            `json:"version"`
	Commit                  string            `json:"commit"`
	BuildTime               string            `json:"buildTime"`
	Platform                string            `json:"platform"`
	Arch                    string            `json:"arch"`
	BackendArtifact         string            `json:"backendArtifact"`
	FrontendArtifact        string            `json:"frontendArtifact"`
	BinaryHash              string            `json:"binaryHash"`
	FrontendHash            string            `json:"frontendHash"`
	ContractHash            string            `json:"contractHash"`
	SchemaVersion           int               `json:"schemaVersion"`
	MinimumInstallerVersion string            `json:"minimumInstallerVersion"`
	PrometheusRequirement   string            `json:"prometheusRequirement"`
	MigrationMetadata       map[string]string `json:"migrationMetadata,omitempty"`
}

func (m ReleaseManifest) Validate() error {
	if !safeIdentifier.MatchString(strings.TrimSpace(m.Version)) {
		return wrap(ErrInvalidConfiguration, "release version 不安全", nil)
	}
	if strings.TrimSpace(m.Commit) == "" || strings.TrimSpace(m.BinaryHash) == "" || !isSHA256(m.BinaryHash) {
		return wrap(ErrReleaseChecksumFailed, "release manifest 缺少有效 binary sha256", nil)
	}
	if m.FrontendHash != "" && !isSHA256(m.FrontendHash) {
		return wrap(ErrReleaseChecksumFailed, "release manifest frontend sha256 无效", nil)
	}
	if m.SchemaVersion < 1 {
		return wrap(ErrInvalidConfiguration, "schema version 无效", nil)
	}
	return nil
}

func isSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

var ErrAlreadyInstalled = errors.New("already installed")
