package appcenter

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/goccy/go-yaml"
)

// ComposeRenderer materializes only trusted, built-in Compose documents. It
// uses the durable instance configuration and resolves secrets at execution
// time; the rendered bytes are sent directly to the Deployment Engine and are
// never stored in a task or returned by an API.
type ComposeRenderer struct {
	Templates              TemplateRepository
	Instances              InstanceRepository
	Vault                  SecretVault
	ManagedApplicationRoot func(context.Context, hosts.User, hosts.Host, string, string) (string, error)
}

func NewComposeRenderer(templates TemplateRepository, instances InstanceRepository, vault SecretVault) *ComposeRenderer {
	return &ComposeRenderer{Templates: templates, Instances: instances, Vault: vault}
}

func (r *ComposeRenderer) ComposePayload(ctx context.Context, user hosts.User, host hosts.Host, manifest coredeployment.Manifest, taskID string) ([]byte, error) {
	if r == nil || r.Templates == nil || r.Instances == nil {
		return nil, ErrUnsupported
	}
	instance, err := r.Instances.FindByDeploymentTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if instance.HostID != host.ID || instance.Status == InstanceRemoved {
		return nil, ErrConflict
	}
	template, err := r.Templates.Get(ctx, instance.TemplateID)
	if err != nil {
		return nil, err
	}
	version, ok := template.Version(instance.TemplateVersion)
	if !ok || version.DeploymentID != manifest.ID || manifest.Install.Mode != "docker-compose" {
		return nil, ErrInvalidTemplate
	}
	data, err := coredeployment.ComposeFile(manifest.ID)
	if err != nil {
		return nil, err
	}
	var document composeDocument
	if err = yaml.Unmarshal(data, &document); err != nil || len(document.Services) == 0 {
		return nil, ErrInvalidTemplate
	}
	brokerManaged := brokerManagedInstance(instance)
	if !brokerManaged && strings.TrimSpace(document.Version) == "" {
		document.Version = "3.3"
	}
	serviceName := composeServiceName(instance.TemplateID)
	service, ok := document.Services[serviceName]
	if !ok {
		return nil, ErrInvalidTemplate
	}
	managedRoot := ""
	if r.ManagedApplicationRoot != nil && strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "direct") {
		managedRoot, err = r.ManagedApplicationRoot(ctx, user, host, instance.TemplateID, instance.ID)
		if err != nil {
			return nil, err
		}
	}
	if err = r.applyBindings(template, instance, &service, managedRoot); err != nil {
		return nil, err
	}
	if err = r.applyConfiguration(ctx, template, instance, &service); err != nil {
		return nil, err
	}
	project := strings.TrimSpace(instance.ComposeProject)
	if project == "" {
		project = strings.TrimSpace(template.Deployment.ProjectPrefix) + "-" + strings.TrimSpace(instance.ID)
	}
	if project == "" || strings.HasPrefix(project, "-") {
		return nil, ErrInvalidConfiguration
	}
	// Compose v1 (still supported on CentOS 7 fixtures) rejects the modern
	// top-level `name` key. The project remains represented by the trusted
	// instance metadata and labels; the CLI derives its project name from the
	// task workspace directory, so the file stays valid across Compose v1/v2.
	if brokerManaged {
		applyBrokerProfile(instance.TemplateID, &service)
		// The privileged broker owns project labels and rejects arbitrary labels
		// and legacy Compose top-level fields. It injects ownership labels only
		// after validating this reduced service document.
		service.Labels = nil
	} else {
		if service.Labels == nil {
			service.Labels = map[string]string{}
		}
		service.Labels["com.serverpanel.managed-by"] = "server-panel"
		service.Labels["com.serverpanel.app-instance-id"] = instance.ID
		service.Labels["com.serverpanel.template-id"] = instance.TemplateID
		service.Labels["com.serverpanel.template-version"] = instance.TemplateVersion
	}
	document.Services[serviceName] = service
	rendered, err := yaml.Marshal(document)
	if err != nil || len(rendered) == 0 || len(rendered) > 256<<10 {
		return nil, ErrInvalidTemplate
	}
	return rendered, nil
}

// applyBrokerProfile fits an official image to what the broker enforces: no
// capabilities and a read-only root filesystem. Started as root, the Redis and
// PostgreSQL entrypoints chown their data directory and die, so they run as the
// image's own user from the start; the project data directory is writable for
// any user.
func applyBrokerProfile(templateID string, service *composeService) {
	switch templateID {
	case "redis":
		service.User = "999:999"
	case "postgresql":
		service.User = "999:999"
		if service.Environment == nil {
			service.Environment = map[string]string{}
		}
		// initdb needs a directory it owns, and the server its socket directory.
		service.Environment["PGDATA"] = "/var/lib/postgresql/data/pgdata"
		service.Volumes = append(service.Volumes, "./data:/var/run/postgresql")
	}
}

func brokerManagedInstance(instance AppInstance) bool {
	if len(instance.Volumes) == 0 {
		return false
	}
	for _, volume := range instance.Volumes {
		if volume.StorageMode != VolumeStorageBrokerProject {
			return false
		}
	}
	return true
}

// ComposeHealthProbes uses the instance's accepted host-port binding so a
// customized external port does not accidentally probe the template default.
func (r *ComposeRenderer) ComposeHealthProbes(ctx context.Context, _ hosts.User, host hosts.Host, manifest coredeployment.Manifest, taskID string) ([]coredeployment.HealthProbe, error) {
	if r == nil || r.Templates == nil || r.Instances == nil {
		return nil, ErrUnsupported
	}
	instance, err := r.Instances.FindByDeploymentTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if instance.HostID != host.ID || instance.Status == InstanceRemoved {
		return nil, ErrConflict
	}
	template, err := r.Templates.Get(ctx, instance.TemplateID)
	if err != nil {
		return nil, err
	}
	version, ok := template.Version(instance.TemplateVersion)
	if !ok || version.DeploymentID != manifest.ID || manifest.Install.Mode != "docker-compose" {
		return nil, ErrInvalidTemplate
	}
	check := template.HealthCheck
	if check.Type == "" {
		return []coredeployment.HealthProbe{}, nil
	}
	hostPort := 0
	for _, binding := range instance.Ports {
		if binding.ContainerPort == check.Port {
			hostPort = binding.HostPort
			break
		}
	}
	if hostPort < 1 || hostPort > 65535 {
		return nil, ErrInvalidConfiguration
	}
	probe := coredeployment.HealthProbe{Method: "GET", ExpectedStatus: 200, Timeout: 5, Interval: 2, Retries: 2}
	switch strings.ToLower(strings.TrimSpace(check.Type)) {
	case "http":
		probe.Type = "http"
		probeURL := url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", hostPort), Path: check.Path}
		if probeURL.Path == "" {
			probeURL.Path = "/"
		}
		probe.URL = probeURL.String()
	case "tcp":
		probe.Type = "tcp"
		probe.URL = fmt.Sprintf("tcp://127.0.0.1:%d", hostPort)
	default:
		return nil, ErrInvalidTemplate
	}
	return []coredeployment.HealthProbe{probe}, nil
}

type composeDocument struct {
	// Compose v1 (used by the supported CentOS 7 fixture) requires an
	// explicit schema version. Compose v2 accepts the field for backwards
	// compatibility and only emits a deprecation warning.
	Version  string                    `yaml:"version,omitempty"`
	Name     string                    `yaml:"name,omitempty"`
	Services map[string]composeService `yaml:"services"`
}

type composeService struct {
	Image       string            `yaml:"image,omitempty"`
	CPUs        float64           `yaml:"cpus,omitempty"`
	MemLimit    string            `yaml:"mem_limit,omitempty"`
	Restart     string            `yaml:"restart,omitempty"`
	Command     []string          `yaml:"command,omitempty"`
	Ports       []string          `yaml:"ports,omitempty"`
	Volumes     []string          `yaml:"volumes,omitempty"`
	Tmpfs       []string          `yaml:"tmpfs,omitempty"`
	User        string            `yaml:"user,omitempty"`
	Environment map[string]string `yaml:"environment,omitempty"`
	Labels      map[string]string `yaml:"labels,omitempty"`
}

func (r *ComposeRenderer) applyBindings(template AppTemplate, instance AppInstance, service *composeService, managedRoot string) error {
	if service == nil {
		return ErrInvalidTemplate
	}
	for _, binding := range instance.Ports {
		port, ok := templatePort(template, binding.Name)
		if !ok || binding.ContainerPort != port.ContainerPort || binding.HostPort < 1 || binding.HostPort > 65535 || binding.Protocol != port.Protocol {
			return ErrInvalidConfiguration
		}
		service.Ports = replaceContainerPort(service.Ports, binding.HostPort, binding.ContainerPort, binding.Protocol)
	}
	for _, binding := range instance.Volumes {
		volume, ok := templateVolume(template, binding.Name)
		if binding.StorageMode == VolumeStorageBrokerProject {
			if !ok || !binding.Persistent || strings.TrimSpace(binding.HostPath) != "" || binding.ContainerPath != volume.ContainerPath {
				return ErrInvalidConfiguration
			}
			source := "./data"
			switch volume.BrokerProjectSource {
			case "", "data":
			case "files":
				source = "./files"
			default:
				return ErrInvalidTemplate
			}
			service.Volumes = replaceVolume(service.Volumes, source, binding.ContainerPath)
			continue
		}
		if binding.StorageMode != "" {
			return ErrInvalidConfiguration
		}
		pathAllowed := PathAllowed(binding.HostPath, volume.AllowedRoots)
		if !pathAllowed && managedRoot != "" {
			pathAllowed = PathAllowed(binding.HostPath, []string{managedRoot}) && strings.TrimSpace(binding.HostPath) != strings.TrimSpace(managedRoot)
		}
		if !ok || binding.ContainerPath != volume.ContainerPath || !pathAllowed {
			return ErrInvalidConfiguration
		}
		service.Volumes = replaceVolume(service.Volumes, binding.HostPath, binding.ContainerPath)
	}
	return nil
}

func (r *ComposeRenderer) applyConfiguration(ctx context.Context, template AppTemplate, instance AppInstance, service *composeService) error {
	configuration, err := r.Instances.LoadConfig(ctx, instance.ID)
	if err != nil {
		return err
	}
	switch instance.TemplateID {
	case "postgresql":
		if service.Environment == nil {
			service.Environment = map[string]string{}
		}
		if database, ok := configuration.Values["database"].(string); ok && strings.TrimSpace(database) != "" {
			service.Environment["POSTGRES_DB"] = database
		}
		if user, ok := configuration.Values["user"].(string); ok && strings.TrimSpace(user) != "" {
			service.Environment["POSTGRES_USER"] = user
		}
		if r.Vault == nil || !containsString(configuration.SecretKeys, "password") {
			return ErrInvalidConfiguration
		}
		password, getErr := r.Vault.Get(ctx, instance.ID, "password")
		if getErr != nil || strings.TrimSpace(password) == "" {
			return ErrInvalidConfiguration
		}
		service.Environment["POSTGRES_PASSWORD"] = password
	case "redis":
		// Instances from before the password field keep running as installed.
		if r.Vault == nil || !containsString(configuration.SecretKeys, "password") {
			return nil
		}
		password, getErr := r.Vault.Get(ctx, instance.ID, "password")
		if getErr != nil || strings.TrimSpace(password) == "" {
			return ErrInvalidConfiguration
		}
		service.Command = append(service.Command, "--requirepass", password)
	default:
		// Nginx currently has no mutable environment schema.
		_ = template
	}
	return nil
}

func composeServiceName(templateID string) string {
	if templateID == "postgresql" {
		return "postgres"
	}
	return templateID
}

func templatePort(template AppTemplate, name string) (PortSpec, bool) {
	for _, item := range template.Ports {
		if item.Name == name {
			return item, true
		}
	}
	return PortSpec{}, false
}

func templateVolume(template AppTemplate, name string) (VolumeSpec, bool) {
	for _, item := range template.Volumes {
		if item.Name == name {
			return item, true
		}
	}
	return VolumeSpec{}, false
}

func replaceContainerPort(existing []string, hostPort, containerPort int, protocol string) []string {
	// Managed projects are validated by the root-owned Docker broker, which
	// requires an explicit, approved host address. Compose's shorthand port
	// form defaults to the same 0.0.0.0 binding, but is intentionally rejected
	// by that strict parser.
	value := fmt.Sprintf("0.0.0.0:%d:%d", hostPort, containerPort)
	if protocol != "tcp" {
		value += "/" + protocol
	}
	if len(existing) == 0 {
		return []string{value}
	}
	return []string{value}
}

func replaceVolume(existing []string, hostPath, containerPath string) []string {
	suffix := ""
	for _, item := range existing {
		if strings.HasSuffix(strings.TrimSpace(item), ":ro") {
			suffix = ":ro"
			break
		}
	}
	return []string{hostPath + ":" + containerPath + suffix}
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
