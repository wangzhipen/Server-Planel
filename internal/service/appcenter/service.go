// Package appcenter implements the V8 Application Center orchestration seam.
// It owns lifecycle policy while delegating execution to the existing V8
// Deployment Engine and Docker service; it never accepts shell or SSH input.
package appcenter

import (
	"context"
	"errors"
	"fmt"
	"regexp"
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
	ResolveUser    func(context.Context, string) (hosts.User, error)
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
	s.operationMu.Lock()
	if s.operations == nil {
		s.operations = map[string]struct{}{}
	}
	if _, busy := s.operations[id]; busy {
		s.operationMu.Unlock()
		return nil, coreapp.ErrConflict
	}
	s.operations[id] = struct{}{}
	if s.operationOwner == "" {
		s.operationOwner = "panel-" + uuid.NewString()
	}
	owner := s.operationOwner
	s.operationMu.Unlock()
	releaseLocal := func() { s.operationMu.Lock(); delete(s.operations, id); s.operationMu.Unlock() }
	if operation != "config-recover" {
		pending, err := s.loadConfigRecovery(ctx, id)
		if err != nil {
			releaseLocal()
			return nil, err
		}
		if pending != nil {
			releaseLocal()
			return nil, coreapp.ErrConflict
		}
	}
	if store, ok := s.Instances.(coreapp.OperationLeaseStore); ok {
		ttl := s.operationTTL
		if ttl <= 0 {
			ttl = 30 * time.Minute
		}
		version, err := store.ClaimOperation(ctx, id, owner, operation, s.now().UTC(), ttl)
		if err != nil {
			releaseLocal()
			return nil, err
		}
		if operation != "config-recover" {
			pending, checkErr := s.loadConfigRecovery(ctx, id)
			if checkErr != nil || pending != nil {
				_ = store.ReleaseOperation(context.WithoutCancel(ctx), id, owner, version)
				releaseLocal()
				if checkErr != nil {
					return nil, checkErr
				}
				return nil, coreapp.ErrConflict
			}
		}
		return func() { defer releaseLocal(); _ = store.ReleaseOperation(context.Background(), id, owner, version) }, nil
	}
	return releaseLocal, nil
}

// The range the broker accepts in a project policy.
const (
	minProjectPort      = 1024
	maxProjectPort      = 65535
	maxProjectCPUMilli  = 2000
	maxProjectMemoryMiB = 1024
)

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
		if journal, recoveryErr := s.loadConfigRecovery(ctx, item.ID); recoveryErr != nil || journal != nil {
			if recoveryErr == nil {
				item, recoveryErr = s.reconcileConfiguration(ctx, actor, item)
			}
			if recoveryErr != nil {
				item.Status = coreapp.InstanceDegraded
				item.Health = coreapp.AppHealth{Status: "unhealthy", Reason: errConfigRecovery.Error()}
			}
			item, err = s.hydrateConfiguration(ctx, item)
			if err != nil {
				return nil, err
			}
			result = append(result, item)
			continue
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
	if journal, err := s.loadConfigRecovery(ctx, item.ID); err != nil {
		return item, err
	} else if journal != nil {
		item, err = s.reconcileConfiguration(ctx, actor, item)
		if err != nil {
			return item, err
		}
		return s.hydrateConfiguration(ctx, item)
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
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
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
