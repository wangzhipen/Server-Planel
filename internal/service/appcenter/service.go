// Package appcenter implements the V8 Application Center orchestration seam.
// It owns lifecycle policy while delegating execution to the existing V8
// Deployment Engine and Docker service; it never accepts shell or SSH input.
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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/google/uuid"
)

var errMissingComposeFile = errors.New("application compose workspace is not ready")

type HostReader interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

type DeploymentRuntime interface {
	Plan(context.Context, hosts.User, string, string) (coredeployment.Manifest, coredeployment.Environment, coredeployment.PrerequisiteResult, []string, []string, error)
	Create(context.Context, hosts.User, string, string, bool) (coredeployment.Task, error)
	Start(context.Context, hosts.User, string) (coredeployment.Task, error)
	Get(context.Context, hosts.User, string) (coredeployment.Task, error)
	Logs(context.Context, hosts.User, string) ([]coredeployment.Log, error)
	Rollback(context.Context, hosts.User, string, bool) (coredeployment.Task, error)
}

type ApplicationDeploymentRuntime interface {
	DeploymentRuntime
	CreateApplication(context.Context, hosts.User, string, string, string, bool) (coredeployment.Task, error)
}

type DeploymentCanceller interface {
	Cancel(context.Context, hosts.User, string) (coredeployment.Task, error)
}

type DockerRuntime interface {
	Snapshot(context.Context, hosts.User, string) (DockerSnapshot, error)
	Logs(context.Context, hosts.User, string, string, int) ([]string, error)
	Action(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
}

// DockerMutationTask is the minimal Task Center projection required by
// Application Center. Task Center remains authoritative; AppDeployment only
// stores the task identity so the application page can link to that lifecycle.
type DockerMutationTask struct {
	ID, UserID, HostID, Source, Status, Error string
}

type DockerTaskRuntime interface {
	SubmitDockerMutation(context.Context, hosts.User, string, protocol.DockerRequest, func(DockerMutationTask) error) (DockerMutationTask, error)
	GetDockerTask(context.Context, hosts.User, string) (DockerMutationTask, error)
}

// DataRemover is deliberately narrower than the general file manager. It is
// only used after an explicit destructive uninstall confirmation and receives
// paths that were already validated against the template's AllowedRoots.
type DataRemover interface {
	RemoveData(context.Context, hosts.User, string, string) error
}

type ManagedDataWorkspace interface {
	DataRemover
	ManagedRoots(context.Context, hosts.User, string) (coredeployment.HostManagedRoots, error)
}

type ManagedDirectoryCreator interface {
	EnsureDirectory(context.Context, hosts.User, string, string) error
}

// DockerSnapshot is the small read-only shape needed for port preflight. The
// adapter in web converts the existing Docker snapshot without leaking Docker
// internals into this service package.
type DockerSnapshot struct{ Containers []DockerContainer }
type DockerContainer struct{ Name, Ports string }

type ConfigApplier interface {
	ApplyConfiguration(context.Context, hosts.User, coreapp.AppInstance, map[string]any, map[string]string) (coredeployment.Task, error)
}

type Service struct {
	Templates      coreapp.TemplateRepository
	Instances      coreapp.InstanceRepository
	Vault          coreapp.SecretVault
	Hosts          HostReader
	Deployment     DeploymentRuntime
	Docker         DockerRuntime
	Data           DataRemover
	Applier        ConfigApplier
	Audit          audit.Recorder
	Now            func() time.Time
	operationMu    sync.Mutex
	operations     map[string]struct{}
	operationOwner string
	operationTTL   time.Duration
}

func NewService(templates coreapp.TemplateRepository, instances coreapp.InstanceRepository, vault coreapp.SecretVault, access HostReader, deployment DeploymentRuntime, docker DockerRuntime, recorder audit.Recorder) *Service {
	return &Service{Templates: templates, Instances: instances, Vault: vault, Hosts: access, Deployment: deployment, Docker: docker, Audit: recorder, Now: time.Now, operations: map[string]struct{}{}, operationOwner: "panel-" + uuid.NewString(), operationTTL: 30 * time.Minute}
}

func (s *Service) acquireOperation(ctx context.Context, id, operation string) (func(), error) {
	if s == nil || strings.TrimSpace(id) == "" {
		return func() {}, coreapp.ErrInvalidConfiguration
	}
	if store, ok := s.Instances.(coreapp.OperationLeaseStore); ok {
		s.operationMu.Lock()
		owner := strings.TrimSpace(s.operationOwner)
		if owner == "" {
			owner = "panel-" + uuid.NewString()
			s.operationOwner = owner
		}
		s.operationMu.Unlock()
		ttl := s.operationTTL
		if ttl <= 0 {
			ttl = 30 * time.Minute
		}
		version, err := store.ClaimOperation(ctx, id, owner, operation, s.now().UTC(), ttl)
		if err != nil {
			return nil, err
		}
		return func() { _ = store.ReleaseOperation(context.Background(), id, owner, version) }, nil
	}
	s.operationMu.Lock()
	defer s.operationMu.Unlock()
	if s.operations == nil {
		s.operations = map[string]struct{}{}
	}
	if _, exists := s.operations[id]; exists {
		return nil, coreapp.ErrConflict
	}
	s.operations[id] = struct{}{}
	return func() {
		s.operationMu.Lock()
		delete(s.operations, id)
		s.operationMu.Unlock()
	}, nil
}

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

// The range the broker accepts in a project policy.
const (
	minProjectPort      = 1024
	maxProjectPort      = 65535
	maxProjectCPUMilli  = 2000
	maxProjectMemoryMiB = 1024
)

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

func (s *Service) ListTemplates(ctx context.Context, query, category string) ([]coreapp.AppTemplate, error) {
	if s == nil || s.Templates == nil {
		return nil, coreapp.ErrUnsupported
	}
	return s.Templates.List(ctx, query, category)
}

func (s *Service) GetTemplate(ctx context.Context, id string) (coreapp.AppTemplate, error) {
	if s == nil || s.Templates == nil {
		return coreapp.AppTemplate{}, coreapp.ErrUnsupported
	}
	return s.Templates.Get(ctx, id)
}

func (s *Service) Preflight(ctx context.Context, actor hosts.User, templateID, hostID string, requestedPorts map[string]int) (coreapp.PreflightResult, error) {
	template, err := s.GetTemplate(ctx, templateID)
	if err != nil {
		return coreapp.PreflightResult{}, err
	}
	requestedPortBindings, _, bindingErr := bindings(template, requestedPorts, nil)
	if bindingErr != nil {
		return coreapp.PreflightResult{}, bindingErr
	}
	if err = s.authorize(actor, hostID); err != nil {
		return coreapp.PreflightResult{}, err
	}
	result := coreapp.PreflightResult{TemplateID: template.ID, HostID: hostID, Status: "PASS", CanInstall: true, Checks: []coreapp.PreflightCheck{}, PortConflicts: []coreapp.PortConflict{}, Warnings: []string{}, Errors: []string{}}
	host, hostErr := s.Hosts.AuthorizeHost(actor, hostID)
	if hostErr == nil && brokerProjectTransport(host.ConnectionMode) {
		policy, ready := s.managedProjectPolicy(ctx, actor, hostID)
		if !ready {
			result = blocked(&result, "managed_project", "受限 Docker 项目代理不可用", "检查目标主机的受限 broker 服务与访问授权")
		} else {
			image := appTemplateImage(template)
			cpuMilli, memoryMiB := s.projectCommitment(ctx, hostID, template.ID)
			// An admin installing an official template approves its pinned image
			// and limits for this host; Install records that in the host's policy.
			approves := isAdmin(actor)
			if image == "" || (!approves && !containsFold(policy.Images, image)) {
				result = blocked(&result, "managed_project_image", "Docker 管理策略未批准此官方应用镜像", "由管理员安装此应用，或在受限 Docker 项目策略中批准该固定版本镜像")
			}
			if !approves && cpuMilli > 0 && (policy.CPUMilli < cpuMilli || policy.MemoryMiB < memoryMiB) {
				result = blocked(&result, "managed_project_resources", "Docker 管理策略资源上限低于此应用所需限制", fmt.Sprintf("管理员需为此应用批准至少 %d 毫核 CPU 和 %d MiB 内存", cpuMilli, memoryMiB))
			}
			if cpuMilli > maxProjectCPUMilli || memoryMiB > maxProjectMemoryMiB {
				result = blocked(&result, "managed_project_capacity", fmt.Sprintf("此主机上的应用合计需要 %d 毫核 CPU 和 %d MiB 内存，超过受限 Docker 项目的上限（%d 毫核、%d MiB）", cpuMilli, memoryMiB, maxProjectCPUMilli, maxProjectMemoryMiB), "先卸载此主机上不用的应用")
			}
			portMin, portMax := policy.PortMin, policy.PortMax
			if approves {
				portMin, portMax = minProjectPort, maxProjectPort
			}
			for _, binding := range requestedPortBindings {
				if binding.HostPort < portMin || binding.HostPort > portMax {
					result = blocked(&result, "managed_project_port", "应用端口不在受限 Docker 策略范围内", fmt.Sprintf("选择 %d 到 %d 之间未占用的端口", portMin, portMax))
					break
				}
			}
			if result.CanInstall {
				result.Checks = append(result.Checks, coreapp.PreflightCheck{Key: "managed_project", Status: "PASS", Detail: "应用数据保存在主机上的独立目录，卸载时可以选择保留或删除"})
				if _, changes := policy.withTemplate(image, cpuMilli, memoryMiB, requestedPortBindings); changes {
					result.Warnings = append(result.Warnings, "安装时会把此官方镜像及其资源、端口要求加入该主机的 Docker 项目策略")
				}
			}
		}
	}
	if s.Deployment == nil {
		return blocked(&result, "deployment", "Deployment Engine 不可用", "检查服务配置"), nil
	}
	manifest, env, prerequisites, _, _, planErr := s.Deployment.Plan(ctx, actor, template.CurrentVersion().DeploymentID, hostID)
	_ = manifest
	if planErr != nil {
		if errors.Is(planErr, coredeployment.ErrAgentOnly) {
			return blocked(&result, "connection", "应用部署要求主机使用 Agent 连接", "为主机启用受支持的 Agent 连接"), nil
		}
		return coreapp.PreflightResult{}, planErr
	}
	result.Checks = append(result.Checks, coreapp.PreflightCheck{Key: "host", Status: "PASS", Detail: "主机已授权且可访问"})
	if env.OnlineKnown && !env.Online {
		if env.DirectConnection {
			result = blocked(&result, "connection", "Direct SSH 主机当前无法连接", "检查主机地址、SSH 凭据和已登记的主机密钥后重试")
		} else {
			result = blocked(&result, "connection", "Agent 主机当前离线", "恢复 Agent 连接后重试")
		}
	}
	if !env.DockerInstalled || !env.DockerRunning {
		result = blocked(&result, "docker", "Docker 未安装或未运行", "安装并启动 Docker 后重试")
	} else {
		result.Checks = append(result.Checks, coreapp.PreflightCheck{Key: "docker", Status: "PASS", Detail: "Docker 服务可用"})
	}
	if !env.ComposeAvailable {
		result = blocked(&result, "compose", "Docker Compose 不可用", "安装 Docker Compose 插件后重试")
	} else {
		result.Checks = append(result.Checks, coreapp.PreflightCheck{Key: "compose", Status: "PASS", Detail: env.ComposeCommand})
	}
	if !prerequisites.Available {
		if len(prerequisites.Unsupported) > 0 {
			result = blocked(&result, "compatibility", prerequisites.Reason, "更换满足要求的主机")
		} else {
			warn(&result, "prerequisites", prerequisites.Reason)
		}
	} else {
		result.Checks = append(result.Checks, coreapp.PreflightCheck{Key: "prerequisites", Status: "PASS", Detail: "部署前置依赖满足"})
	}
	if env.Architecture == "" {
		warn(&result, "architecture", "主机架构信息未返回，无法完成镜像架构校验")
	} else if !matchesArchitecture(template.Architecture, env.Architecture) {
		result = blocked(&result, "architecture", "主机架构不在应用支持范围内", "选择兼容架构的主机")
	} else {
		result.Checks = append(result.Checks, coreapp.PreflightCheck{Key: "architecture", Status: "PASS", Detail: "主机架构兼容"})
	}
	if len(env.Capabilities) == 0 {
		warn(&result, "capabilities", "主机能力清单未返回，无法完成全部能力校验")
	} else {
		for _, capability := range template.RequiredCapabilities {
			if !containsFold(env.Capabilities, capability) {
				result = blocked(&result, "capability", "主机缺少应用所需能力："+capability, "为主机启用对应 Agent 能力后重试")
			}
		}
		if len(template.RequiredCapabilities) > 0 && result.CanInstall {
			result.Checks = append(result.Checks, coreapp.PreflightCheck{Key: "capabilities", Status: "PASS", Detail: "主机能力满足应用要求"})
		}
	}
	if env.DiskBytes == 0 || env.MemoryBytes == 0 {
		result = blocked(&result, "resources", "主机资源信息未返回，无法完成磁盘/内存的精确校验", "恢复授权资源探测后重新预检；未知容量不能作为可安装依据")
	} else {
		resourceBlocked := false
		if required, ok := parseResourceBytes(template.MinimumResources.Disk); ok && env.DiskBytes < required {
			result = blocked(&result, "disk", "可用磁盘空间不足", "清理磁盘或选择其他主机")
			resourceBlocked = true
		}
		if required, ok := parseResourceBytes(template.MinimumResources.Memory); ok && env.MemoryBytes < required {
			result = blocked(&result, "memory", "可用内存不足", "释放内存或选择其他主机")
			resourceBlocked = true
		}
		if !resourceBlocked {
			result.Checks = append(result.Checks, coreapp.PreflightCheck{Key: "resources", Status: "PASS", Detail: "磁盘和内存满足探测结果"})
		}
	}
	var portCheckErr error
	result.PortConflicts, portCheckErr = s.addPortConflicts(ctx, actor, hostID, template, requestedPorts)
	if portCheckErr != nil {
		result = blocked(&result, "ports", "无法读取目标主机端口占用情况", "确认 Docker 状态可读后重试")
	}
	if len(result.PortConflicts) > 0 {
		result.Status, result.CanInstall = "BLOCKED", false
		result.Errors = append(result.Errors, "存在端口冲突")
	}
	if result.Status == "PASS" && len(result.Warnings) > 0 {
		result.Status = "WARNING"
	}
	return result, nil
}

func (s *Service) Install(ctx context.Context, actor hosts.User, input InstallInput) (coreapp.AppInstance, coreapp.AppDeployment, error) {
	if !isAdmin(actor) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPermissionDenied
	}
	if !input.Confirm {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrConfirmation
	}
	if strings.TrimSpace(input.InstanceID) != "" && !safeInstanceIdentifier(input.InstanceID) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrInvalidConfiguration
	}
	template, err := s.GetTemplate(ctx, input.TemplateID)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	preflight, err := s.Preflight(ctx, actor, template.ID, input.HostID, input.Ports)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if !preflight.CanInstall {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPreflightBlocked
	}
	configuration, secrets, err := coreapp.ConfigSummaryForInstall(template, input.Values)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	instanceID := strings.TrimSpace(input.InstanceID)
	if instanceID == "" {
		instanceID = uuid.NewString()
	}
	host, err := s.Hosts.AuthorizeHost(actor, input.HostID)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	brokerManaged := brokerProjectTransport(host.ConnectionMode)
	if brokerManaged {
		if _, ready := s.managedProjectPolicy(ctx, actor, host.ID); !ready {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
		}
		if len(input.Volumes) > 0 {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
		}
	}
	managedRoot := ""
	if !brokerManaged {
		managedRoot, err = s.managedApplicationRoot(ctx, actor, host, template.ID, instanceID)
		if err != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
		}
	}
	ports, volumes, err := bindingsWithManagedRoot(template, input.Ports, input.Volumes, managedRoot)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if brokerManaged {
		if err = s.approveTemplate(ctx, actor, host.ID, template, ports); err != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
		}
		for index := range volumes {
			volumes[index].HostPath = ""
			volumes[index].StorageMode = coreapp.VolumeStorageBrokerProject
		}
	}
	if registrar, ok := s.Instances.(coreapp.TemplateRegistrar); ok {
		if err = registrar.RegisterTemplate(ctx, template); err != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("register trusted application template: %w", err)
		}
	}
	now := s.now().UTC().Format(time.RFC3339Nano)
	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = template.Name
	}
	composeProject := template.Deployment.ProjectPrefix + "-" + instanceID
	if brokerManaged {
		composeProject = brokerProjectName(instanceID)
	}
	instance := coreapp.AppInstance{ID: instanceID, TemplateID: template.ID, TemplateVersion: template.CurrentVersion().Version, Name: name, HostID: input.HostID, Status: coreapp.InstanceInstalling, RuntimeType: template.RuntimeType, ComposeProject: composeProject, Ports: ports, Volumes: volumes, Configuration: configuration, Health: coreapp.AppHealth{Status: "unknown"}, CreatedAt: now, UpdatedAt: now}
	if s.Instances == nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
	}
	instance, err = s.Instances.Create(ctx, instance)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	// The durable lease table is foreign-keyed to app_instances. Acquire the
	// install lease only after the new instance exists; claiming it before the
	// insert makes every SQLite-backed install fail with a misleading
	// "application instance does not exist" error.
	release, lockErr := s.acquireOperation(ctx, instance.ID, "install")
	if lockErr != nil {
		return s.failInstall(ctx, instance, lockErr)
	}
	defer release()
	if managedRoot != "" {
		if creator, ok := s.Data.(ManagedDirectoryCreator); ok {
			for _, volume := range volumes {
				if err = creator.EnsureDirectory(ctx, actor, input.HostID, volume.HostPath); err != nil {
					return s.failInstall(ctx, instance, fmt.Errorf("create application data directory: %w", err))
				}
			}
		}
	}
	for key, value := range configuration.Values {
		if err = s.Instances.SaveConfig(ctx, instance.ID, key, value, false); err != nil {
			return s.failInstall(ctx, instance, err)
		}
	}
	for key, value := range secrets {
		if err = s.Instances.SaveConfig(ctx, instance.ID, key, nil, true); err != nil {
			return s.failInstall(ctx, instance, err)
		}
		if s.Vault == nil {
			return s.failInstall(ctx, instance, coreapp.ErrUnsupported)
		}
		if err = s.Vault.Put(ctx, instance.ID, key, value); err != nil {
			return s.failInstall(ctx, instance, err)
		}
	}
	if s.Deployment == nil {
		return s.failInstall(ctx, instance, coreapp.ErrUnsupported)
	}
	task, err := s.createDeploymentTask(ctx, actor, template.CurrentVersion().DeploymentID, input.HostID, instance.ID)
	if err != nil {
		return s.failInstall(ctx, instance, err)
	}
	instance.DeploymentTaskID = task.ID
	instance.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	if instance, err = s.Instances.Update(ctx, instance); err != nil {
		s.cancelTask(ctx, actor, task.ID)
		return s.failInstall(ctx, instance, err)
	}
	started, err := s.Deployment.Start(ctx, actor, task.ID)
	if err != nil {
		s.cancelTask(ctx, actor, task.ID)
		return s.failInstall(ctx, instance, err)
	}
	instance.DeploymentTaskID = started.ID
	instance.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	deployment := coreapp.AppDeployment{InstanceID: instance.ID, TaskID: started.ID, Operation: "install", ToVersion: instance.TemplateVersion, Status: string(started.Status), CreatedAt: now, UpdatedAt: instance.UpdatedAt}
	if _, err = s.Instances.AddDeployment(ctx, deployment); err != nil {
		s.cancelTask(ctx, actor, started.ID)
		return s.failInstall(ctx, instance, fmt.Errorf("application install history sync failed: %w", err))
	}
	updated, updateErr := s.Instances.Update(ctx, instance)
	if updateErr != nil {
		s.cancelTask(ctx, actor, started.ID)
		s.record(ctx, actor, "app.install.state_sync", instance.ID, instance.HostID, "failed")
		return coreapp.AppInstance{}, deployment, fmt.Errorf("application state sync failed: %w", updateErr)
	}
	instance = updated
	s.record(ctx, actor, "app.install", instance.ID, instance.HostID, "success")
	return instance, deployment, nil
}

func (s *Service) createDeploymentTask(ctx context.Context, actor hosts.User, deploymentID, hostID, instanceID string) (coredeployment.Task, error) {
	if runtime, ok := s.Deployment.(ApplicationDeploymentRuntime); ok {
		return runtime.CreateApplication(ctx, actor, deploymentID, hostID, instanceID, true)
	}
	return s.Deployment.Create(ctx, actor, deploymentID, hostID, true)
}

func (s *Service) ListInstances(ctx context.Context, actor hosts.User, hostID, status, category string) ([]coreapp.AppInstance, error) {
	if s.Instances == nil {
		return nil, coreapp.ErrUnsupported
	}
	items, err := s.Instances.List(ctx, hostID, status, category)
	if err != nil {
		return nil, err
	}
	result := make([]coreapp.AppInstance, 0, len(items))
	for _, item := range items {
		if !isAdmin(actor) {
			if authErr := s.authorize(actor, item.HostID); authErr != nil {
				continue
			}
		}
		if category != "" {
			template, templateErr := s.GetTemplate(ctx, item.TemplateID)
			if templateErr != nil || !strings.EqualFold(template.Category, category) {
				continue
			}
		}
		item, err = s.hydrateConfiguration(ctx, item)
		if err != nil {
			return nil, err
		}
		if item.DeploymentTaskID != "" {
			item, err = s.syncTask(ctx, actor, item)
			if err != nil {
				return nil, err
			}
		}
		item, err = s.syncDockerActionTask(ctx, actor, item)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, nil
}

func (s *Service) GetInstance(ctx context.Context, actor hosts.User, id string) (coreapp.AppInstance, error) {
	if s.Instances == nil {
		return coreapp.AppInstance{}, coreapp.ErrUnsupported
	}
	item, err := s.Instances.Get(ctx, id)
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	item, err = s.hydrateConfiguration(ctx, item)
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	if err = s.authorize(actor, item.HostID); err != nil {
		return coreapp.AppInstance{}, err
	}
	if item.DeploymentTaskID != "" {
		item, err = s.syncTask(ctx, actor, item)
		if err != nil {
			return coreapp.AppInstance{}, err
		}
	}
	item, err = s.syncDockerActionTask(ctx, actor, item)
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	return item, nil
}

// VerifyHealth performs the same loopback-only health probe used by the
// application lifecycle. It is exposed as a narrow restore boundary so a
// backup restore cannot report success from file transfer alone.
func (s *Service) VerifyHealth(ctx context.Context, actor hosts.User, id string) error {
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return err
	}
	if item.Status == coreapp.InstanceRunning && item.Health.Status == "healthy" && item.Health.CheckedAt != "" {
		return nil
	}
	_, err = s.verifyHealthForInstance(ctx, actor, item)
	return err
}

// healthFailuresBeforeDegraded rides out one missed check, such as a restart.
const healthFailuresBeforeDegraded = 2

const runningHealthFailed = "运行中健康检查失败"

// RunHealthChecks re-checks running applications until ctx ends, so that a
// container stopped or crashed after deployment no longer shows as healthy.
func (s *Service) RunHealthChecks(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	failures := map[string]int{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.checkRunningHealth(ctx, failures)
		}
	}
}

func (s *Service) checkRunningHealth(ctx context.Context, failures map[string]int) {
	if s.Instances == nil {
		return
	}
	items, err := s.Instances.List(ctx, "", "", "")
	if err != nil {
		return
	}
	actor := hosts.User{ID: "panel-health", Role: "admin"}
	for _, item := range items {
		recovering := item.Status == coreapp.InstanceDegraded && strings.HasPrefix(item.Health.Reason, runningHealthFailed)
		if item.Status != coreapp.InstanceRunning && !recovering {
			delete(failures, item.ID)
			continue
		}
		probe := item
		probe.Status = coreapp.InstanceRunning
		_, verifyErr := s.verifyHealthForInstance(ctx, actor, probe)
		if verifyErr == nil {
			delete(failures, item.ID)
			continue
		}
		// An unreachable Agent says nothing about the application.
		if !strings.HasPrefix(verifyErr.Error(), "application health check failed") {
			continue
		}
		failures[item.ID]++
		if recovering || failures[item.ID] < healthFailuresBeforeDegraded {
			continue
		}
		item.Status = coreapp.InstanceDegraded
		item.Health = coreapp.AppHealth{Status: "unhealthy", Reason: runningHealthFailed + "：" + redact(verifyErr.Error()), CheckedAt: s.now().UTC().Format(time.RFC3339Nano)}
		item.UpdatedAt = item.Health.CheckedAt
		_, _ = s.Instances.Update(ctx, item)
	}
}

func (s *Service) verifyHealthForInstance(ctx context.Context, actor hosts.User, item coreapp.AppInstance) (coreapp.AppInstance, error) {
	if item.Status != coreapp.InstanceRunning {
		return item, coreapp.ErrConflict
	}
	template, err := s.GetTemplate(ctx, item.TemplateID)
	if err != nil {
		return item, err
	}
	if s.Docker == nil {
		return item, coreapp.ErrUnsupported
	}
	hostPort := 0
	for _, binding := range item.Ports {
		if binding.ContainerPort == template.HealthCheck.Port {
			hostPort = binding.HostPort
			break
		}
	}
	if hostPort < 1 || hostPort > 65535 {
		return item, coreapp.ErrInvalidConfiguration
	}
	request := protocol.DockerRequest{HealthMethod: "GET", ExpectedStatus: 200, HealthTimeout: 10}
	switch template.HealthCheck.Type {
	case "http":
		request.Action = "health_http"
		request.HealthURL = fmt.Sprintf("http://127.0.0.1:%d%s", hostPort, template.HealthCheck.Path)
	case "tcp":
		request.Action = "health_tcp"
		request.HealthURL = fmt.Sprintf("tcp://127.0.0.1:%d", hostPort)
	default:
		return item, coreapp.ErrUnsupported
	}
	response, err := s.Docker.Action(ctx, actor, item.HostID, request)
	if err != nil {
		return item, err
	}
	if !response.Success {
		detail := redact(strings.TrimSpace(response.Error))
		if detail == "" {
			detail = "remote probe returned unsuccessful status"
		}
		return item, fmt.Errorf("application health check failed: %s", detail)
	}
	item.Health = coreapp.AppHealth{Status: "healthy", CheckedAt: s.now().UTC().Format(time.RFC3339Nano)}
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	updated, err := s.Instances.Update(ctx, item)
	return updated, err
}

// RestoreConfiguration is the application-facing restore seam used by
// Backup Center. It deliberately accepts public values only; secret values
// remain in the vault and are never serialized into backup artifacts.
func (s *Service) RestoreConfiguration(ctx context.Context, actor hosts.User, id string, values map[string]any) error {
	copyValues := map[string]any{}
	for key, value := range values {
		copyValues[key] = value
	}
	_, err := s.UpdateConfig(ctx, actor, id, ConfigUpdateInput{Values: copyValues, Confirm: true})
	return err
}

// Quiesce stops a running application before a consistency-sensitive backup
// or restore and returns a closure that resumes it. Stopped instances remain
// stopped, so a backup never changes their lifecycle state unexpectedly.
func (s *Service) Quiesce(ctx context.Context, actor hosts.User, id string) (func() error, error) {
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if item.Status == coreapp.InstanceStopped {
		return func() error { return nil }, nil
	}
	if item.Status != coreapp.InstanceRunning && item.Status != coreapp.InstanceDegraded {
		return nil, coreapp.ErrConflict
	}
	stopped, err := s.runActionAndWait(ctx, actor, id, "stop")
	if err != nil {
		return nil, err
	}
	if stopped.Status != coreapp.InstanceStopped {
		return nil, coreapp.ErrConflict
	}
	return func() error {
		resumeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		started, resumeErr := s.runActionAndWait(resumeCtx, actor, id, "start")
		if resumeErr != nil {
			return resumeErr
		}
		if started.Status != coreapp.InstanceRunning {
			return coreapp.ErrConflict
		}
		return nil
	}, nil
}

func (s *Service) runActionAndWait(ctx context.Context, actor hosts.User, id, action string) (coreapp.AppInstance, error) {
	accepted, deployment, err := s.Action(ctx, actor, id, ActionInput{Action: action, Confirm: true})
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	if deployment.TaskID == "" {
		return coreapp.AppInstance{}, coreapp.ErrInvalidConfiguration
	}
	runtime, ok := s.Docker.(DockerTaskRuntime)
	if !ok {
		return coreapp.AppInstance{}, coreapp.ErrUnsupported
	}
	deadlineCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		task, taskErr := runtime.GetDockerTask(deadlineCtx, actor, deployment.TaskID)
		if taskErr != nil {
			return coreapp.AppInstance{}, taskErr
		}
		if task.ID != deployment.TaskID || task.UserID != actor.ID || task.HostID != accepted.HostID || task.Source != "docker" {
			return coreapp.AppInstance{}, coreapp.ErrInvalidConfiguration
		}
		switch task.Status {
		case "success":
			item, getErr := s.GetInstance(deadlineCtx, actor, id)
			return item, getErr
		case "failed", "cancelled", "interrupted":
			if strings.TrimSpace(task.Error) == "" {
				return coreapp.AppInstance{}, coreapp.ErrConflict
			}
			return coreapp.AppInstance{}, fmt.Errorf("application action %s: %s", action, redact(task.Error))
		}
		select {
		case <-deadlineCtx.Done():
			return coreapp.AppInstance{}, deadlineCtx.Err()
		case <-ticker.C:
		}
	}
}

func (s *Service) Logs(ctx context.Context, actor hosts.User, id string, tail int) ([]string, error) {
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if isBrokerManagedProject(item) {
		if s.Docker == nil {
			return nil, coreapp.ErrUnsupported
		}
		response, actionErr := s.Docker.Action(ctx, actor, item.HostID, protocol.DockerRequest{Action: "project_logs", ProjectName: item.ComposeProject, Tail: tail})
		if actionErr != nil {
			return nil, actionErr
		}
		if !response.Success {
			return nil, fmt.Errorf("managed application logs failed: %s", redact(response.Error))
		}
		lines := strings.Split(strings.TrimRight(response.Output, "\r\n"), "\n")
		if len(lines) == 1 && lines[0] == "" {
			return []string{}, nil
		}
		if tail > 0 && len(lines) > tail {
			lines = lines[len(lines)-tail:]
		}
		for index := range lines {
			lines[index] = redact(lines[index])
		}
		return lines, nil
	}
	if item.DeploymentTaskID != "" && s.Deployment != nil {
		logs, logErr := s.Deployment.Logs(ctx, actor, item.DeploymentTaskID)
		if logErr == nil {
			result := make([]string, 0, len(logs))
			for _, entry := range logs {
				result = append(result, redact(entry.Message))
			}
			return result, nil
		}
	}
	if s.Docker == nil || item.ComposeFile == "" {
		return nil, errMissingComposeFile
	}
	logs, err := s.Docker.Logs(ctx, actor, item.HostID, "", tail)
	for i := range logs {
		logs[i] = redact(logs[i])
	}
	return logs, err
}

func (s *Service) Action(ctx context.Context, actor hosts.User, id string, input ActionInput) (coreapp.AppInstance, coreapp.AppDeployment, error) {
	if !isAdmin(actor) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPermissionDenied
	}
	if !input.Confirm {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrConfirmation
	}
	action := strings.ToLower(strings.TrimSpace(input.Action))
	if action != "start" && action != "stop" && action != "restart" {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrInvalidAction
	}
	release, lockErr := s.acquireOperation(ctx, id, action)
	if lockErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, lockErr
	}
	defer release()
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if item.Status == coreapp.InstanceRemoved || item.Status == coreapp.InstanceUninstalling || item.Status == coreapp.InstanceInstalling || item.Status == coreapp.InstanceUpdating || item.Status == coreapp.InstanceRollingBack {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrConflict
	}
	if s.Docker == nil || (strings.TrimSpace(item.ComposeFile) == "" && !isBrokerManagedProject(item)) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, errMissingComposeFile
	}
	request := protocol.DockerRequest{Action: "compose_" + action, ComposeFile: item.ComposeFile, Confirm: true}
	if isBrokerManagedProject(item) {
		request.Action = map[string]string{"start": "project_up", "stop": "project_stop", "restart": "project_restart"}[action]
		request.ProjectName = item.ComposeProject
	}
	runtime, ok := s.Docker.(DockerTaskRuntime)
	if !ok {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
	}
	if err = s.ensureNoActiveAppAction(ctx, actor, item, runtime); err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	var deployment coreapp.AppDeployment
	task, submitErr := runtime.SubmitDockerMutation(ctx, actor, item.HostID, request, func(task DockerMutationTask) error {
		if task.ID == "" || task.UserID != actor.ID || task.HostID != item.HostID || task.Source != "docker" || task.Status == "" {
			return coreapp.ErrInvalidConfiguration
		}
		now := s.now().UTC().Format(time.RFC3339Nano)
		deployment, err = s.Instances.AddDeployment(ctx, coreapp.AppDeployment{
			InstanceID: item.ID, TaskID: task.ID, Operation: action, Status: task.Status,
			ToVersion: item.TemplateVersion, CreatedAt: now, UpdatedAt: now,
		})
		return err
	})
	if submitErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, submitErr
	}
	if task.ID == "" || task.UserID != actor.ID || task.HostID != item.HostID || task.Source != "docker" || deployment.TaskID == "" {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrInvalidConfiguration
	}
	s.record(ctx, actor, "app."+action+".accepted", item.ID, item.HostID, string(task.Status))
	return item, deployment, nil
}

func (s *Service) UpdateConfig(ctx context.Context, actor hosts.User, id string, input ConfigUpdateInput) (coreapp.AppInstance, error) {
	if !isAdmin(actor) {
		return coreapp.AppInstance{}, coreapp.ErrPermissionDenied
	}
	if !input.Confirm {
		return coreapp.AppInstance{}, coreapp.ErrConfirmation
	}
	release, lockErr := s.acquireOperation(ctx, id, "update_config")
	if lockErr != nil {
		return coreapp.AppInstance{}, lockErr
	}
	defer release()
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	brokerManaged := isBrokerManagedProject(item)
	if err = s.ensureNoActiveAppAction(ctx, actor, item, nil); err != nil {
		return coreapp.AppInstance{}, err
	}
	previousItem := item
	template, err := s.GetTemplate(ctx, item.TemplateID)
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	fields := map[string]coreapp.ConfigField{}
	for _, field := range append(append([]coreapp.ConfigField{}, template.Variables...), template.Secrets...) {
		fields[field.Key] = field
	}
	secretValues := map[string]string{}
	publicValues := map[string]any{}
	for key, value := range input.Values {
		field, ok := fields[key]
		if !ok || !field.Mutable {
			return coreapp.AppInstance{}, fmt.Errorf("%w: %s", coreapp.ErrInvalidConfiguration, key)
		}
		if err = coreapp.ValidateConfigField(field, value); err != nil {
			return coreapp.AppInstance{}, err
		}
		if coreapp.IsSecretConfigField(field) {
			if strings.TrimSpace(fmt.Sprint(value)) == "" {
				continue
			}
			secretValues[key] = fmt.Sprint(value)
		} else {
			publicValues[key] = value
		}
	}
	nextPorts := portMap(item.Ports)
	for name, hostPort := range input.Ports {
		spec, ok := findTemplatePort(template, name)
		if !ok || !spec.Mutable || hostPort < 1 || hostPort > 65535 {
			return coreapp.AppInstance{}, coreapp.ErrInvalidConfiguration
		}
		nextPorts[name] = hostPort
	}
	nextVolumes := volumeMap(item.Volumes)
	if brokerManaged && len(input.Volumes) > 0 {
		return coreapp.AppInstance{}, coreapp.ErrInvalidConfiguration
	}
	host, err := s.Hosts.AuthorizeHost(actor, item.HostID)
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	managedRoot := ""
	if !brokerManaged {
		managedRoot, err = s.managedApplicationRoot(ctx, actor, host, template.ID, item.ID)
		if err != nil {
			return coreapp.AppInstance{}, err
		}
	}
	for name, hostPath := range input.Volumes {
		spec, ok := findTemplateVolume(template, name)
		pathAllowed := coreapp.PathAllowed(hostPath, spec.AllowedRoots)
		if managedRoot != "" {
			pathAllowed = strictManagedChild(managedRoot, hostPath)
		}
		if !ok || !spec.Mutable || !pathAllowed {
			return coreapp.AppInstance{}, coreapp.ErrInvalidConfiguration
		}
		nextVolumes[name] = hostPath
	}
	var ports []coreapp.PortBinding
	var volumes []coreapp.VolumeBinding
	if brokerManaged {
		ports, _, err = bindingsWithManagedRoot(template, nextPorts, nil, "")
		volumes = append([]coreapp.VolumeBinding(nil), item.Volumes...)
	} else {
		ports, volumes, err = bindingsWithManagedRoot(template, nextPorts, nextVolumes, managedRoot)
	}
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	previousConfig, err := s.Instances.LoadConfig(ctx, item.ID)
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	if s.Applier == nil {
		if _, ok := s.Deployment.(ApplicationDeploymentRuntime); !ok {
			// Do not persist a change that cannot be applied. This keeps the
			// validate/diff/confirm/apply contract honest for custom runtimes.
			return item, coreapp.ErrUnsupported
		}
	}
	if len(secretValues) > 0 && s.Vault == nil {
		return item, coreapp.ErrUnsupported
	}
	previousSecrets := map[string]string{}
	for key := range secretValues {
		if containsString(previousConfig.SecretKeys, key) {
			value, getErr := s.Vault.Get(ctx, item.ID, key)
			if getErr != nil {
				return coreapp.AppInstance{}, coreapp.ErrUnsupported
			}
			previousSecrets[key] = value
		}
	}
	restoreConfig := func() error {
		var restoreErr error
		for key := range publicValues {
			if value, exists := previousConfig.Values[key]; exists {
				if err := s.Instances.SaveConfig(ctx, item.ID, key, value, false); err != nil {
					restoreErr = errors.Join(restoreErr, err)
				}
			} else {
				if err := s.Instances.DeleteConfig(ctx, item.ID, key); err != nil {
					restoreErr = errors.Join(restoreErr, err)
				}
			}
		}
		for key := range secretValues {
			if value, exists := previousSecrets[key]; exists {
				if err := s.Vault.Put(ctx, item.ID, key, value); err != nil {
					restoreErr = errors.Join(restoreErr, err)
				}
				if err := s.Instances.SaveConfig(ctx, item.ID, key, nil, true); err != nil {
					restoreErr = errors.Join(restoreErr, err)
				}
			} else {
				if err := s.Vault.DeleteKey(ctx, item.ID, key); err != nil {
					restoreErr = errors.Join(restoreErr, err)
				}
				if err := s.Instances.DeleteConfig(ctx, item.ID, key); err != nil {
					restoreErr = errors.Join(restoreErr, err)
				}
			}
		}
		return restoreErr
	}
	restoreInstance := func() error {
		_, err := s.Instances.Update(ctx, previousItem)
		return err
	}
	for key, value := range publicValues {
		if err = s.Instances.SaveConfig(ctx, item.ID, key, value, false); err != nil {
			return coreapp.AppInstance{}, errors.Join(err, restoreConfig())
		}
	}
	for key, value := range secretValues {
		if err = s.Vault.Put(ctx, item.ID, key, value); err != nil {
			return coreapp.AppInstance{}, errors.Join(err, restoreConfig())
		}
		if err = s.Instances.SaveConfig(ctx, item.ID, key, nil, true); err != nil {
			return coreapp.AppInstance{}, errors.Join(err, restoreConfig())
		}
	}
	nextConfiguration := previousConfig
	if nextConfiguration.Values == nil {
		nextConfiguration.Values = map[string]any{}
	}
	for key, value := range publicValues {
		nextConfiguration.Values[key] = value
	}
	nextConfiguration.SecretKeys = append([]string(nil), previousConfig.SecretKeys...)
	for key := range secretValues {
		if !containsString(nextConfiguration.SecretKeys, key) {
			nextConfiguration.SecretKeys = append(nextConfiguration.SecretKeys, key)
		}
	}
	item.Configuration = nextConfiguration
	item.Ports, item.Volumes = ports, volumes
	var task coredeployment.Task
	if s.Applier != nil {
		task, err = s.Applier.ApplyConfiguration(ctx, actor, item, publicValues, secretValues)
	} else {
		task, err = s.createDeploymentTask(ctx, actor, template.CurrentVersion().DeploymentID, item.HostID, item.ID)
	}
	if err != nil {
		return coreapp.AppInstance{}, errors.Join(err, restoreConfig())
	}
	item.Status, item.DeploymentTaskID, item.UpdatedAt = coreapp.InstanceUpdating, task.ID, s.now().UTC().Format(time.RFC3339Nano)
	item, err = s.Instances.Update(ctx, item)
	if err != nil {
		restoreErr := restoreConfig()
		s.cancelTask(ctx, actor, task.ID)
		return coreapp.AppInstance{}, errors.Join(err, restoreErr, restoreInstance())
	}
	if s.Applier == nil {
		if _, err = s.Deployment.Start(ctx, actor, task.ID); err != nil {
			restoreErr := restoreConfig()
			s.cancelTask(ctx, actor, task.ID)
			return coreapp.AppInstance{}, errors.Join(err, restoreErr, restoreInstance())
		}
	}
	_, err = s.Instances.AddDeployment(ctx, coreapp.AppDeployment{InstanceID: item.ID, TaskID: task.ID, Operation: "update_config", FromVersion: item.TemplateVersion, ToVersion: item.TemplateVersion, Status: string(task.Status), CreatedAt: item.UpdatedAt, UpdatedAt: item.UpdatedAt})
	if err != nil {
		restoreErr := restoreConfig()
		s.cancelTask(ctx, actor, task.ID)
		return coreapp.AppInstance{}, errors.Join(err, restoreErr, restoreInstance())
	}
	s.record(ctx, actor, "app.update_config", item.ID, item.HostID, "success")
	return item, nil
}

func (s *Service) Upgrade(ctx context.Context, actor hosts.User, id string, confirm bool) (coreapp.AppInstance, coreapp.AppDeployment, error) {
	if !isAdmin(actor) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPermissionDenied
	}
	if !confirm {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrConfirmation
	}
	release, lockErr := s.acquireOperation(ctx, id, "upgrade")
	if lockErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, lockErr
	}
	defer release()
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if err = s.ensureNoActiveAppAction(ctx, actor, item, nil); err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	template, err := s.GetTemplate(ctx, item.TemplateID)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	latest := template.CurrentVersion()
	if latest.Version == item.TemplateVersion {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrNoNewerVersion
	}
	if latest.Version == "" || latest.DeploymentID == "" {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
	}
	preflight, err := s.Preflight(ctx, actor, template.ID, item.HostID, portMap(item.Ports))
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if !preflight.CanInstall {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPreflightBlocked
	}
	task, err := s.createDeploymentTask(ctx, actor, latest.DeploymentID, item.HostID, item.ID)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	previousVersion := item.TemplateVersion
	item.TemplateVersion, item.Status, item.DeploymentTaskID, item.UpdatedAt = latest.Version, coreapp.InstanceUpdating, task.ID, s.now().UTC().Format(time.RFC3339Nano)
	item, err = s.Instances.Update(ctx, item)
	if err != nil {
		s.cancelTask(ctx, actor, task.ID)
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	started, err := s.Deployment.Start(ctx, actor, task.ID)
	if err != nil {
		item.TemplateVersion, item.Status = previousVersion, coreapp.InstanceFailed
		item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
		if rollbackErr := func() error { _, updateErr := s.Instances.Update(ctx, item); return updateErr }(); rollbackErr != nil {
			err = errors.Join(err, rollbackErr)
		}
		s.cancelTask(ctx, actor, task.ID)
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	item.DeploymentTaskID = started.ID
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	item, err = s.Instances.Update(ctx, item)
	if err != nil {
		s.cancelTask(ctx, actor, started.ID)
		s.record(ctx, actor, "app.upgrade.state_sync", item.ID, item.HostID, "failed")
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application upgrade state sync failed: %w", err)
	}
	deployment := coreapp.AppDeployment{InstanceID: item.ID, TaskID: started.ID, Operation: "upgrade", FromVersion: previousVersion, ToVersion: latest.Version, Status: string(started.Status), CreatedAt: item.UpdatedAt, UpdatedAt: item.UpdatedAt}
	deployment, err = s.Instances.AddDeployment(ctx, deployment)
	if err != nil {
		s.cancelTask(ctx, actor, started.ID)
		s.record(ctx, actor, "app.upgrade.state_sync", item.ID, item.HostID, "failed")
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application upgrade history sync failed: %w", err)
	}
	s.record(ctx, actor, "app.upgrade", item.ID, item.HostID, "success")
	return item, deployment, nil
}

func (s *Service) Rollback(ctx context.Context, actor hosts.User, id string, confirm bool) (coreapp.AppInstance, coreapp.AppDeployment, error) {
	if !isAdmin(actor) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPermissionDenied
	}
	if !confirm {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrConfirmation
	}
	release, lockErr := s.acquireOperation(ctx, id, "rollback")
	if lockErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, lockErr
	}
	defer release()
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if err = s.ensureNoActiveAppAction(ctx, actor, item, nil); err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if item.DeploymentTaskID == "" || s.Deployment == nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
	}
	template, templateErr := s.GetTemplate(ctx, item.TemplateID)
	if templateErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, templateErr
	}
	targetVersion := s.previousVersion(ctx, item.ID, item.TemplateVersion)
	if targetVersion != "" {
		if _, ok := template.Version(targetVersion); !ok {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
		}
		if _, ok := s.Deployment.(ApplicationDeploymentRuntime); !ok {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
		}
		preflight, preflightErr := s.Preflight(ctx, actor, template.ID, item.HostID, portMap(item.Ports))
		if preflightErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, preflightErr
		}
		if !preflight.CanInstall {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPreflightBlocked
		}
		version, _ := template.Version(targetVersion)
		task, taskErr := s.createDeploymentTask(ctx, actor, version.DeploymentID, item.HostID, item.ID)
		if taskErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, taskErr
		}
		previousItem := item
		item.TemplateVersion, item.Status, item.DeploymentTaskID, item.UpdatedAt = targetVersion, coreapp.InstanceRollingBack, task.ID, s.now().UTC().Format(time.RFC3339Nano)
		item, err = s.Instances.Update(ctx, item)
		if err != nil {
			s.cancelTask(ctx, actor, task.ID)
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
		}
		started, startErr := s.Deployment.Start(ctx, actor, task.ID)
		if startErr != nil {
			if restoreErr := func() error { _, updateErr := s.Instances.Update(ctx, previousItem); return updateErr }(); restoreErr != nil {
				startErr = errors.Join(startErr, restoreErr)
			}
			s.cancelTask(ctx, actor, task.ID)
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, startErr
		}
		item.DeploymentTaskID, item.UpdatedAt = started.ID, s.now().UTC().Format(time.RFC3339Nano)
		item, err = s.Instances.Update(ctx, item)
		if err != nil {
			s.cancelTask(ctx, actor, started.ID)
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application rollback state sync failed: %w", err)
		}
		deployment := coreapp.AppDeployment{InstanceID: item.ID, TaskID: started.ID, Operation: "rollback", FromVersion: previousItem.TemplateVersion, ToVersion: targetVersion, Status: string(started.Status), CreatedAt: item.UpdatedAt, UpdatedAt: item.UpdatedAt}
		deployment, err = s.Instances.AddDeployment(ctx, deployment)
		if err != nil {
			s.cancelTask(ctx, actor, started.ID)
			_, restoreErr := s.Instances.Update(ctx, previousItem)
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, errors.Join(err, restoreErr)
		}
		s.record(ctx, actor, "app.rollback", item.ID, item.HostID, "success")
		return item, deployment, nil
	}
	// With no earlier version this only cleans up a failed deployment. On a
	// working application it would restore nothing and mark it failed.
	if item.Status != coreapp.InstanceFailed {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrNoRollbackTarget
	}
	task, err := s.Deployment.Rollback(ctx, actor, item.DeploymentTaskID, true)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	item.Status = coreapp.InstanceRollingBack
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	item, err = s.Instances.Update(ctx, item)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application rollback state sync failed: %w", err)
	}
	deployment := coreapp.AppDeployment{InstanceID: item.ID, TaskID: task.ID, Operation: "rollback", FromVersion: item.TemplateVersion, Status: string(task.Status), CreatedAt: item.UpdatedAt, UpdatedAt: item.UpdatedAt}
	deployment, err = s.Instances.AddDeployment(ctx, deployment)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	s.record(ctx, actor, "app.rollback", item.ID, item.HostID, "success")
	return item, deployment, nil
}

func (s *Service) previousVersion(ctx context.Context, instanceID, currentVersion string) string {
	if s == nil || s.Instances == nil {
		return ""
	}
	items, err := s.Instances.ListDeployments(ctx, instanceID)
	if err != nil {
		return ""
	}
	for _, item := range items {
		if (item.Operation == "upgrade" || item.Operation == "rollback") && item.ToVersion == currentVersion && item.FromVersion != "" && item.FromVersion != currentVersion {
			return item.FromVersion
		}
	}
	return ""
}

func (s *Service) Uninstall(ctx context.Context, actor hosts.User, id string, confirm, deleteData, deleteDataConfirm bool) (coreapp.AppInstance, coreapp.AppDeployment, error) {
	if !isAdmin(actor) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPermissionDenied
	}
	if !confirm {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrConfirmation
	}
	if deleteData && !deleteDataConfirm {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrConfirmation
	}
	release, lockErr := s.acquireOperation(ctx, id, "uninstall")
	if lockErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, lockErr
	}
	defer release()
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	brokerManaged := isBrokerManagedProject(item)
	if err = s.ensureNoActiveAppAction(ctx, actor, item, nil); err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if s.Docker == nil || (item.ComposeFile == "" && !brokerManaged) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, errMissingComposeFile
	}
	if brokerManaged {
		runtime, ok := s.Docker.(DockerTaskRuntime)
		if !ok {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
		}
		if err = s.ensureNoActiveAppAction(ctx, actor, item, runtime); err != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
		}
		request := protocol.DockerRequest{Action: "project_uninstall", ProjectName: item.ComposeProject, DeleteData: deleteData, Confirm: true}
		operation := "uninstall"
		if deleteData {
			operation = "uninstall_delete_data"
		}
		var deployment coreapp.AppDeployment
		task, submitErr := runtime.SubmitDockerMutation(ctx, actor, item.HostID, request, func(task DockerMutationTask) error {
			if task.ID == "" || task.UserID != actor.ID || task.HostID != item.HostID || task.Source != "docker" || task.Status == "" {
				return coreapp.ErrInvalidConfiguration
			}
			now := s.now().UTC().Format(time.RFC3339Nano)
			deployment, err = s.Instances.AddDeployment(ctx, coreapp.AppDeployment{
				InstanceID: item.ID, TaskID: task.ID, Operation: operation, Status: task.Status,
				FromVersion: item.TemplateVersion, CreatedAt: now, UpdatedAt: now,
			})
			if err != nil {
				return err
			}
			// Deleting data kept by an earlier uninstall: the app stays uninstalled
			// whether or not the deletion works.
			if item.Status != coreapp.InstanceRemoved {
				item.Status = coreapp.InstanceUninstalling
			}
			reason := "容器停止任务已排队；数据将保留"
			if deleteData {
				reason = "容器与受管数据删除任务已排队"
			}
			item.Health = coreapp.AppHealth{Status: "unknown", Reason: reason}
			item.UpdatedAt = now
			_, err = s.Instances.Update(ctx, item)
			return err
		})
		if submitErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, submitErr
		}
		if task.ID == "" || task.UserID != actor.ID || task.HostID != item.HostID || task.Source != "docker" || deployment.TaskID != task.ID {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrInvalidConfiguration
		}
		s.record(ctx, actor, "app.uninstall.accepted", item.ID, item.HostID, string(task.Status))
		return item, deployment, nil
	}
	request := protocol.DockerRequest{Action: "compose_down", ComposeFile: item.ComposeFile, Confirm: true}
	// Older path-based installations retain the existing synchronous cleanup
	// flow. Newly installed managed projects use the durable task path above.
	response, actionErr := s.Docker.Action(ctx, actor, item.HostID, request)
	if actionErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, actionErr
	}
	if !response.Success {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("%w: %s", coreapp.ErrConflict, redact(response.Error))
	}
	if deleteData {
		if s.Data == nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
		}
		template, templateErr := s.GetTemplate(ctx, item.TemplateID)
		if templateErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, templateErr
		}
		host, hostErr := s.Hosts.AuthorizeHost(actor, item.HostID)
		if hostErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, hostErr
		}
		managedRoot, rootErr := s.managedApplicationRoot(ctx, actor, host, item.TemplateID, item.ID)
		if rootErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, rootErr
		}
		for _, volume := range item.Volumes {
			spec, ok := findTemplateVolume(template, volume.Name)
			pathAllowed := coreapp.PathAllowed(volume.HostPath, spec.AllowedRoots)
			if !pathAllowed && managedRoot != "" {
				pathAllowed = strictManagedChild(managedRoot, volume.HostPath)
			}
			if !ok || !volume.Persistent || !pathAllowed {
				return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrInvalidConfiguration
			}
			if err = s.Data.RemoveData(ctx, actor, item.HostID, volume.HostPath); err != nil {
				item.Status = coreapp.InstanceUninstalling
				item.Health = coreapp.AppHealth{Status: "unknown", Reason: "应用已停止，但数据删除未完成"}
				item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
				_, stateErr := s.Instances.Update(ctx, item)
				return coreapp.AppInstance{}, coreapp.AppDeployment{}, errors.Join(err, stateErr)
			}
		}
	}
	item.Status = coreapp.InstanceRemoved
	reason := "应用已卸载，数据目录保留"
	if deleteData {
		reason = "应用与持久化数据已删除"
	}
	item.Health = coreapp.AppHealth{Status: "unknown", Reason: reason}
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	item, err = s.Instances.Update(ctx, item)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if s.Vault != nil {
		if vaultErr := s.Vault.Delete(ctx, item.ID); vaultErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application secret cleanup failed: %w", vaultErr)
		}
	}
	deployment := coreapp.AppDeployment{InstanceID: item.ID, Operation: "uninstall", Status: "completed", FromVersion: item.TemplateVersion, CreatedAt: item.UpdatedAt, UpdatedAt: item.UpdatedAt}
	deployment, err = s.Instances.AddDeployment(ctx, deployment)
	if err != nil {
		s.record(ctx, actor, "app.uninstall.state_sync", item.ID, item.HostID, "failed")
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application uninstall history sync failed: %w", err)
	}
	s.record(ctx, actor, "app.uninstall", item.ID, item.HostID, "success")
	return item, deployment, nil
}

func (s *Service) Deployments(ctx context.Context, actor hosts.User, id string) ([]coreapp.AppDeployment, error) {
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	return s.Instances.ListDeployments(ctx, item.ID)
}

type InstallInput struct {
	InstanceID, TemplateID, HostID, Name string
	Values                               map[string]any
	Ports                                map[string]int
	Volumes                              map[string]string
	Confirm                              bool
}
type ActionInput struct {
	Action  string
	Confirm bool
}
type ConfigUpdateInput struct {
	Values  map[string]any
	Ports   map[string]int
	Volumes map[string]string
	Confirm bool
}

func (s *Service) syncTask(ctx context.Context, actor hosts.User, item coreapp.AppInstance) (coreapp.AppInstance, error) {
	if s.Deployment == nil {
		return item, nil
	}
	// Uninstall is synchronous and may be retried after the compose task has
	// already been removed from the task center. Do not dereference the stale
	// install task while completing that durable state transition.
	if item.Status == coreapp.InstanceRemoved || item.Status == coreapp.InstanceUninstalling {
		return item, nil
	}
	task, err := s.Deployment.Get(ctx, actor, item.DeploymentTaskID)
	if err != nil {
		return item, err
	}
	switch task.Status {
	case coredeployment.Completed:
		if item.Status == coreapp.InstanceInstalling || item.Status == coreapp.InstanceUpdating || item.Status == coreapp.InstanceRollingBack {
			item.Status = coreapp.InstanceRunning
			item.Health.Status = "healthy"
		}
	case coredeployment.Failed, coredeployment.Cancelled:
		if item.Status == coreapp.InstanceInstalling || item.Status == coreapp.InstanceUpdating || item.Status == coreapp.InstanceRollingBack {
			item.Status = coreapp.InstanceFailed
			item.Health.Status = "unhealthy"
			item.Health.Reason = task.Error
		}
		if deployments, historyErr := s.Instances.ListDeployments(ctx, item.ID); historyErr == nil {
			for _, deployment := range deployments {
				if deployment.TaskID == task.ID && (deployment.Operation == "upgrade" || deployment.Operation == "rollback") && deployment.FromVersion != "" {
					item.TemplateVersion = deployment.FromVersion
					break
				}
			}
		}
	case coredeployment.Rollback:
		item.Status = coreapp.InstanceRollingBack
	default:
		if item.Status != coreapp.InstanceUpdating && item.Status != coreapp.InstanceRollingBack {
			item.Status = coreapp.InstanceInstalling
		}
	}
	if task.PreState.Compose.File != "" {
		item.ComposeFile = task.PreState.Compose.File
	}
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	updated, updateErr := s.Instances.Update(ctx, item)
	if updateErr != nil {
		return item, updateErr
	}
	item = updated
	if updater, ok := s.Instances.(coreapp.DeploymentStatusUpdater); ok && task.ID != "" {
		// Deployment history is part of the user-visible lifecycle contract;
		// reconcile it whenever the task is observed so it cannot remain in
		// the initial checking state after the worker has completed.
		if historyErr := updater.UpdateDeploymentStatus(ctx, item.ID, task.ID, string(task.Status), task.Error); historyErr != nil && !errors.Is(historyErr, coreapp.ErrInstanceNotFound) {
			return item, historyErr
		}
	}
	return item, nil
}

func managedProjectAction(operation string) bool {
	switch operation {
	case "start", "stop", "restart", "uninstall", "uninstall_delete_data":
		return true
	default:
		return false
	}
}

func managedProjectTaskActive(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "queued", "running", "paused", "cancelling":
		return true
	default:
		return false
	}
}

func (s *Service) latestAppAction(ctx context.Context, item coreapp.AppInstance) (coreapp.AppDeployment, bool, error) {
	if s == nil || s.Instances == nil {
		return coreapp.AppDeployment{}, false, nil
	}
	deployments, err := s.Instances.ListDeployments(ctx, item.ID)
	if err != nil {
		return coreapp.AppDeployment{}, false, err
	}
	for _, deployment := range deployments {
		if strings.TrimSpace(deployment.TaskID) == "" {
			continue
		}
		if managedProjectAction(deployment.Operation) {
			return deployment, true, nil
		}
		// A newer install/upgrade/rollback lifecycle supersedes an older
		// task-backed Docker lifecycle projection for the same instance.
		return coreapp.AppDeployment{}, false, nil
	}
	return coreapp.AppDeployment{}, false, nil
}

func (s *Service) ensureNoActiveAppAction(ctx context.Context, actor hosts.User, item coreapp.AppInstance, runtime DockerTaskRuntime) error {
	deployment, found, err := s.latestAppAction(ctx, item)
	if err != nil || !found {
		return err
	}
	if runtime == nil {
		runtime, _ = s.Docker.(DockerTaskRuntime)
	}
	if runtime == nil {
		if managedProjectTaskActive(deployment.Status) {
			return coreapp.ErrConflict
		}
		return nil
	}
	task, err := runtime.GetDockerTask(ctx, actor, deployment.TaskID)
	if err != nil {
		return err
	}
	if task.ID != deployment.TaskID || task.HostID != item.HostID || task.Source != "docker" {
		return coreapp.ErrInvalidConfiguration
	}
	if managedProjectTaskActive(task.Status) {
		return coreapp.ErrConflict
	}
	return nil
}

func (s *Service) syncDockerActionTask(ctx context.Context, actor hosts.User, item coreapp.AppInstance) (coreapp.AppInstance, error) {
	runtime, ok := s.Docker.(DockerTaskRuntime)
	if !ok {
		return item, nil
	}
	if item.Status == coreapp.InstanceInstalling || item.Status == coreapp.InstanceUpdating || item.Status == coreapp.InstanceRollingBack {
		return item, nil
	}
	deployment, found, err := s.latestAppAction(ctx, item)
	if err != nil || !found {
		return item, err
	}
	task, err := runtime.GetDockerTask(ctx, actor, deployment.TaskID)
	if err != nil {
		return item, err
	}
	if task.ID != deployment.TaskID || task.HostID != item.HostID || task.Source != "docker" {
		return item, coreapp.ErrInvalidConfiguration
	}
	if updater, ok := s.Instances.(coreapp.DeploymentStatusUpdater); ok && (deployment.Status != task.Status || deployment.Error != task.Error) {
		if err = updater.UpdateDeploymentStatus(ctx, item.ID, task.ID, task.Status, task.Error); err != nil && !errors.Is(err, coreapp.ErrInstanceNotFound) {
			return item, err
		}
	}
	if managedProjectTaskActive(task.Status) {
		return item, nil
	}
	if !isAppActionTaskTerminal(task.Status) {
		return item, nil
	}
	if task.Status == "success" {
		expected := coreapp.InstanceStopped
		if deployment.Operation == "start" || deployment.Operation == "restart" {
			expected = coreapp.InstanceRunning
		} else if strings.HasPrefix(deployment.Operation, "uninstall") {
			expected = coreapp.InstanceRemoved
		}
		if deployment.Status == task.Status {
			if strings.HasPrefix(deployment.Operation, "uninstall") && item.Status == expected && item.Health.Status == "unknown" {
				if s.Vault != nil {
					if vaultErr := s.Vault.Delete(ctx, item.ID); vaultErr != nil {
						return item, fmt.Errorf("application secret cleanup failed: %w", vaultErr)
					}
				}
				return item, nil
			}
			if deployment.Operation == "stop" && item.Status == expected && item.Health.Status == "unknown" {
				return item, nil
			}
			if (deployment.Operation == "start" || deployment.Operation == "restart") && ((item.Status == coreapp.InstanceRunning && item.Health.Status == "healthy") || (item.Status == coreapp.InstanceDegraded && item.Health.Status == "unhealthy")) {
				return item, nil
			}
		}
	} else if deployment.Status == task.Status && item.Status == coreapp.InstanceDegraded {
		return item, nil
	}
	switch task.Status {
	case "success":
		if deployment.Operation == "start" || deployment.Operation == "restart" {
			item.Status = coreapp.InstanceRunning
			item.Health = coreapp.AppHealth{Status: "unknown", Reason: "等待健康检查"}
		} else if strings.HasPrefix(deployment.Operation, "uninstall") {
			item.Status = coreapp.InstanceRemoved
			item.Health.Status = "unknown"
			if deployment.Operation == "uninstall_delete_data" {
				item.Health.Reason = "应用与受管数据已删除并核验"
			} else {
				item.Health.Reason = "应用已卸载；受管数据已保留并核验"
			}
		} else {
			item.Status = coreapp.InstanceStopped
			item.Health = coreapp.AppHealth{Status: "unknown", Reason: "应用已停止"}
		}
	default:
		// Deleting kept data can fail after the app is gone; it stays uninstalled.
		if item.Status == coreapp.InstanceRemoved {
			return item, nil
		}
		item.Status = coreapp.InstanceDegraded
		item.Health = coreapp.AppHealth{Status: "unhealthy", Reason: "应用操作未完成；请查看对应任务详情"}
	}
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	updated, updateErr := s.Instances.Update(ctx, item)
	if updateErr != nil {
		return item, updateErr
	}
	s.record(ctx, actor, "app."+deployment.Operation+".task_sync", item.ID, item.HostID, task.Status)
	if task.Status == "success" && (deployment.Operation == "start" || deployment.Operation == "restart") {
		verified, healthErr := s.verifyHealthForInstance(ctx, actor, updated)
		if healthErr == nil {
			s.record(ctx, actor, "app.health.verify", item.ID, item.HostID, "success")
			return verified, nil
		}
		updated.Status = coreapp.InstanceDegraded
		updated.Health = coreapp.AppHealth{Status: "unhealthy", Reason: "启动后健康检查失败：" + redact(healthErr.Error()), CheckedAt: s.now().UTC().Format(time.RFC3339Nano)}
		updated.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
		verified, updateErr = s.Instances.Update(ctx, updated)
		s.record(ctx, actor, "app.health.verify", item.ID, item.HostID, "failed")
		return verified, updateErr
	}
	if task.Status == "success" && strings.HasPrefix(deployment.Operation, "uninstall") && s.Vault != nil {
		if vaultErr := s.Vault.Delete(ctx, item.ID); vaultErr != nil {
			return updated, fmt.Errorf("application secret cleanup failed: %w", vaultErr)
		}
	}
	return updated, nil
}

func isAppActionTaskTerminal(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "success", "failed", "cancelled", "interrupted":
		return true
	default:
		return false
	}
}

func (s *Service) addPortConflicts(ctx context.Context, actor hosts.User, hostID string, template coreapp.AppTemplate, requested map[string]int) ([]coreapp.PortConflict, error) {
	used := map[int]string{}
	for _, item := range template.Ports {
		port := item.DefaultPort
		if requested != nil && requested[item.Name] > 0 {
			port = requested[item.Name]
		}
		if port > 0 {
			used[port] = item.Name
		}
	}
	if s.Docker == nil {
		return nil, coreapp.ErrUnsupported
	}
	snapshot, err := s.Docker.Snapshot(ctx, actor, hostID)
	if err != nil {
		return nil, err
	}
	conflicts := []coreapp.PortConflict{}
	re := regexp.MustCompile(`(?:^|\s|,)(?:[^: ]+:)?(\d+)->`)
	for _, container := range snapshot.Containers {
		matches := re.FindAllStringSubmatch(container.Ports, -1)
		for _, match := range matches {
			port, _ := strconv.Atoi(match[1])
			if _, ok := used[port]; ok {
				conflicts = append(conflicts, coreapp.PortConflict{Port: port, Protocol: "tcp", Occupier: container.Name, Suggested: nextPort(port, used)})
			}
		}
	}
	return conflicts, nil
}

func nextPort(port int, used map[int]string) int {
	for candidate := port + 1; candidate < 65536; candidate++ {
		if _, ok := used[candidate]; !ok {
			return candidate
		}
	}
	return 0
}

func portMap(bindings []coreapp.PortBinding) map[string]int {
	result := make(map[string]int, len(bindings))
	for _, binding := range bindings {
		result[binding.Name] = binding.HostPort
	}
	return result
}

func volumeMap(bindings []coreapp.VolumeBinding) map[string]string {
	result := make(map[string]string, len(bindings))
	for _, binding := range bindings {
		result[binding.Name] = binding.HostPath
	}
	return result
}

func matchesArchitecture(supported []string, actual string) bool {
	actual = strings.ToLower(strings.TrimSpace(actual))
	switch actual {
	case "x86_64", "x86-64":
		actual = "amd64"
	case "aarch64":
		actual = "arm64"
	}
	for _, value := range supported {
		if strings.EqualFold(strings.TrimSpace(value), actual) {
			return true
		}
	}
	return false
}

func parseResourceBytes(value string) (int64, bool) {
	parts := strings.Fields(strings.ToLower(strings.TrimSpace(value)))
	if len(parts) == 0 {
		return 0, false
	}
	number, err := strconv.ParseFloat(parts[0], 64)
	if err != nil || number <= 0 {
		return 0, false
	}
	multiplier := float64(1)
	if len(parts) > 1 {
		switch strings.TrimSpace(parts[1]) {
		case "b":
			multiplier = 1
		case "kb", "kib":
			multiplier = 1024
		case "mb", "mib":
			multiplier = 1024 * 1024
		case "gb", "gib":
			multiplier = 1024 * 1024 * 1024
		case "tb", "tib":
			multiplier = 1024 * 1024 * 1024 * 1024
		default:
			return 0, false
		}
	}
	bytes := number * multiplier
	if bytes > float64(^uint64(0)>>1) {
		return 0, false
	}
	return int64(bytes), true
}

func bindings(template coreapp.AppTemplate, requestedPorts map[string]int, requestedVolumes map[string]string) ([]coreapp.PortBinding, []coreapp.VolumeBinding, error) {
	return bindingsWithManagedRoot(template, requestedPorts, requestedVolumes, "")
}

func bindingsWithManagedRoot(template coreapp.AppTemplate, requestedPorts map[string]int, requestedVolumes map[string]string, managedRoot string) ([]coreapp.PortBinding, []coreapp.VolumeBinding, error) {
	managedRoot = path.Clean(strings.TrimSpace(managedRoot))
	if managedRoot == "." {
		managedRoot = ""
	}
	for name, host := range requestedPorts {
		spec, ok := findTemplatePort(template, name)
		if !ok || host < 1 || host > 65535 || (!spec.Mutable && host != spec.DefaultPort) {
			return nil, nil, coreapp.ErrInvalidConfiguration
		}
	}
	ports := []coreapp.PortBinding{}
	for _, spec := range template.Ports {
		host := spec.DefaultPort
		if requestedPorts != nil && requestedPorts[spec.Name] > 0 {
			host = requestedPorts[spec.Name]
		}
		if host < 1 || host > 65535 {
			return nil, nil, coreapp.ErrInvalidConfiguration
		}
		ports = append(ports, coreapp.PortBinding{Name: spec.Name, Protocol: spec.Protocol, ContainerPort: spec.ContainerPort, HostPort: host})
	}
	for name, host := range requestedVolumes {
		spec, ok := findTemplateVolume(template, name)
		pathAllowed := coreapp.PathAllowed(host, spec.AllowedRoots)
		if managedRoot != "" {
			pathAllowed = strictManagedChild(managedRoot, host)
		}
		if !ok || (!spec.Mutable && strings.TrimSpace(host) != spec.DefaultPath) || !pathAllowed {
			return nil, nil, coreapp.ErrInvalidConfiguration
		}
	}
	volumes := []coreapp.VolumeBinding{}
	for _, spec := range template.Volumes {
		host := spec.DefaultPath
		if managedRoot != "" {
			host = path.Join(managedRoot, spec.Name)
		}
		if requestedVolumes != nil && strings.TrimSpace(requestedVolumes[spec.Name]) != "" {
			host = requestedVolumes[spec.Name]
		}
		pathAllowed := coreapp.PathAllowed(host, spec.AllowedRoots)
		if managedRoot != "" {
			pathAllowed = strictManagedChild(managedRoot, host)
		}
		if !pathAllowed {
			return nil, nil, coreapp.ErrInvalidConfiguration
		}
		volumes = append(volumes, coreapp.VolumeBinding{Name: spec.Name, ContainerPath: spec.ContainerPath, HostPath: host, Persistent: spec.Persistent})
	}
	return ports, volumes, nil
}

func strictManagedChild(root, candidate string) bool {
	root = path.Clean(strings.TrimSpace(strings.ReplaceAll(root, "\\", "/")))
	candidate = strings.TrimSpace(strings.ReplaceAll(candidate, "\\", "/"))
	if !path.IsAbs(root) || !path.IsAbs(candidate) || root == "/" || strings.ContainsRune(candidate, '\x00') {
		return false
	}
	for _, segment := range strings.Split(candidate, "/") {
		if segment == ".." {
			return false
		}
	}
	candidate = path.Clean(candidate)
	return candidate != root && strings.HasPrefix(candidate, root+"/")
}

func findTemplatePort(template coreapp.AppTemplate, name string) (coreapp.PortSpec, bool) {
	for _, spec := range template.Ports {
		if spec.Name == name {
			return spec, true
		}
	}
	return coreapp.PortSpec{}, false
}

func findTemplateVolume(template coreapp.AppTemplate, name string) (coreapp.VolumeSpec, bool) {
	for _, spec := range template.Volumes {
		if spec.Name == name {
			return spec, true
		}
	}
	return coreapp.VolumeSpec{}, false
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func containsFold(values []string, wanted string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(wanted)) {
			return true
		}
	}
	return false
}

func safeInstanceIdentifier(value string) bool {
	return regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`).MatchString(strings.TrimSpace(value))
}

func (s *Service) authorize(actor hosts.User, hostID string) error {
	if s.Hosts == nil {
		return coreapp.ErrUnsupported
	}
	if _, err := s.Hosts.AuthorizeHost(actor, hostID); err != nil {
		return coreapp.ErrPermissionDenied
	}
	return nil
}

func (s *Service) hydrateConfiguration(ctx context.Context, item coreapp.AppInstance) (coreapp.AppInstance, error) {
	if s == nil || s.Instances == nil {
		return item, coreapp.ErrUnsupported
	}
	configuration, err := s.Instances.LoadConfig(ctx, item.ID)
	if err != nil {
		return item, err
	}
	item.Configuration = configuration
	return item, nil
}

func isAdmin(actor hosts.User) bool { return strings.EqualFold(strings.TrimSpace(actor.Role), "admin") }
func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now()
}
func (s *Service) record(ctx context.Context, actor hosts.User, action, target, hostID, outcome string) {
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: action, Target: target, HostID: hostID, Outcome: outcome})
}

func (s *Service) cancelTask(ctx context.Context, actor hosts.User, taskID string) {
	if canceller, ok := s.Deployment.(DeploymentCanceller); ok && taskID != "" {
		if _, err := canceller.Cancel(ctx, actor, taskID); err != nil {
			s.record(ctx, actor, "app.task_cancel", taskID, "", "failed")
		}
	}
}

func (s *Service) failInstall(ctx context.Context, item coreapp.AppInstance, cause error) (coreapp.AppInstance, coreapp.AppDeployment, error) {
	item.Status = coreapp.InstanceFailed
	item.Health = coreapp.AppHealth{Status: "unhealthy", Reason: redact(cause.Error())}
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	if updateErr := func() error { _, err := s.Instances.Update(ctx, item); return err }(); updateErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, errors.Join(cause, updateErr)
	}
	return coreapp.AppInstance{}, coreapp.AppDeployment{}, cause
}
func blocked(r *coreapp.PreflightResult, key, detail, suggestion string) coreapp.PreflightResult {
	r.Status = "BLOCKED"
	r.CanInstall = false
	r.Checks = append(r.Checks, coreapp.PreflightCheck{Key: key, Status: "BLOCKED", Detail: detail, Suggestion: suggestion})
	r.Errors = append(r.Errors, detail)
	return *r
}
func warn(r *coreapp.PreflightResult, key, detail string) {
	if r.Status == "PASS" {
		r.Status = "WARNING"
	}
	r.Warnings = append(r.Warnings, detail)
	r.Checks = append(r.Checks, coreapp.PreflightCheck{Key: key, Status: "WARNING", Detail: detail})
}
func redact(value string) string {
	lower := strings.ToLower(value)
	for _, marker := range []string{"password", "token", "secret", "authorization"} {
		if strings.Contains(lower, marker) {
			return "[已隐藏敏感信息]"
		}
	}
	return value
}

// brokerProjectTransport selects only supported host transports; readiness and
// ownership are still checked by the authorized Docker project service.
func brokerProjectTransport(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "direct", "agent":
		return true
	default:
		return false
	}
}
