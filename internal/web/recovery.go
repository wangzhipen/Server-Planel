package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	dockerruntime "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/fileops"
	"github.com/dapenginfo/server-panel-v4/internal/healthwatch"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	dockerv8service "github.com/dapenginfo/server-panel-v4/internal/service/docker"
)

// wireRecovery builds the unified recycle bin (log-audit design LA7): a
// recovery point is kept before every delete the panel makes.
func wireRecovery(services *Services) {
	if services.Recovery != nil || services.Database == nil || services.HostExec == nil || services.Hosts == nil {
		return
	}
	svc := &recovery.Service{Store: recovery.NewStore(services.Database), Exec: services.HostExec.RunRoot, Hosts: services.Hosts, Trials: services.Trials}
	if services.Audit != nil {
		svc.Audit = services.Audit
	}
	if credentials := services.Credentials; credentials != nil {
		svc.Seal, svc.Open = credentials.EncryptSecret, credentials.DecryptSecret
	}
	svc.Free = svc.FreeBytes
	if backups := services.BackupCenter; backups != nil {
		svc.LatestBackup = func(ctx context.Context, hostID string) (time.Time, bool) {
			items, err := backups.ListArtifacts(ctx, backupcenter.ArtifactFilter{HostID: hostID, Limit: 1})
			if err != nil || len(items) == 0 || items[0].CreatedAt.IsZero() {
				return time.Time{}, false
			}
			return items[0].CreatedAt, true
		}
	}
	paths := recovery.PathsHandler{Service: svc}
	svc.Register(recovery.KindWebsite, paths)
	svc.Register(recovery.KindNginx, paths)
	svc.Register(recovery.KindUnit, paths)
	svc.Register(recovery.KindCron, cronRestorer{paths: paths, ops: services.Operations})
	svc.Register(recovery.KindFirewall, firewallRestorer{ops: services.Operations})
	svc.Register(recovery.KindFile, recovery.FileHandler{Service: svc})
	svc.Register(recovery.KindAppData, recovery.FileHandler{Service: svc})
	svc.Register(recovery.KindGuard, recovery.GuardHandler{Service: svc})
	svc.Register(recovery.KindVolume, recovery.VolumeHandler{Service: svc})
	svc.Register(recovery.KindSysUser, recovery.SystemUserHandler{Service: svc})
	svc.Register(recovery.KindPanel, panelRestorer{rows: recovery.RowsHandler{DB: services.Database}, accounts: accountRestorer{services: services}, list: listItemRestorer{db: services.Database}, portmap: portMapRestorer{services: services}})
	services.Recovery = svc
	if services.DockerController != nil {
		docker := newDockerV8(*services)
		svc.Register(recovery.KindContainer, containerRestorer{docker: docker})
		svc.Register(recovery.KindCompose, composeRestorer{docker: docker})
		if adapter, ok := services.AppCenter.Docker.(*appCenterDockerAdapter); ok && adapter != nil && adapter.service != nil {
			adapter.service.SetRecovery(dockerRecoveryHook(svc, adapter.service))
		}
	}
	if services.K8s != nil {
		svc.Register(recovery.KindK8s, k8sRestorer{k8s: services.K8s})
		services.K8s.Recovery = k8sRecoveryHook(svc)
	}
	if services.Trials != nil && services.Trials.Registry != nil {
		services.Trials.Registry.Register(recovery.Trialable{Service: svc})
	}
	if services.Operations != nil {
		services.Operations.Guard = operationsGuard(svc, services.Operations)
	}
	if files := services.Files; files != nil && files.Trash != nil {
		book := &fileBook{inner: files.Trash, recovery: svc}
		files.Trash = book
		files.Room = func(ctx context.Context, user hosts.User, username, hostID, path string, size int64) (bool, error) {
			return svc.Room(ctx, user, username, hostID, recovery.KindFile, path, size)
		}
		go book.migrate(context.Background())
	}
	if data, ok := services.AppCenter.Data.(*appCenterDataAdapter); ok && data != nil {
		data.recovery = svc
	}
	go svc.Run(context.Background())
}

// newDockerV8 builds the Docker v8 service with deletion protection.
func newDockerV8(services Services) *dockerv8service.Service {
	service := dockerv8service.NewService(services.DockerController, services.Hosts, services.TaskCenter, services.Audit)
	if services.Recovery != nil {
		service.SetRecovery(dockerRecoveryHook(services.Recovery, service))
	}
	return service
}

// recoveryActor names who deletes, for the point.
func recoveryActor(ctx context.Context, user hosts.User) string {
	if _, name, ok := recovery.ActorFrom(ctx); ok && name != "" {
		return name
	}
	return user.ID
}

func protectWith(ctx context.Context, svc *recovery.Service, user hosts.User, capture recovery.Capture) (func(error), error) {
	ticket, err := svc.Protect(ctx, user, recoveryActor(ctx, user), capture)
	if err != nil {
		return nil, err
	}
	return ticket.Done, nil
}

// --- host operations: websites, cron jobs, firewall rules -----------------

func operationsGuard(svc *recovery.Service, ops *hostoperations.Service) func(context.Context, hosts.User, string, protocol.OperationRequest) (func(error), error) {
	return func(ctx context.Context, user hosts.User, hostID string, request protocol.OperationRequest) (func(error), error) {
		area := strings.ToLower(strings.TrimSpace(request.Area))
		capture := recovery.Capture{HostID: hostID, Storage: recovery.StoragePanel}
		switch area {
		case "website":
			domain := strings.ToLower(strings.TrimSpace(request.Domain))
			capture.Kind, capture.Object = recovery.KindWebsite, domain
			capture.Take = func(ctx context.Context) (recovery.Taken, error) {
				taken, err := svc.SnapshotPaths(ctx, user, hostID, hostoperations.WebsitePaths(domain))
				if err == nil {
					taken.Meta["after"], taken.Meta["service"] = "nginx", "nginx"
				}
				return taken, err
			}
		case "cron":
			name := strings.TrimSpace(request.Name)
			capture.Kind, capture.Object = recovery.KindCron, name
			if strings.EqualFold(strings.TrimSpace(request.Scope), "system") {
				capture.Take = func(ctx context.Context) (recovery.Taken, error) {
					taken, err := svc.SnapshotPaths(ctx, user, hostID, []string{hostoperations.CronPath(name)})
					if err == nil {
						taken.Meta["scope"] = "system"
					}
					return taken, err
				}
			} else {
				capture.Take = func(ctx context.Context) (recovery.Taken, error) {
					return userCronSnapshot(ctx, ops, user, hostID, name)
				}
			}
		case "firewall":
			name := strings.TrimSpace(request.Name)
			capture.Kind, capture.Object = recovery.KindFirewall, name
			capture.Take = func(ctx context.Context) (recovery.Taken, error) {
				result, err := ops.Run(ctx, user, hostID, protocol.OperationRequest{Area: "firewall", Action: "status"})
				if err != nil {
					return recovery.Taken{}, err
				}
				data, _ := json.Marshal(map[string]string{"rule": name, "status": result.Output})
				return recovery.Taken{Payload: data, Size: int64(len(data)), Manifest: recovery.Manifest{Items: 1}, Meta: map[string]string{"rule": name}}, nil
			}
		default:
			return func(error) {}, nil
		}
		return protectWith(ctx, svc, user, capture)
	}
}

// cronEntry finds the line a panel cron job is on (enabled or disabled).
func cronEntry(crontab, name string) (string, bool) {
	marker := "# panel:" + name
	for _, line := range strings.Split(crontab, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasSuffix(strings.TrimSuffix(line, " disabled"), marker) {
			return line, true
		}
	}
	return "", false
}

// parseCronEntry splits a panel crontab line into schedule and command.
func parseCronEntry(line, name string) (schedule, command string, disabled bool, err error) {
	text := strings.TrimSpace(line)
	if strings.HasPrefix(text, "# ") && strings.HasSuffix(text, " disabled") {
		disabled, text = true, strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(text, "# "), " disabled"))
	}
	index := strings.LastIndex(text, " # panel:"+name)
	if index < 0 {
		return "", "", false, errors.New("the kept cron line has no panel marker")
	}
	body := strings.TrimSpace(text[:index])
	fields := strings.Fields(body)
	count := 5
	if len(fields) > 0 && strings.HasPrefix(fields[0], "@") {
		count = 1
	}
	if len(fields) <= count {
		return "", "", false, errors.New("the kept cron line is damaged")
	}
	rest := body
	for i := 0; i < count; i++ {
		rest = strings.TrimLeft(rest, " \t")
		if cut := strings.IndexAny(rest, " \t"); cut >= 0 {
			rest = rest[cut:]
		}
	}
	return strings.Join(fields[:count], " "), strings.ReplaceAll(strings.TrimSpace(rest), `\%`, "%"), disabled, nil
}

func userCronSnapshot(ctx context.Context, ops *hostoperations.Service, user hosts.User, hostID, name string) (recovery.Taken, error) {
	result, err := ops.Run(ctx, user, hostID, protocol.OperationRequest{Area: "cron", Action: "list", Scope: "user"})
	if err != nil {
		return recovery.Taken{}, err
	}
	line, ok := cronEntry(result.Output, name)
	if !ok {
		return recovery.Taken{}, recovery.ErrNothing
	}
	data, _ := json.Marshal(map[string]string{"line": line})
	return recovery.Taken{Payload: data, Size: int64(len(data)), Manifest: recovery.Manifest{Items: 1}, Meta: map[string]string{"scope": "user", "name": name}}, nil
}

// cronRestorer: system jobs are files (PathsHandler); user jobs are lines
// of the crontab, put back through the cron operation.
type cronRestorer struct {
	paths recovery.PathsHandler
	ops   *hostoperations.Service
}

func (h cronRestorer) line(point recovery.Point, payload []byte) (string, error) {
	var kept struct {
		Line string `json:"line"`
	}
	if json.Unmarshal(payload, &kept) != nil || kept.Line == "" {
		return "", recovery.ErrGone
	}
	return kept.Line, nil
}

func (h cronRestorer) Preview(ctx context.Context, user hosts.User, point recovery.Point, payload []byte) (recovery.Preview, error) {
	if point.Meta["scope"] != "user" {
		return h.paths.Preview(ctx, user, point, payload)
	}
	line, err := h.line(point, payload)
	if err != nil {
		return recovery.Preview{}, err
	}
	if h.ops == nil {
		return recovery.Preview{}, recovery.ErrUnavailable
	}
	result, err := h.ops.Run(ctx, user, point.HostID, protocol.OperationRequest{Area: "cron", Action: "list", Scope: "user"})
	if err != nil {
		return recovery.Preview{}, err
	}
	preview := recovery.Preview{Modes: []string{recovery.ModeAuto}, Diff: "+ " + line}
	state := "missing"
	if current, ok := cronEntry(result.Output, point.Object); ok {
		state = "exists"
		preview.Conflicts++
		preview.Diff = "- " + current + "\n+ " + line
	}
	preview.Items = []recovery.PreviewItem{{Name: point.Object, State: state, Detail: line}}
	return preview, nil
}

func (h cronRestorer) Restore(ctx context.Context, user hosts.User, point *recovery.Point, payload []byte, options recovery.Options) (recovery.Restoration, error) {
	if point.Meta["scope"] != "user" {
		return h.paths.Restore(ctx, user, point, payload, options)
	}
	line, err := h.line(*point, payload)
	if err != nil {
		return recovery.Restoration{}, err
	}
	schedule, command, disabled, err := parseCronEntry(line, point.Object)
	if err != nil {
		return recovery.Restoration{}, err
	}
	if h.ops == nil {
		return recovery.Restoration{}, recovery.ErrUnavailable
	}
	current, err := h.ops.Run(ctx, user, point.HostID, protocol.OperationRequest{Area: "cron", Action: "list", Scope: "user"})
	if err != nil {
		return recovery.Restoration{}, err
	}
	if _, exists := cronEntry(current.Output, point.Object); exists {
		return recovery.Restoration{}, fmt.Errorf("%w: a cron job named %s exists again; delete or rename it first", recovery.ErrInvalid, point.Object)
	}
	if _, err := h.ops.Run(ctx, user, point.HostID, protocol.OperationRequest{Area: "cron", Action: "create", Scope: "user", Name: point.Object, Schedule: schedule, Command: command, Confirm: true}); err != nil {
		return recovery.Restoration{}, err
	}
	restoration := recovery.Restoration{Mode: recovery.ModeAuto, Target: point.Object, Undo: map[string]string{"name": point.Object}}
	if disabled {
		if _, err := h.ops.Run(ctx, user, point.HostID, protocol.OperationRequest{Area: "cron", Action: "disable", Scope: "user", Name: point.Object, Confirm: true}); err != nil {
			_ = h.Revert(context.WithoutCancel(ctx), user, point, restoration)
			return recovery.Restoration{}, err
		}
	}
	after, err := h.ops.Run(ctx, user, point.HostID, protocol.OperationRequest{Area: "cron", Action: "list", Scope: "user"})
	if err == nil {
		got, ok := cronEntry(after.Output, point.Object)
		restoration.Verified = ok && got == line
		restoration.Detail = "crontab line " + map[bool]string{true: "matches", false: "differs"}[restoration.Verified]
	}
	return restoration, nil
}

func (h cronRestorer) Revert(ctx context.Context, user hosts.User, point *recovery.Point, restoration recovery.Restoration) error {
	if point.Meta["scope"] != "user" {
		return h.paths.Revert(ctx, user, point, restoration)
	}
	if h.ops == nil {
		return recovery.ErrUnavailable
	}
	_, err := h.ops.Run(recovery.WithoutProtection(ctx), user, point.HostID, protocol.OperationRequest{Area: "cron", Action: "delete", Scope: "user", Name: point.Object, Confirm: true})
	return err
}

func (h cronRestorer) Discard(context.Context, recovery.Point) error { return nil }

// firewallRestorer reopens a closed port rule.
type firewallRestorer struct{ ops *hostoperations.Service }

func (h firewallRestorer) Preview(ctx context.Context, user hosts.User, point recovery.Point, payload []byte) (recovery.Preview, error) {
	var kept map[string]string
	_ = json.Unmarshal(payload, &kept)
	return recovery.Preview{Modes: []string{recovery.ModeAuto}, Items: []recovery.PreviewItem{{Name: point.Object, State: "missing", Detail: "open again"}}, Diff: strings.TrimSpace(kept["status"])}, nil
}

func (h firewallRestorer) Restore(ctx context.Context, user hosts.User, point *recovery.Point, _ []byte, _ recovery.Options) (recovery.Restoration, error) {
	if h.ops == nil {
		return recovery.Restoration{}, recovery.ErrUnavailable
	}
	if _, err := h.ops.Run(ctx, user, point.HostID, protocol.OperationRequest{Area: "firewall", Action: "open", Name: point.Object, Confirm: true}); err != nil {
		return recovery.Restoration{}, err
	}
	return recovery.Restoration{Mode: recovery.ModeAuto, Target: point.Object, Verified: true, Detail: "the rule is open again", Undo: map[string]string{"rule": point.Object}}, nil
}

func (h firewallRestorer) Revert(ctx context.Context, user hosts.User, point *recovery.Point, _ recovery.Restoration) error {
	if h.ops == nil {
		return recovery.ErrUnavailable
	}
	_, err := h.ops.Run(recovery.WithoutProtection(ctx), user, point.HostID, protocol.OperationRequest{Area: "firewall", Action: "close", Name: point.Object, Confirm: true})
	return err
}

func (h firewallRestorer) Discard(context.Context, recovery.Point) error { return nil }

// --- Docker: containers and Compose projects ------------------------------

type inspectedContainer struct {
	Name   string `json:"Name"`
	Config struct {
		Image  string            `json:"Image"`
		Env    []string          `json:"Env"`
		Cmd    []string          `json:"Cmd"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		Binds         []string `json:"Binds"`
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
		PortBindings map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"PortBindings"`
		NanoCpus int64 `json:"NanoCpus"`
		Memory   int64 `json:"Memory"`
	} `json:"HostConfig"`
}

func parseInspect(output string) (inspectedContainer, error) {
	text := strings.TrimSpace(output)
	var one inspectedContainer
	if strings.HasPrefix(text, "[") {
		var list []inspectedContainer
		if err := json.Unmarshal([]byte(text), &list); err != nil || len(list) == 0 {
			return one, errors.New("the container could not be read")
		}
		one = list[0]
	} else if err := json.Unmarshal([]byte(text), &one); err != nil {
		return one, errors.New("the container could not be read")
	}
	if one.Config.Image == "" {
		return one, errors.New("the container could not be read")
	}
	one.Name = strings.TrimPrefix(one.Name, "/")
	return one, nil
}

// createProfile turns an inspected container into the custom create
// profile that makes it again.
func createProfile(container inspectedContainer) protocol.DockerRequest {
	request := protocol.DockerRequest{Action: "create", CommandProfile: dockerruntime.CustomCommandProfile, ContainerName: container.Name, ImageRef: container.Config.Image,
		Env: container.Config.Env, Binds: container.HostConfig.Binds, RestartPolicy: container.HostConfig.RestartPolicy.Name, Command: container.Config.Cmd, Confirm: true}
	if request.RestartPolicy == "no" {
		request.RestartPolicy = ""
	}
	if container.HostConfig.NanoCpus > 0 {
		request.CPUMilli = int(container.HostConfig.NanoCpus / 1_000_000)
	}
	if container.HostConfig.Memory > 0 {
		request.MemoryMiB = int(container.HostConfig.Memory >> 20)
	}
	seen := map[string]bool{}
	keys := make([]string, 0, len(container.HostConfig.PortBindings))
	for key := range container.HostConfig.PortBindings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, port := range keys {
		for _, binding := range container.HostConfig.PortBindings[port] {
			if binding.HostPort == "" {
				continue
			}
			mapping := binding.HostPort + ":" + port
			if ip := binding.HostIP; ip != "" && ip != "0.0.0.0" && ip != "::" {
				mapping = ip + ":" + mapping
			}
			if !seen[mapping] && !(binding.HostIP == "::" && seen[binding.HostPort+":"+port]) {
				seen[mapping] = true
				request.Ports = append(request.Ports, mapping)
			}
		}
	}
	return request
}

func dockerRecoveryHook(svc *recovery.Service, docker *dockerv8service.Service) dockerv8service.RecoveryHook {
	return func(ctx context.Context, actor hosts.User, hostID string, request protocol.DockerRequest) (func(error), error) {
		capture := recovery.Capture{HostID: hostID, Storage: recovery.StoragePanel}
		switch strings.ToLower(strings.TrimSpace(request.Action)) {
		case "remove":
			id := strings.TrimSpace(request.ContainerID)
			capture.Kind, capture.Object = recovery.KindContainer, id
			capture.Take = func(ctx context.Context) (recovery.Taken, error) {
				response, err := docker.Action(ctx, actor, hostID, protocol.DockerRequest{Action: dockerruntime.RecoveryInspectAction, ContainerID: id})
				if err != nil {
					return recovery.Taken{}, err
				}
				if !response.Success {
					if strings.Contains(strings.ToLower(response.Error), "no such") {
						return recovery.Taken{}, recovery.ErrNothing
					}
					return recovery.Taken{}, errors.New(firstNonEmpty(response.Error, "the container could not be read"))
				}
				container, err := parseInspect(response.Output)
				if err != nil {
					return recovery.Taken{}, err
				}
				data, _ := json.Marshal(createProfile(container))
				return recovery.Taken{Payload: data, Size: int64(len(data)), Manifest: recovery.Manifest{Items: 1}, Meta: map[string]string{"container": container.Name, "image": container.Config.Image, "label": container.Name}}, nil
			}
		case "project_delete", "project_uninstall":
			name := strings.TrimSpace(request.ProjectName)
			capture.Kind, capture.Object = recovery.KindCompose, name
			capture.Take = func(ctx context.Context) (recovery.Taken, error) {
				response, err := docker.Action(ctx, actor, hostID, protocol.DockerRequest{Action: "project_read", ProjectName: name})
				if err != nil {
					return recovery.Taken{}, err
				}
				if !response.Success {
					return recovery.Taken{}, errors.New(firstNonEmpty(response.Error, "the project could not be read"))
				}
				var stored composeProject
				if json.Unmarshal([]byte(response.Output), &stored) != nil || strings.TrimSpace(stored.ComposeContent) == "" {
					return recovery.Taken{}, errors.New("the project could not be read")
				}
				data, _ := json.Marshal(stored)
				meta := map[string]string{"project": name}
				if request.DeleteData {
					meta["dataDeleted"] = "true"
				}
				return recovery.Taken{Payload: data, Size: int64(len(data)), Manifest: recovery.Manifest{Items: 1 + len(stored.ProjectFiles)}, Meta: meta}, nil
			}
		default:
			return func(error) {}, nil
		}
		return protectWith(ctx, svc, actor, capture)
	}
}

type composeProject struct {
	ComposeContent string            `json:"composeContent"`
	ProjectFiles   map[string]string `json:"projectFiles,omitempty"`
}

func suffixStamp(at time.Time) string { return at.UTC().Format("20060102-1504") }

type containerRestorer struct{ docker *dockerv8service.Service }

// exists says whether a container with this name is on the host. It reads
// the host's container list: an Agent host refuses inspect by name (only a
// listed container ID is accepted), so asking by name answered "missing"
// there every time and a restore could collide with a container of the
// same name. inspect stays as the fallback when the list cannot be read.
func (h containerRestorer) exists(ctx context.Context, user hosts.User, hostID, name string) bool {
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	if snapshot, err := h.docker.Snapshot(ctx, user, hostID); err == nil {
		for _, item := range snapshot.Containers {
			if strings.TrimPrefix(item.Name, "/") == name {
				return true
			}
		}
		return false
	}
	response, err := h.docker.Action(ctx, user, hostID, protocol.DockerRequest{Action: "inspect", ContainerID: name})
	return err == nil && response.Success
}

func (h containerRestorer) Preview(ctx context.Context, user hosts.User, point recovery.Point, payload []byte) (recovery.Preview, error) {
	var request protocol.DockerRequest
	if json.Unmarshal(payload, &request) != nil || request.ContainerName == "" {
		return recovery.Preview{}, recovery.ErrGone
	}
	preview := recovery.Preview{Modes: []string{recovery.ModeAuto}, Notes: []string{"container_layer"}}
	state := "missing"
	if h.exists(ctx, user, point.HostID, request.ContainerName) {
		state = "exists"
		preview.Conflicts++
		preview.NewName = request.ContainerName + "-restored-" + suffixStamp(time.Now())
		preview.Notes = append(preview.Notes, "ports_dropped")
	}
	preview.Items = []recovery.PreviewItem{{Name: request.ContainerName, State: state, Detail: request.ImageRef}}
	data, _ := json.MarshalIndent(map[string]any{"image": request.ImageRef, "ports": request.Ports, "binds": request.Binds, "restart": request.RestartPolicy, "command": request.Command, "env": len(request.Env)}, "", "  ")
	preview.Diff = string(data)
	return preview, nil
}

func (h containerRestorer) Restore(ctx context.Context, user hosts.User, point *recovery.Point, payload []byte, options recovery.Options) (recovery.Restoration, error) {
	var request protocol.DockerRequest
	if json.Unmarshal(payload, &request) != nil || request.ContainerName == "" {
		return recovery.Restoration{}, recovery.ErrGone
	}
	restoration := recovery.Restoration{Mode: recovery.ModeAuto}
	if h.exists(ctx, user, point.HostID, request.ContainerName) {
		request.ContainerName = firstNonEmpty(strings.TrimSpace(options.Name), request.ContainerName+"-restored-"+suffixStamp(time.Now()))
		request.Ports = nil
		restoration.Mode = recovery.ModeSide
	}
	response, err := h.docker.Action(ctx, user, point.HostID, request)
	if err != nil {
		return recovery.Restoration{}, err
	}
	if !response.Success {
		return recovery.Restoration{}, errors.New(firstNonEmpty(response.Error, "the container could not be created"))
	}
	restoration.Target = request.ContainerName
	restoration.Undo = map[string]string{"container": request.ContainerName}
	restoration.Verified = h.exists(ctx, user, point.HostID, request.ContainerName)
	restoration.Detail = "container created from " + request.ImageRef
	return restoration, nil
}

func (h containerRestorer) Revert(ctx context.Context, user hosts.User, point *recovery.Point, restoration recovery.Restoration) error {
	name := restoration.Undo["container"]
	if name == "" {
		return nil
	}
	response, err := h.docker.Action(recovery.WithoutProtection(ctx), user, point.HostID, protocol.DockerRequest{Action: "remove", ContainerID: name, Confirm: true})
	if err == nil && !response.Success {
		err = errors.New(firstNonEmpty(response.Error, "the container could not be removed"))
	}
	return err
}

func (h containerRestorer) Discard(context.Context, recovery.Point) error { return nil }

func (h containerRestorer) Signals(recovery.Point) []healthwatch.Signal {
	return []healthwatch.Signal{healthwatch.ServiceActive("docker")}
}

type composeRestorer struct{ docker *dockerv8service.Service }

func (h composeRestorer) read(ctx context.Context, user hosts.User, hostID, name string) (composeProject, bool) {
	response, err := h.docker.Action(ctx, user, hostID, protocol.DockerRequest{Action: "project_read", ProjectName: name})
	if err != nil || !response.Success {
		return composeProject{}, false
	}
	var stored composeProject
	if json.Unmarshal([]byte(response.Output), &stored) != nil || strings.TrimSpace(stored.ComposeContent) == "" {
		return composeProject{}, false
	}
	return stored, true
}

// sideProject names a restored copy within the project-name rules.
func sideProject(name string, at time.Time) string {
	suffix := "-r" + at.UTC().Format("0102150405")
	if len(name)+len(suffix) > 32 {
		name = strings.TrimRight(name[:32-len(suffix)], "-")
	}
	return name + suffix
}

func (h composeRestorer) Preview(ctx context.Context, user hosts.User, point recovery.Point, payload []byte) (recovery.Preview, error) {
	var kept composeProject
	if json.Unmarshal(payload, &kept) != nil || kept.ComposeContent == "" {
		return recovery.Preview{}, recovery.ErrGone
	}
	preview := recovery.Preview{Modes: []string{recovery.ModeAuto}, Diff: kept.ComposeContent}
	if point.Meta["dataDeleted"] == "true" {
		preview.Notes = append(preview.Notes, "data_not_kept")
	}
	state := "missing"
	if current, ok := h.read(ctx, user, point.HostID, point.Object); ok {
		state = "exists"
		preview.Conflicts++
		preview.NewName = sideProject(point.Object, time.Now())
		if current.ComposeContent == kept.ComposeContent {
			state = "same"
		}
	}
	preview.Items = append(preview.Items, recovery.PreviewItem{Name: point.Object, State: state, Detail: fmt.Sprintf("compose file and %d project files", len(kept.ProjectFiles))})
	return preview, nil
}

func (h composeRestorer) Restore(ctx context.Context, user hosts.User, point *recovery.Point, payload []byte, options recovery.Options) (recovery.Restoration, error) {
	var kept composeProject
	if json.Unmarshal(payload, &kept) != nil || kept.ComposeContent == "" {
		return recovery.Restoration{}, recovery.ErrGone
	}
	name, mode := point.Object, recovery.ModeAuto
	if _, exists := h.read(ctx, user, point.HostID, name); exists {
		name, mode = firstNonEmpty(strings.TrimSpace(options.Name), sideProject(point.Object, time.Now())), recovery.ModeSide
	}
	save := protocol.DockerRequest{Action: "project_save", ProjectName: name, ComposeContent: kept.ComposeContent, ProjectFiles: kept.ProjectFiles, Confirm: true}
	if response, err := h.docker.Action(ctx, user, point.HostID, save); err != nil || !response.Success {
		return recovery.Restoration{}, errors.New(firstNonEmpty(errText(err), response.Error, "the project could not be saved"))
	}
	restoration := recovery.Restoration{Mode: mode, Target: name, Undo: map[string]string{"project": name}}
	if response, err := h.docker.Action(ctx, user, point.HostID, protocol.DockerRequest{Action: "project_up", ProjectName: name, Confirm: true}); err != nil || !response.Success {
		_ = h.Revert(context.WithoutCancel(ctx), user, point, restoration)
		return recovery.Restoration{}, errors.New(firstNonEmpty(errText(err), response.Error, "the project could not be started"))
	}
	stored, ok := h.read(ctx, user, point.HostID, name)
	restoration.Verified = ok && stored.ComposeContent == kept.ComposeContent && len(stored.ProjectFiles) == len(kept.ProjectFiles)
	restoration.Detail = fmt.Sprintf("compose file and %d project files", len(stored.ProjectFiles))
	return restoration, nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (h composeRestorer) Revert(ctx context.Context, user hosts.User, point *recovery.Point, restoration recovery.Restoration) error {
	name := restoration.Undo["project"]
	if name == "" {
		return nil
	}
	response, err := h.docker.Action(recovery.WithoutProtection(ctx), user, point.HostID, protocol.DockerRequest{Action: "project_delete", ProjectName: name, Confirm: true})
	if err == nil && !response.Success {
		err = errors.New(firstNonEmpty(response.Error, "the project could not be removed"))
	}
	return err
}

func (h composeRestorer) Discard(context.Context, recovery.Point) error { return nil }

func (h composeRestorer) Signals(recovery.Point) []healthwatch.Signal {
	return []healthwatch.Signal{healthwatch.ServiceActive("docker")}
}

// --- Kubernetes -----------------------------------------------------------

func k8sRecoveryHook(svc *recovery.Service) k8s.RecoveryHook {
	return func(ctx context.Context, user hosts.User, cluster k8s.Cluster, label string, objects []map[string]any) (func(error), error) {
		capture := recovery.Capture{ClusterID: cluster.ID, Kind: recovery.KindK8s, Object: label, Label: cluster.Name + ": " + label, Storage: recovery.StoragePanel,
			Take: func(context.Context) (recovery.Taken, error) {
				if len(objects) == 0 {
					return recovery.Taken{}, errors.New("the objects could not be exported")
				}
				data, err := json.Marshal(objects)
				if err != nil {
					return recovery.Taken{}, err
				}
				return recovery.Taken{Payload: data, Size: int64(len(data)), Manifest: recovery.Manifest{Items: len(objects)}, Meta: map[string]string{"cluster": cluster.Name}}, nil
			}}
		return protectWith(ctx, svc, user, capture)
	}
}

type k8sRestorer struct{ k8s *k8s.Service }

func k8sObjects(payload []byte) ([]map[string]any, error) {
	var objects []map[string]any
	if json.Unmarshal(payload, &objects) != nil || len(objects) == 0 {
		return nil, recovery.ErrGone
	}
	return objects, nil
}

func (h k8sRestorer) Preview(ctx context.Context, user hosts.User, point recovery.Point, payload []byte) (recovery.Preview, error) {
	objects, err := k8sObjects(payload)
	if err != nil {
		return recovery.Preview{}, err
	}
	states, err := h.k8s.RecoveryState(ctx, user, point.ClusterID, objects)
	if err != nil {
		return recovery.Preview{}, err
	}
	preview := recovery.Preview{Modes: []string{recovery.ModeAuto}, Notes: []string{"k8s_existing_kept"}}
	for _, object := range objects {
		key := k8s.RecoveryKey(object)
		state := firstNonEmpty(states[key], "missing")
		if state == "exists" {
			preview.Conflicts++
		}
		preview.Items = append(preview.Items, recovery.PreviewItem{Name: key, State: state})
	}
	return preview, nil
}

func (h k8sRestorer) Restore(ctx context.Context, user hosts.User, point *recovery.Point, payload []byte, _ recovery.Options) (recovery.Restoration, error) {
	objects, err := k8sObjects(payload)
	if err != nil {
		return recovery.Restoration{}, err
	}
	states, err := h.k8s.RecoveryState(ctx, user, point.ClusterID, objects)
	if err != nil {
		return recovery.Restoration{}, err
	}
	missing, keys := []map[string]any{}, []string{}
	for _, object := range objects {
		if states[k8s.RecoveryKey(object)] != "exists" {
			missing = append(missing, object)
			keys = append(keys, k8s.RecoveryKey(object))
		}
	}
	if len(missing) == 0 {
		return recovery.Restoration{}, fmt.Errorf("%w: every object exists again", recovery.ErrInvalid)
	}
	if _, err := h.k8s.RestoreObjects(ctx, user, point.ClusterID, missing); err != nil {
		return recovery.Restoration{}, err
	}
	restoration := recovery.Restoration{Mode: recovery.ModeAuto, Target: point.Label, Undo: map[string]string{"keys": strings.Join(keys, "\n"), "objects": k8sIdentities(missing)}}
	after, err := h.k8s.RecoveryState(ctx, user, point.ClusterID, missing)
	back := 0
	if err == nil {
		for _, key := range keys {
			if after[key] == "exists" {
				back++
			}
		}
	}
	restoration.Verified = back == len(keys)
	restoration.Detail = fmt.Sprintf("%d of %d objects back", back, len(keys))
	return restoration, nil
}

func (h k8sRestorer) Revert(ctx context.Context, user hosts.User, point *recovery.Point, restoration recovery.Restoration) error {
	// Revert does not get the payload: the restore kept the identities of
	// what it created.
	var objects []map[string]any
	if json.Unmarshal([]byte(restoration.Undo["objects"]), &objects) != nil || len(objects) == 0 {
		return recovery.ErrGone
	}
	return h.k8s.RemoveRestored(ctx, user, point.ClusterID, strings.Split(restoration.Undo["keys"], "\n"), objects)
}

func (h k8sRestorer) Discard(context.Context, recovery.Point) error { return nil }

// k8sIdentities keeps only what names an object.
func k8sIdentities(objects []map[string]any) string {
	out := make([]map[string]any, 0, len(objects))
	for _, object := range objects {
		metadata, _ := object["metadata"].(map[string]any)
		identity := map[string]any{"apiVersion": object["apiVersion"], "kind": object["kind"], "metadata": map[string]any{"name": metadata["name"]}}
		if namespace, ok := metadata["namespace"]; ok {
			identity["metadata"].(map[string]any)["namespace"] = namespace
		}
		out = append(out, identity)
	}
	data, _ := json.Marshal(out)
	return string(data)
}

// --- system users and service units (route guards) ------------------------

// --- panel objects --------------------------------------------------------

type panelRestorer struct {
	rows     recovery.RowsHandler
	accounts accountRestorer
	list     listItemRestorer
	portmap  portMapRestorer
}

func (h panelRestorer) pick(point recovery.Point) recovery.Handler {
	if point.Meta["type"] == "account" {
		return h.accounts
	}
	if point.Meta["list"] == "true" {
		return h.list
	}
	if point.Meta["portmap"] == "true" {
		return h.portmap
	}
	return h.rows
}

func (h panelRestorer) Preview(ctx context.Context, user hosts.User, point recovery.Point, payload []byte) (recovery.Preview, error) {
	return h.pick(point).Preview(ctx, user, point, payload)
}

func (h panelRestorer) Restore(ctx context.Context, user hosts.User, point *recovery.Point, payload []byte, options recovery.Options) (recovery.Restoration, error) {
	return h.pick(*point).Restore(ctx, user, point, payload, options)
}

func (h panelRestorer) Revert(ctx context.Context, user hosts.User, point *recovery.Point, restoration recovery.Restoration) error {
	return h.pick(*point).Revert(ctx, user, point, restoration)
}

func (h panelRestorer) Discard(context.Context, recovery.Point) error { return nil }

// accountRestorer brings back a deleted panel account: accounts are soft
// deleted, so the restore clears the deletion mark.
type accountRestorer struct{ services *Services }

func (h accountRestorer) active(ctx context.Context, id string) (bool, error) {
	var deleted any
	if err := h.services.Database.QueryRowContext(ctx, `SELECT deleted_at FROM users WHERE id=?`, id).Scan(&deleted); err != nil {
		return false, recovery.ErrGone
	}
	switch value := deleted.(type) {
	case nil:
		return true, nil
	case string:
		return value == "", nil
	case []byte:
		return len(value) == 0, nil
	}
	return false, nil
}

func (h accountRestorer) Preview(ctx context.Context, _ hosts.User, point recovery.Point, _ []byte) (recovery.Preview, error) {
	active, err := h.active(ctx, point.Object)
	if err != nil {
		return recovery.Preview{}, err
	}
	state := "missing"
	if active {
		state = "exists"
	}
	return recovery.Preview{Modes: []string{recovery.ModeAuto}, Notes: []string{"account_sessions"}, Items: []recovery.PreviewItem{{Name: point.Label, State: state}}}, nil
}

func (h accountRestorer) Restore(ctx context.Context, _ hosts.User, point *recovery.Point, _ []byte, _ recovery.Options) (recovery.Restoration, error) {
	active, err := h.active(ctx, point.Object)
	if err != nil {
		return recovery.Restoration{}, err
	}
	if active {
		return recovery.Restoration{}, fmt.Errorf("%w: the account is not deleted", recovery.ErrInvalid)
	}
	enabled := point.Meta["enabled"] != "false"
	// PostgreSQL marks a live account with NULL, SQLite with ''.
	if _, err := h.services.Database.ExecContext(ctx, `UPDATE users SET deleted_at=NULL, enabled=? WHERE id=?`, enabled, point.Object); err != nil {
		if _, err := h.services.Database.ExecContext(ctx, `UPDATE users SET deleted_at='', enabled=? WHERE id=?`, enabled, point.Object); err != nil {
			return recovery.Restoration{}, err
		}
	}
	active, _ = h.active(ctx, point.Object)
	return recovery.Restoration{Mode: recovery.ModeAuto, Target: point.Label, Verified: active, Detail: "account active again", Undo: map[string]string{"account": point.Object}}, nil
}

func (h accountRestorer) Revert(ctx context.Context, _ hosts.User, point *recovery.Point, _ recovery.Restoration) error {
	_, err := h.services.Database.ExecContext(ctx, `UPDATE users SET deleted_at=?, enabled=? WHERE id=?`, time.Now().UTC().Format(time.RFC3339Nano), false, point.Object)
	return err
}

func (h accountRestorer) Discard(context.Context, recovery.Point) error { return nil }

// --- file recycle bin -----------------------------------------------------

// fileBook keeps the file recycle bin's rows and makes each one a recovery
// point with the same id, so both views show the same entries.
type fileBook struct {
	inner    fileops.Book
	recovery *recovery.Service
}

func (b *fileBook) point(ctx context.Context, item fileops.TrashItem) (recovery.Point, error) {
	user := hosts.User{ID: firstNonEmpty(item.UserID, "system"), Role: "admin"}
	manifest, _ := b.recovery.ItemManifest(ctx, user, item.HostID, item.TrashPath)
	if manifest.Bytes == 0 {
		manifest.Bytes = item.Size
	}
	point := recovery.Point{ID: item.ID, HostID: item.HostID, Kind: recovery.KindFile, Object: item.Original, Label: item.Original, Storage: recovery.StorageHost,
		Location: item.TrashPath, Size: item.Size, Manifest: manifest, Meta: map[string]string{"original": item.Original}, CreatedAt: item.DeletedAt}
	if kind, ok := ctx.Value(trashKindKey{}).(recovery.Kind); ok {
		point.Kind = kind
	}
	return b.recovery.Keep(ctx, user, item.Username, point)
}

type trashKindKey struct{}

func (b *fileBook) Add(ctx context.Context, item fileops.TrashItem) error {
	if item.Unprotected {
		return nil
	}
	if _, err := b.point(ctx, item); err != nil {
		return err
	}
	if err := b.inner.Add(ctx, item); err != nil {
		_ = b.recovery.Store.Delete(context.WithoutCancel(ctx), item.ID)
		return err
	}
	return nil
}

// List shows the rows whose point is still kept; rows whose point was
// restored or purged from the recycle bin page are dropped here.
func (b *fileBook) List(ctx context.Context, hostID string) ([]fileops.TrashItem, error) {
	items, err := b.inner.List(ctx, hostID)
	if err != nil {
		return nil, err
	}
	out := items[:0]
	for _, item := range items {
		point, err := b.recovery.Store.Get(ctx, item.ID)
		if errors.Is(err, recovery.ErrNotFound) || err == nil && point.State != recovery.StateKept {
			if point.State != recovery.StateRestored {
				_ = b.inner.Remove(ctx, item.ID)
			}
			continue
		}
		item.RecoveryPointID = item.ID
		out = append(out, item)
	}
	return out, nil
}

func (b *fileBook) Get(ctx context.Context, hostID, id string) (fileops.TrashItem, error) {
	item, err := b.inner.Get(ctx, hostID, id)
	if err != nil {
		return item, err
	}
	if point, err := b.recovery.Store.Get(ctx, id); err == nil && point.State != recovery.StateKept {
		return fileops.TrashItem{}, fileops.ErrNotFound
	}
	item.RecoveryPointID = item.ID
	return item, nil
}

// Remove: the file recycle bin restored or purged the entry itself.
func (b *fileBook) Remove(ctx context.Context, id string) error {
	_ = b.recovery.Store.Delete(ctx, id)
	return b.inner.Remove(ctx, id)
}

// migrate makes points of rows recorded before the unified recycle bin.
func (b *fileBook) migrate(ctx context.Context) {
	items, err := b.inner.List(ctx, "")
	if err != nil {
		return
	}
	made := 0
	for _, item := range items {
		if _, err := b.recovery.Store.Get(ctx, item.ID); !errors.Is(err, recovery.ErrNotFound) {
			continue
		}
		if _, err := b.point(ctx, item); err == nil {
			made++
		}
	}
	if made > 0 {
		log.Printf("recycle bin: %d earlier entries became recovery points", made)
	}
}

// --- app uninstall data ---------------------------------------------------

// trashAppData moves an app's data folder into the recycle bin (as root:
// app data is often owned by the container's user) instead of removing it.
// handled is false when no point could be kept and the caller removes it.
func trashAppData(ctx context.Context, svc *recovery.Service, actor hosts.User, hostID, path string) (handled bool, err error) {
	username := recoveryActor(ctx, actor)
	estimate := svc.SizeOf(ctx, actor, hostID, []string{path})
	skip, err := svc.Room(ctx, actor, username, hostID, recovery.KindAppData, path, estimate)
	if err != nil {
		return true, err
	}
	if skip {
		return false, nil
	}
	id := fmt.Sprintf("app%d", time.Now().UnixNano())
	result, err := svc.Exec(ctx, actor, hostID, fileops.TrashCommand(path, id), 30*time.Minute)
	if err != nil || result.ExitCode != 0 {
		if result.ExitCode == 2 {
			return true, nil // not there: nothing to remove
		}
		return false, nil
	}
	isDir, size, trashPath, err := fileops.ParseTrash(result.Output)
	if err != nil {
		return false, nil
	}
	if estimate > 0 {
		size = estimate
	}
	manifest, _ := svc.ItemManifest(ctx, actor, hostID, trashPath)
	_, err = svc.Keep(ctx, actor, username, recovery.Point{HostID: hostID, Kind: recovery.KindAppData, Object: path, Label: path, Storage: recovery.StorageHost,
		Location: trashPath, Size: size, Manifest: manifest, Meta: map[string]string{"original": path, "dir": fmt.Sprint(isDir)}})
	if err != nil {
		log.Printf("recovery: app data %s on %s moved to %s but not recorded: %v", path, hostID, trashPath, err)
	}
	return true, nil
}
