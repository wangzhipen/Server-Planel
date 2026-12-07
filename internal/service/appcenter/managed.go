// Compose projects the panel manages for an application: their payload, health
// probes, root folder, resource policy and the template approval.

package appcenter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// ComposePayload implements the Deployment Engine's declarative rendering
// seam. It is invoked only while an application task is executing.
func (s *Service) ComposePayload(ctx context.Context, user hosts.User, host hosts.Host, manifest coredeployment.Manifest, taskID string) ([]byte, error) {
	if s == nil {
		return nil, coreapp.ErrUnsupported
	}
	if s.Instances != nil {
		if _, err := s.Instances.FindByDeploymentTask(ctx, taskID); errors.Is(err, coreapp.ErrInstanceNotFound) {
			return coredeployment.ComposeFile(manifest.ID)
		}
	}
	renderer := coreapp.NewComposeRenderer(s.Templates, s.Instances, s.Vault)
	renderer.ManagedApplicationRoot = func(ctx context.Context, actor hosts.User, host hosts.Host, templateID, instanceID string) (string, error) {
		if s.Instances != nil {
			instance, err := s.Instances.Get(ctx, instanceID)
			if err != nil {
				return "", err
			}
			if isBrokerManagedProject(instance) {
				return "", nil
			}
		}
		return s.managedApplicationRoot(ctx, actor, host, templateID, instanceID)
	}
	return renderer.ComposePayload(ctx, user, host, manifest, taskID)
}

func (s *Service) ComposeHealthProbes(ctx context.Context, user hosts.User, host hosts.Host, manifest coredeployment.Manifest, taskID string) ([]coredeployment.HealthProbe, error) {
	if s == nil {
		return nil, coreapp.ErrUnsupported
	}
	return coreapp.NewComposeRenderer(s.Templates, s.Instances, s.Vault).ComposeHealthProbes(ctx, user, host, manifest, taskID)
}

func (s *Service) managedApplicationRoot(ctx context.Context, actor hosts.User, host hosts.Host, templateID, instanceID string) (string, error) {
	if !strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "direct") {
		return "", nil
	}
	if !safeInstanceIdentifier(templateID) || !safeInstanceIdentifier(instanceID) {
		return "", coreapp.ErrInvalidConfiguration
	}
	workspace, ok := s.Data.(ManagedDataWorkspace)
	if !ok {
		// Keep fixture and Agent behavior unchanged when no direct SFTP workspace
		// is configured. NewServer always wires the authenticated workspace.
		return "", nil
	}
	roots, err := workspace.ManagedRoots(ctx, actor, host.ID)
	if err != nil {
		return "", err
	}
	applicationsRoot := path.Clean(strings.TrimSpace(roots.Applications))
	if !path.IsAbs(applicationsRoot) || applicationsRoot == "/" {
		return "", coreapp.ErrInvalidConfiguration
	}
	instanceRoot := path.Join(applicationsRoot, templateID, instanceID)
	if !strictManagedChild(applicationsRoot, instanceRoot) {
		return "", coreapp.ErrInvalidConfiguration
	}
	return instanceRoot, nil
}

type managedProjectPolicyProbe struct {
	Images    []string `json:"images"`
	PortMin   int      `json:"portMin"`
	PortMax   int      `json:"portMax"`
	CPUMilli  int      `json:"cpuMilli"`
	MemoryMiB int      `json:"memoryMiB"`
}

// managedProjectPolicy is a read-only capability probe. A successful Docker
// status alone is insufficient: the Direct host must expose the structured,
// root-owned project channel before App Center relies on its private storage.
func (s *Service) managedProjectPolicy(ctx context.Context, actor hosts.User, hostID string) (managedProjectPolicyProbe, bool) {
	if s == nil || s.Docker == nil {
		return managedProjectPolicyProbe{}, false
	}
	response, err := s.Docker.Action(ctx, actor, hostID, protocol.DockerRequest{Action: "project_policy_get"})
	if err != nil || !response.Success {
		return managedProjectPolicyProbe{}, false
	}
	var policy managedProjectPolicyProbe
	if json.Unmarshal([]byte(response.Output), &policy) != nil || len(policy.Images) == 0 || policy.PortMin < 1024 || policy.PortMax > 65535 || policy.PortMin > policy.PortMax || policy.CPUMilli < 50 || policy.MemoryMiB < 32 {
		return managedProjectPolicyProbe{}, false
	}
	return policy, true
}

// projectCommitment is what the host's applications would need together with
// this template: the broker holds all of a host's projects to one policy.
func (s *Service) projectCommitment(ctx context.Context, hostID, templateID string) (cpuMilli, memoryMiB int) {
	cpuMilli, memoryMiB = appTemplateBrokerResources(templateID)
	if s.Instances == nil {
		return cpuMilli, memoryMiB
	}
	items, err := s.Instances.List(ctx, hostID, "", "")
	if err != nil {
		return cpuMilli, memoryMiB
	}
	for _, item := range items {
		// A failed install was rolled back and holds no container.
		if item.Status == coreapp.InstanceRemoved || item.Status == coreapp.InstanceFailed {
			continue
		}
		cpu, memory := appTemplateBrokerResources(item.TemplateID)
		cpuMilli += cpu
		memoryMiB += memory
	}
	return cpuMilli, memoryMiB
}

// withTemplate is the policy extended by what a template needs.
func (p managedProjectPolicyProbe) withTemplate(image string, cpuMilli, memoryMiB int, ports []coreapp.PortBinding) (managedProjectPolicyProbe, bool) {
	wanted := p
	wanted.Images = append([]string(nil), p.Images...)
	changes := false
	if !containsFold(wanted.Images, image) {
		wanted.Images, changes = append(wanted.Images, image), true
	}
	if cpuMilli > wanted.CPUMilli {
		wanted.CPUMilli, changes = cpuMilli, true
	}
	if memoryMiB > wanted.MemoryMiB {
		wanted.MemoryMiB, changes = memoryMiB, true
	}
	for _, binding := range ports {
		if binding.HostPort < wanted.PortMin {
			wanted.PortMin, changes = binding.HostPort, true
		}
		if binding.HostPort > wanted.PortMax {
			wanted.PortMax, changes = binding.HostPort, true
		}
	}
	return wanted, changes
}

// approveTemplate records in the host's policy what an admin's install of an
// official template needs; the broker still enforces that policy.
func (s *Service) approveTemplate(ctx context.Context, actor hosts.User, hostID string, template coreapp.AppTemplate, ports []coreapp.PortBinding) error {
	policy, ready := s.managedProjectPolicy(ctx, actor, hostID)
	if !ready {
		return coreapp.ErrUnsupported
	}
	cpuMilli, memoryMiB := s.projectCommitment(ctx, hostID, template.ID)
	wanted, changes := policy.withTemplate(appTemplateImage(template), cpuMilli, memoryMiB, ports)
	if !changes {
		return nil
	}
	encoded, err := json.Marshal(wanted)
	if err != nil {
		return err
	}
	response, err := s.Docker.Action(ctx, actor, hostID, protocol.DockerRequest{Action: "project_policy_set", BrokerPolicy: string(encoded), Confirm: true})
	if err != nil {
		return err
	}
	if !response.Success {
		return fmt.Errorf("Docker project policy was not updated: %s", response.Error)
	}
	return nil
}

func appTemplateImage(template coreapp.AppTemplate) string {
	switch template.ID {
	case "nginx":
		return "public.ecr.aws/nginx/nginx:" + template.CurrentVersion().Version
	case "redis":
		return "redis:" + template.CurrentVersion().Version
	case "postgresql":
		return "postgres:" + template.CurrentVersion().Version
	default:
		return ""
	}
}

// appTemplateBrokerResources is the bounded per-service envelope used by the
// trusted Application Center manifests on Direct SSH hosts. Keep these values
// aligned with each embedded Compose manifest; the broker independently
// enforces the host administrator's policy at execution time.
func appTemplateBrokerResources(templateID string) (cpuMilli, memoryMiB int) {
	switch strings.ToLower(strings.TrimSpace(templateID)) {
	case "nginx":
		return 200, 128
	case "redis":
		return 300, 256
	case "postgresql":
		return 500, 512
	default:
		return 0, 0
	}
}

func brokerProjectName(instanceID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(instanceID)))
	return "app-" + hex.EncodeToString(sum[:])[:28]
}

func isBrokerManagedProject(item coreapp.AppInstance) bool {
	if !regexp.MustCompile(`^app-[a-f0-9]{28}$`).MatchString(strings.TrimSpace(item.ComposeProject)) || strings.TrimSpace(item.ComposeFile) != "" || len(item.Volumes) == 0 {
		return false
	}
	for _, volume := range item.Volumes {
		if volume.StorageMode != coreapp.VolumeStorageBrokerProject || strings.TrimSpace(volume.HostPath) != "" {
			return false
		}
	}
	return true
}

// ManagedComposeProject supplies the Application Center's trusted Compose
// payload directly to the root-owned broker. The broker, not SSH/SFTP, owns
// the Compose document and persistent data directory for these instances.
func (s *Service) ManagedComposeProject(ctx context.Context, actor hosts.User, host hosts.Host, manifest coredeployment.Manifest, taskID string) (coredeployment.ManagedComposeProject, bool, error) {
	if s == nil || s.Instances == nil || !brokerProjectTransport(host.ConnectionMode) || manifest.Install.Mode != "docker-compose" {
		return coredeployment.ManagedComposeProject{}, false, nil
	}
	instance, err := s.Instances.FindByDeploymentTask(ctx, taskID)
	if errors.Is(err, coreapp.ErrInstanceNotFound) {
		return coredeployment.ManagedComposeProject{}, false, nil
	}
	if err != nil {
		return coredeployment.ManagedComposeProject{}, false, err
	}
	if instance.HostID != host.ID || instance.Status == coreapp.InstanceRemoved {
		return coredeployment.ManagedComposeProject{}, false, coreapp.ErrConflict
	}
	if !isBrokerManagedProject(instance) {
		return coredeployment.ManagedComposeProject{}, false, nil
	}
	content, err := s.ComposePayload(ctx, actor, host, manifest, taskID)
	if err != nil {
		return coredeployment.ManagedComposeProject{}, false, err
	}
	expectedExisting := instance.Status != coreapp.InstanceInstalling
	projectFiles := map[string]string{}
	if expectedExisting {
		if s.Docker == nil {
			return coredeployment.ManagedComposeProject{}, false, coreapp.ErrUnsupported
		}
		response, readErr := s.Docker.Action(ctx, actor, host.ID, protocol.DockerRequest{Action: "project_read", ProjectName: instance.ComposeProject})
		if readErr != nil || !response.Success {
			return coredeployment.ManagedComposeProject{}, false, coreapp.ErrUnsupported
		}
		var stored struct {
			ComposeContent string            `json:"composeContent"`
			ProjectFiles   map[string]string `json:"projectFiles"`
		}
		if json.Unmarshal([]byte(response.Output), &stored) != nil || strings.TrimSpace(stored.ComposeContent) == "" {
			return coredeployment.ManagedComposeProject{}, false, coreapp.ErrUnsupported
		}
		if stored.ProjectFiles != nil {
			projectFiles = stored.ProjectFiles
		}
	} else if strings.EqualFold(strings.TrimSpace(instance.TemplateID), "nginx") {
		projectFiles["index.html"] = "<!doctype html><html lang=\"en\"><meta charset=\"utf-8\"><title>Server Panel App</title><body><main><h1>It works</h1><p>Managed by Server Panel Application Center.</p></main></body></html>\n"
	}
	return coredeployment.ManagedComposeProject{
		Name: instance.ComposeProject, Content: content, Files: projectFiles,
		ExpectedExisting: expectedExisting,
	}, true, nil
}
