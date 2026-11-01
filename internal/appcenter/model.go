package appcenter

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	ErrInvalidTemplate      = errors.New("application template is invalid")
	ErrTemplateNotFound     = errors.New("application template does not exist")
	ErrInstanceNotFound     = errors.New("application instance does not exist")
	ErrPermissionDenied     = errors.New("application operation permission denied")
	ErrConfirmation         = errors.New("application operation confirmation is required")
	ErrPreflightBlocked     = errors.New("application preflight is blocked")
	ErrInvalidConfiguration = errors.New("application configuration is invalid")
	ErrInvalidAction        = errors.New("application action is invalid")
	ErrConflict             = errors.New("application resource conflict")
	ErrUnsupported          = errors.New("application operation is unsupported")
	ErrNoNewerVersion       = errors.New("application is already on the latest version")
	ErrNoRollbackTarget     = errors.New("application has no earlier version to roll back to")
)

const (
	InstanceDraft        = "draft"
	InstanceInstalling   = "installing"
	InstanceRunning      = "running"
	InstanceDegraded     = "degraded"
	InstanceStopped      = "stopped"
	InstanceUpdating     = "updating"
	InstanceFailed       = "failed"
	InstanceRollingBack  = "rolling_back"
	InstanceUninstalling = "uninstalling"
	InstanceRemoved      = "removed"
)

var safeKey = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)

// AppTemplate is the product-layer description of an installable application.
// It contains declarative metadata only; executable behavior lives behind the
// Deployment Engine interface.
type AppTemplate struct {
	ID                   string               `json:"id"`
	Slug                 string               `json:"slug"`
	Name                 string               `json:"name"`
	Description          string               `json:"description"`
	Category             string               `json:"category"`
	Icon                 string               `json:"icon,omitempty"`
	Publisher            string               `json:"publisher"`
	Official             bool                 `json:"official"`
	RuntimeType          string               `json:"runtimeType"`
	Architecture         []string             `json:"architecture"`
	SupportedOS          []string             `json:"supportedOS"`
	RequiredCapabilities []string             `json:"requiredCapabilities"`
	MinimumResources     ResourceRequirements `json:"minimumResources"`
	Ports                []PortSpec           `json:"ports"`
	Volumes              []VolumeSpec         `json:"volumes"`
	Variables            []ConfigField        `json:"variables"`
	Secrets              []ConfigField        `json:"secrets"`
	HealthCheck          HealthCheckSpec      `json:"healthCheck"`
	BackupSpec           BackupSpec           `json:"backupSpec"`
	Dependencies         []DependencySpec     `json:"dependencies"`
	Versions             []AppTemplateVersion `json:"versions"`
	Deployment           DeploymentSpec       `json:"deployment"`
	UpgradePolicy        string               `json:"upgradePolicy"`
	UninstallPolicy      string               `json:"uninstallPolicy"`
}

type AppTemplateVersion struct {
	Version      string `json:"version"`
	ReleaseNotes string `json:"releaseNotes,omitempty"`
	DeploymentID string `json:"deploymentId"`
}

type ResourceRequirements struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
	Disk   string `json:"disk"`
}

type PortSpec struct {
	Name          string `json:"name"`
	Protocol      string `json:"protocol"`
	ContainerPort int    `json:"containerPort"`
	DefaultPort   int    `json:"defaultPort"`
	Mutable       bool   `json:"mutable"`
	Description   string `json:"description,omitempty"`
}

type VolumeSpec struct {
	Name          string   `json:"name"`
	ContainerPath string   `json:"containerPath"`
	DefaultPath   string   `json:"defaultPath"`
	AllowedRoots  []string `json:"allowedRoots"`
	Persistent    bool     `json:"persistent"`
	Mutable       bool     `json:"mutable"`
	// BrokerProjectSource selects a closed broker-owned source directory. The
	// value is internal template metadata and is never returned by the API.
	BrokerProjectSource string `json:"-"`
}

type ConfigField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Type        string   `json:"type"`
	Required    bool     `json:"required"`
	Mutable     bool     `json:"mutable"`
	Default     any      `json:"default,omitempty"`
	Options     []string `json:"options,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
}

type HealthCheckSpec struct {
	Type     string `json:"type"`
	Path     string `json:"path,omitempty"`
	Port     int    `json:"port,omitempty"`
	Service  string `json:"service,omitempty"`
	Interval int    `json:"intervalSeconds"`
}

// BackupSpec is a closed, declarative application data contract. Paths are
// resolved from the instance's validated volume bindings; templates cannot
// inject shell hooks or arbitrary filesystem roots.
type BackupSpec struct {
	IncludeCompose       bool     `json:"includeCompose"`
	IncludeConfiguration bool     `json:"includeConfiguration"`
	VolumeNames          []string `json:"volumeNames"`
	RequiresQuiesce      bool     `json:"requiresQuiesce"`
}

type DependencySpec struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type DeploymentSpec struct {
	ManifestID    string            `json:"manifestId"`
	ComposeFile   string            `json:"composeFile"`
	Labels        map[string]string `json:"labels"`
	ProjectPrefix string            `json:"projectPrefix"`
}

type AppConfiguration struct {
	Values     map[string]any `json:"values"`
	SecretKeys []string       `json:"secretKeys"`
	UpdatedAt  string         `json:"updatedAt,omitempty"`
}

type PortBinding struct {
	Name          string `json:"name"`
	Protocol      string `json:"protocol"`
	ContainerPort int    `json:"containerPort"`
	HostPort      int    `json:"hostPort"`
}

type VolumeBinding struct {
	Name          string `json:"name"`
	ContainerPath string `json:"containerPath"`
	HostPath      string `json:"hostPath"`
	Persistent    bool   `json:"persistent"`
	// StorageMode is empty for the legacy validated host-path storage. The
	// broker_project mode keeps application data below the root-owned managed
	// project store and deliberately has no host path exposed to File APIs.
	StorageMode string `json:"storageMode,omitempty"`
}

const VolumeStorageBrokerProject = "broker_project"

type AppHealth struct {
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
	CheckedAt string `json:"checkedAt,omitempty"`
}

type AppInstance struct {
	ID               string           `json:"id"`
	TemplateID       string           `json:"templateId"`
	TemplateVersion  string           `json:"templateVersion"`
	Name             string           `json:"name"`
	HostID           string           `json:"hostId"`
	DeploymentTaskID string           `json:"deploymentTaskId,omitempty"`
	Status           string           `json:"status"`
	RuntimeType      string           `json:"runtimeType"`
	ComposeProject   string           `json:"composeProject,omitempty"`
	ComposeFile      string           `json:"composeFile,omitempty"`
	Ports            []PortBinding    `json:"ports"`
	Volumes          []VolumeBinding  `json:"volumes"`
	Configuration    AppConfiguration `json:"configuration"`
	Health           AppHealth        `json:"health"`
	CreatedAt        string           `json:"createdAt"`
	UpdatedAt        string           `json:"updatedAt"`
}

type AppDeployment struct {
	ID          string `json:"id"`
	InstanceID  string `json:"instanceId"`
	TaskID      string `json:"taskId,omitempty"`
	Operation   string `json:"operation"`
	FromVersion string `json:"fromVersion,omitempty"`
	ToVersion   string `json:"toVersion,omitempty"`
	Status      string `json:"status"`
	Error       string `json:"error,omitempty"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

type PreflightCheck struct {
	Key        string `json:"key"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
	Suggestion string `json:"suggestion,omitempty"`
}

type PortConflict struct {
	Port      int    `json:"port"`
	Protocol  string `json:"protocol"`
	Occupier  string `json:"occupier,omitempty"`
	Suggested int    `json:"suggestedPort,omitempty"`
}

type PreflightResult struct {
	TemplateID    string           `json:"templateId"`
	HostID        string           `json:"hostId"`
	Status        string           `json:"status"`
	CanInstall    bool             `json:"canInstall"`
	Checks        []PreflightCheck `json:"checks"`
	PortConflicts []PortConflict   `json:"portConflicts"`
	Warnings      []string         `json:"warnings"`
	Errors        []string         `json:"errors"`
}

func (t AppTemplate) CurrentVersion() AppTemplateVersion {
	if len(t.Versions) == 0 {
		return AppTemplateVersion{}
	}
	versions := append([]AppTemplateVersion(nil), t.Versions...)
	sort.SliceStable(versions, func(i, j int) bool { return compareVersions(versions[i].Version, versions[j].Version) > 0 })
	return versions[0]
}

func compareVersions(left, right string) int {
	leftParts, rightParts := strings.FieldsFunc(strings.TrimSpace(left), func(r rune) bool { return r == '.' || r == '-' || r == '_' }), strings.FieldsFunc(strings.TrimSpace(right), func(r rune) bool { return r == '.' || r == '-' || r == '_' })
	for index := 0; index < len(leftParts) || index < len(rightParts); index++ {
		leftPart, rightPart := "0", "0"
		if index < len(leftParts) {
			leftPart = leftParts[index]
		}
		if index < len(rightParts) {
			rightPart = rightParts[index]
		}
		leftNumber, leftErr := strconv.Atoi(leftPart)
		rightNumber, rightErr := strconv.Atoi(rightPart)
		if leftErr == nil && rightErr == nil && leftNumber != rightNumber {
			if leftNumber > rightNumber {
				return 1
			}
			return -1
		}
		if leftPart != rightPart {
			if leftPart > rightPart {
				return 1
			}
			return -1
		}
	}
	return 0
}

func (t AppTemplate) Version(value string) (AppTemplateVersion, bool) {
	for _, item := range t.Versions {
		if item.Version == strings.TrimSpace(value) {
			return item, true
		}
	}
	return AppTemplateVersion{}, false
}

func (t AppTemplate) Validate() error {
	if !t.Official || strings.TrimSpace(t.ID) == "" || strings.TrimSpace(t.Slug) == "" || strings.TrimSpace(t.Name) == "" || strings.TrimSpace(t.Publisher) == "" {
		return ErrInvalidTemplate
	}
	if !safeKey.MatchString(t.ID) || !safeKey.MatchString(t.Slug) || len(t.Description) > 1000 || strings.ToLower(t.RuntimeType) != "docker-compose" {
		return ErrInvalidTemplate
	}
	if len(t.Versions) == 0 || strings.TrimSpace(t.Deployment.ManifestID) == "" || !strings.HasPrefix(path.Clean(t.Deployment.ComposeFile), "deployments/") {
		return ErrInvalidTemplate
	}
	seen := map[string]bool{}
	for _, item := range t.Versions {
		if strings.TrimSpace(item.Version) == "" || strings.TrimSpace(item.DeploymentID) == "" || seen[item.Version] {
			return ErrInvalidTemplate
		}
		seen[item.Version] = true
	}
	fieldKeys := map[string]bool{}
	for _, field := range append(append([]ConfigField{}, t.Variables...), t.Secrets...) {
		if !safeKey.MatchString(field.Key) || field.Label == "" || !validFieldType(field.Type) || fieldKeys[field.Key] {
			return ErrInvalidTemplate
		}
		fieldKeys[field.Key] = true
		// Secret fields are intentionally recognizable by schema type only;
		// their values never enter public configuration responses.
	}
	for _, port := range t.Ports {
		if !safeKey.MatchString(port.Name) || port.ContainerPort < 1 || port.ContainerPort > 65535 || port.DefaultPort < 1 || port.DefaultPort > 65535 || (port.Protocol != "tcp" && port.Protocol != "udp") {
			return ErrInvalidTemplate
		}
	}
	for _, volume := range t.Volumes {
		if !safeKey.MatchString(volume.Name) || !validAbsolutePath(volume.ContainerPath) || !validAbsolutePath(volume.DefaultPath) || !pathAllowed(volume.DefaultPath, volume.AllowedRoots) {
			return ErrInvalidTemplate
		}
	}
	if t.BackupSpec.IncludeCompose == false && t.BackupSpec.IncludeConfiguration == false && len(t.BackupSpec.VolumeNames) == 0 {
		return ErrInvalidTemplate
	}
	backupVolumes := map[string]bool{}
	for _, volume := range t.Volumes {
		backupVolumes[volume.Name] = volume.Persistent
	}
	seenBackupVolumes := map[string]bool{}
	for _, name := range t.BackupSpec.VolumeNames {
		if !safeKey.MatchString(name) || seenBackupVolumes[name] || !backupVolumes[name] {
			return ErrInvalidTemplate
		}
		seenBackupVolumes[name] = true
	}
	if t.HealthCheck.Type != "http" && t.HealthCheck.Type != "tcp" && t.HealthCheck.Type != "container" {
		return ErrInvalidTemplate
	}
	if t.HealthCheck.Type == "http" && t.HealthCheck.Path == "" {
		return ErrInvalidTemplate
	}
	return nil
}

func validFieldType(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "string", "number", "boolean", "enum", "port", "path", "domain", "password", "secret", "token", "size":
		return true
	default:
		return false
	}
}

func validAbsolutePath(value string) bool {
	clean := path.Clean(strings.TrimSpace(value))
	return strings.HasPrefix(clean, "/") && clean != "/" && !strings.Contains(value, "..")
}

func pathAllowed(value string, roots []string) bool {
	clean := path.Clean(value)
	for _, root := range roots {
		root = path.Clean(strings.TrimSpace(root))
		if clean == root || (root != "." && strings.HasPrefix(clean, root+"/")) {
			return true
		}
	}
	return false
}

func normalizeEndpoint(value string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.Host == "" || parsed.Fragment != "" {
		return "", ErrInvalidConfiguration
	}
	return parsed.String(), nil
}

func containsSecretText(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range []string{"password", "token", "secret", "access_key", "authorization", "private_key"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func cloneTemplate(item AppTemplate) AppTemplate {
	result := item
	result.Architecture = append([]string(nil), item.Architecture...)
	result.SupportedOS = append([]string(nil), item.SupportedOS...)
	result.RequiredCapabilities = append([]string(nil), item.RequiredCapabilities...)
	result.Ports = append([]PortSpec(nil), item.Ports...)
	result.Volumes = append([]VolumeSpec(nil), item.Volumes...)
	result.Variables = append([]ConfigField(nil), item.Variables...)
	result.Secrets = append([]ConfigField(nil), item.Secrets...)
	result.BackupSpec.VolumeNames = append([]string(nil), item.BackupSpec.VolumeNames...)
	result.Dependencies = append([]DependencySpec(nil), item.Dependencies...)
	result.Versions = append([]AppTemplateVersion(nil), item.Versions...)
	result.Deployment.Labels = map[string]string{}
	for key, value := range item.Deployment.Labels {
		result.Deployment.Labels[key] = value
	}
	return result
}

func cloneInstance(item AppInstance) AppInstance {
	result := item
	result.Ports = append([]PortBinding(nil), item.Ports...)
	result.Volumes = append([]VolumeBinding(nil), item.Volumes...)
	result.Configuration.Values = map[string]any{}
	for key, value := range item.Configuration.Values {
		result.Configuration.Values[key] = value
	}
	result.Configuration.SecretKeys = append([]string(nil), item.Configuration.SecretKeys...)
	return result
}

func configSummary(template AppTemplate, values map[string]any, secretKeys []string) (AppConfiguration, map[string]string, error) {
	public := map[string]any{}
	secrets := map[string]string{}
	provided := map[string]any{}
	for key, value := range values {
		provided[strings.TrimSpace(key)] = value
	}
	fields := append(append([]ConfigField{}, template.Variables...), template.Secrets...)
	for _, field := range fields {
		value, exists := provided[field.Key]
		if !exists || value == nil || strings.TrimSpace(fmt.Sprint(value)) == "" {
			value = field.Default
		}
		if field.Required && (value == nil || strings.TrimSpace(fmt.Sprint(value)) == "") {
			return AppConfiguration{}, nil, fmt.Errorf("%w: %s", ErrInvalidConfiguration, field.Key)
		}
		if err := validateField(field, value); err != nil {
			return AppConfiguration{}, nil, err
		}
		if isSecretField(field) {
			if value != nil && strings.TrimSpace(fmt.Sprint(value)) != "" {
				secrets[field.Key] = fmt.Sprint(value)
			}
			secretKeys = append(secretKeys, field.Key)
			continue
		}
		public[field.Key] = value
	}
	if len(public) == 0 {
		public = map[string]any{}
	}
	sort.Strings(secretKeys)
	return AppConfiguration{Values: public, SecretKeys: uniqueStrings(secretKeys)}, secrets, nil
}

// ConfigSummaryForInstall validates the public install input and returns a
// secret-free summary plus transient secret values for the server-side vault.
func ConfigSummaryForInstall(template AppTemplate, values map[string]any) (AppConfiguration, map[string]string, error) {
	return configSummary(template, values, nil)
}

// ValidateConfigField exposes schema validation to the lifecycle service while
// keeping path and type rules in the domain package.
func ValidateConfigField(field ConfigField, value any) error { return validateField(field, value) }

func IsSecretConfigField(field ConfigField) bool { return isSecretField(field) }

func PathAllowed(value string, roots []string) bool {
	return validAbsolutePath(value) && pathAllowed(value, roots)
}

func validateField(field ConfigField, value any) error {
	text := strings.TrimSpace(fmt.Sprint(value))
	if value == nil || text == "" {
		if field.Required {
			return fmt.Errorf("%w: %s", ErrInvalidConfiguration, field.Key)
		}
		return nil
	}
	switch strings.ToLower(field.Type) {
	case "port":
		port, err := strconv.Atoi(text)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("%w: %s", ErrInvalidConfiguration, field.Key)
		}
	case "path":
		if !validAbsolutePath(text) {
			return fmt.Errorf("%w: %s", ErrInvalidConfiguration, field.Key)
		}
	case "domain":
		if strings.ContainsAny(text, "/?#@") || !strings.Contains(text, ".") {
			return fmt.Errorf("%w: %s", ErrInvalidConfiguration, field.Key)
		}
		if _, err := normalizeEndpoint("https://" + text); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalidConfiguration, field.Key)
		}
	case "enum":
		found := false
		for _, option := range field.Options {
			if option == text {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("%w: %s", ErrInvalidConfiguration, field.Key)
		}
	}
	return nil
}

func isSecretField(field ConfigField) bool {
	switch strings.ToLower(field.Type) {
	case "password", "secret", "token":
		return true
	default:
		return false
	}
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value != "" && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}
