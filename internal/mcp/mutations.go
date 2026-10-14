package mcp

// Mutating MCP tools are deliberately implemented as a small, server-owned
// adapter. The adapter contains no shell or arbitrary path execution; each
// callback must point at an existing V8 service boundary. Missing callbacks
// fail closed so a manifest can never turn into a fake successful operation.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/software"
)

var ErrMutationUnavailable = errors.New("v8 structured mutation is unavailable")
var ErrMutationVerification = errors.New("v8 structured mutation verification failed")

type MutationRunner interface {
	Run(context.Context, Request) (any, error)
}

type MutationFunc func(context.Context, Request) (any, error)

func (f MutationFunc) Run(ctx context.Context, request Request) (any, error) {
	if f == nil {
		return nil, ErrMutationUnavailable
	}
	return f(ctx, request)
}

type MutatingConnector struct{ runner MutationRunner }

func NewMutatingConnector(runner MutationRunner) *MutatingConnector {
	return &MutatingConnector{runner: runner}
}

func (c *MutatingConnector) Manifest() Manifest { return mutatingManifest() }

func (c *MutatingConnector) Call(ctx context.Context, request Request) (any, error) {
	if c == nil || c.runner == nil {
		return nil, ErrMutationUnavailable
	}
	return c.runner.Run(ctx, request)
}

// MutationCallbacks are intentionally transport-neutral. The web package
// supplies closures that call typed V8 services, preserving the
// Service -> permission -> HostAccessResolver -> Task/Executor chain.
type MutationCallbacks struct {
	Software   *software.Service
	Operations OperationsRunner
	App        func(context.Context, hosts.User, string, string, map[string]any) (any, error)
	Database   func(context.Context, hosts.User, string, string, map[string]any) (any, error)
	Website    func(context.Context, hosts.User, string, string, map[string]any) (any, error)
	File       func(context.Context, hosts.User, string, string, map[string]any) (any, error)
	// Docker is a typed V8 service callback. It must return an accepted Task
	// whose worker performs the remote refresh, verification and audit write;
	// MCP never falls back to terminal or arbitrary Docker CLI execution.
	Docker func(context.Context, hosts.User, string, string, map[string]any) (any, error)
}

type StructuredMutationRunner struct {
	Callbacks MutationCallbacks
	Poll      time.Duration
}

func NewStructuredMutationRunner(callbacks MutationCallbacks) *StructuredMutationRunner {
	return &StructuredMutationRunner{Callbacks: callbacks, Poll: 200 * time.Millisecond}
}

func (r *StructuredMutationRunner) Run(ctx context.Context, request Request) (any, error) {
	if r == nil {
		return nil, ErrMutationUnavailable
	}
	hostRequired := request.Tool.Name != "software.search" && request.Tool.Name != "software.info" && request.Tool.Name != "software.versions" && request.Tool.Name != "software.dependencies"
	if hostRequired && strings.TrimSpace(request.HostID) == "" {
		return nil, ErrMutationUnavailable
	}
	user := hosts.User{ID: request.User.ID, Role: request.User.Role}
	switch request.Tool.Name {
	case "software.search":
		if r.Callbacks.Software == nil {
			return nil, ErrMutationUnavailable
		}
		query, _ := request.Arguments["query"].(string)
		page, _ := request.Arguments["page"].(int)
		pageSize, _ := request.Arguments["pageSize"].(int)
		result := r.Callbacks.Software.SearchCatalog(software.CatalogFilter{Query: query, Page: page, PageSize: pageSize})
		return map[string]any{"query": strings.TrimSpace(query), "software": result.Items, "total": result.Total, "page": result.Page, "pageSize": result.PageSize, "verified": true}, nil
	case "software.plan":
		if r.Callbacks.Software == nil {
			return nil, ErrMutationUnavailable
		}
		values, _ := request.Arguments["software"].([]any)
		if len(values) == 0 {
			return nil, ErrInvalidArguments
		}
		steps := make([]map[string]any, 0, len(values))
		requestedVersion, _ := request.Arguments["version"].(string)
		if policy, ok := request.Arguments["versionPolicy"].(string); ok && strings.TrimSpace(policy) != "" {
			requestedVersion = policy
		}
		seen := map[string]bool{}
		var add func(string, string) error
		add = func(name, version string) error {
			item, ok := software.GetSoftware(name)
			if !ok {
				return software.ErrUnsupportedSoftware
			}
			if seen[item.ID] {
				return nil
			}
			seen[item.ID] = true
			for _, dependency := range item.Dependencies {
				if err := add(dependency, ""); err != nil {
					return err
				}
			}
			resolvedVersion, resolveErr := software.ResolveVersion(item, version)
			if resolveErr != nil {
				return resolveErr
			}
			version = resolvedVersion
			if itemService := r.Callbacks.Software; itemService != nil && itemService.Hosts != nil && itemService.Store != nil {
				preflight, err := itemService.Preflight(ctx, user, request.HostID, software.DefaultTargetDir, item.ID, version)
				if err != nil {
					return err
				}
				if !preflight.Available {
					if strings.TrimSpace(preflight.Reason) == "" {
						return fmt.Errorf("software %s %s is incompatible with the target host", item.ID, version)
					}
					return fmt.Errorf("software %s %s: %s", item.ID, version, preflight.Reason)
				}
			}
			steps = append(steps, map[string]any{"order": len(steps) + 1, "software": item.ID, "version": version, "action": "install", "dependencies": item.Dependencies, "compatibility": "available", "verify": item.Verify})
			return nil
		}
		for _, value := range values {
			name, version := "", requestedVersion
			switch typed := value.(type) {
			case string:
				name = typed
			case map[string]any:
				name, _ = typed["software"].(string)
				if explicit, ok := typed["version"].(string); ok {
					version = explicit
				}
				if policy, ok := typed["versionPolicy"].(string); ok && strings.TrimSpace(policy) != "" {
					version = policy
				}
			default:
				return nil, ErrInvalidArguments
			}
			if strings.TrimSpace(name) == "" {
				return nil, ErrInvalidArguments
			}
			if err := add(name, version); err != nil {
				return nil, err
			}
		}
		return map[string]any{"hostId": request.HostID, "steps": steps, "verified": true}, nil
	case "software.info", "software.versions", "software.dependencies":
		if r.Callbacks.Software == nil {
			return nil, ErrMutationUnavailable
		}
		softwareID, ok := request.Arguments["software"].(string)
		if !ok || strings.TrimSpace(softwareID) == "" {
			return nil, ErrInvalidArguments
		}
		item, ok := software.GetSoftware(softwareID)
		if !ok {
			return nil, software.ErrUnsupportedSoftware
		}
		if request.Tool.Name == "software.dependencies" {
			graph := software.DefaultDependencyGraph()
			manifest, _ := software.ManifestFor(item.ID)
			resolution, err := graph.Resolve(item.ID, manifest.RecommendedVersion, nil)
			if err != nil {
				return map[string]any{"software": item.ID, "dependencies": resolution, "verified": false}, err
			}
			return map[string]any{"software": item.ID, "dependencies": resolution, "verified": true}, nil
		}
		if request.Tool.Name == "software.versions" {
			versions := item.Versions
			if r.Callbacks.Software.Hosts != nil {
				if host, err := r.Callbacks.Software.Hosts.AuthorizeHost(user, request.HostID); err == nil {
					versions = software.SupportedVersions(host, item)
				}
			}
			return map[string]any{"software": item.ID, "versions": versions, "latestVersion": item.LatestVersion, "recommended": item.LatestVersion, "verified": true}, nil
		}
		manifest, _ := software.ManifestFor(item.ID)
		return map[string]any{"software": item, "manifest": manifest, "verified": true}, nil
	case "software.detect":
		if r.Callbacks.Software == nil {
			return nil, ErrMutationUnavailable
		}
		items, err := r.Callbacks.Software.Installed(ctx, user, request.HostID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"hostId": request.HostID, "software": items, "verified": true}, nil
	case "software.install", "software.upgrade", "software.uninstall":
		return r.softwareTask(ctx, user, request)
	case "software.status", "software.start", "software.stop", "software.restart":
		return r.softwareService(ctx, user, request)
	case "software.config", "software.logs", "software.verify":
		return r.softwareMetadata(ctx, user, request)
	case "service.status", "service.start", "service.stop", "service.restart", "service.enable", "service.disable":
		return r.service(ctx, user, request)
	case "app.install", "app.upgrade", "app.rollback", "app.uninstall":
		if r.Callbacks.App == nil {
			return nil, ErrMutationUnavailable
		}
		return r.Callbacks.App(ctx, user, request.Tool.Name, request.HostID, request.Arguments)
	case "website.create", "website.update", "website.delete":
		if r.Callbacks.Website == nil {
			return nil, ErrMutationUnavailable
		}
		return r.Callbacks.Website(ctx, user, request.Tool.Name, request.HostID, request.Arguments)
	case "database.create", "database.backup", "database.restore":
		if r.Callbacks.Database == nil {
			return nil, ErrMutationUnavailable
		}
		return r.Callbacks.Database(ctx, user, request.Tool.Name, request.HostID, request.Arguments)
	case "file.write", "file.mkdir", "file.move", "file.delete":
		if r.Callbacks.File == nil {
			return nil, ErrMutationUnavailable
		}
		return r.Callbacks.File(ctx, user, request.Tool.Name, request.HostID, request.Arguments)
	case "docker.container.create", "docker.container.start", "docker.container.restart", "docker.container.stop", "docker.container.remove":
		if r.Callbacks.Docker == nil {
			return nil, ErrMutationUnavailable
		}
		return r.Callbacks.Docker(ctx, user, request.Tool.Name, request.HostID, request.Arguments)
	default:
		return nil, ErrToolMissing
	}
}

func (r *StructuredMutationRunner) softwareTask(ctx context.Context, user hosts.User, request Request) (any, error) {
	softwareID, _ := request.Arguments["software"].(string)
	if strings.TrimSpace(softwareID) == "" {
		softwareID, _ = request.Arguments["softwareId"].(string)
	}
	version, _ := request.Arguments["version"].(string)
	if policy, ok := request.Arguments["versionPolicy"].(string); ok && strings.TrimSpace(policy) != "" {
		version = policy
	}
	if item, ok := software.GetSoftware(softwareID); ok {
		resolved, resolveErr := software.ResolveVersion(item, version)
		if resolveErr != nil {
			return nil, resolveErr
		}
		version = resolved
	}
	targetDir, _ := request.Arguments["targetDir"].(string)
	if strings.TrimSpace(targetDir) == "" {
		targetDir = software.DefaultTargetDir
	}
	operation := strings.TrimPrefix(request.Tool.Name, "software.")
	task, err := r.Callbacks.Software.Create(ctx, user, request.HostID, operation, softwareID, version, targetDir)
	if err != nil {
		return nil, err
	}
	if err = r.Callbacks.Software.Start(ctx, user, task.ID); err != nil {
		return map[string]any{"hostId": request.HostID, "task": task, "verified": false}, err
	}
	// Software installs are durable long-running tasks. The MCP call returns
	// once the Task Center accepted the work; callers follow the same task via
	// software.status/events instead of treating acceptance as success.
	return map[string]any{"hostId": request.HostID, "taskId": task.ID, "task": task, "status": "ACCEPTED", "pending": true}, nil
}

func (r *StructuredMutationRunner) softwareService(ctx context.Context, user hosts.User, request Request) (any, error) {
	softwareID, _ := request.Arguments["software"].(string)
	if strings.TrimSpace(softwareID) == "" {
		softwareID, _ = request.Arguments["softwareId"].(string)
	}
	item, ok := software.GetSoftware(softwareID)
	if !ok {
		return nil, software.ErrUnsupportedSoftware
	}
	action := strings.TrimPrefix(request.Tool.Name, "software.")
	if strings.TrimSpace(item.Service) == "" {
		if action != "status" {
			return map[string]any{"software": item.ID, "action": action, "verified": false}, fmt.Errorf("software %s has no managed service", item.ID)
		}
		if r.Callbacks.Software == nil {
			return nil, ErrMutationUnavailable
		}
		items, err := r.Callbacks.Software.Installed(ctx, user, request.HostID)
		if err != nil {
			return map[string]any{"software": item.ID, "action": action, "verified": false}, err
		}
		for _, installed := range items {
			if installed.ID == item.ID {
				return map[string]any{"software": item.ID, "action": action, "installed": installed, "verified": true}, nil
			}
		}
		return map[string]any{"software": item.ID, "action": action, "installed": false, "verified": true}, nil
	}
	if r.Callbacks.Operations == nil {
		return nil, ErrMutationUnavailable
	}
	result, err := r.Callbacks.Operations.Run(ctx, user, request.HostID, protocol.OperationRequest{Area: "services", Action: action, Name: item.Service, Confirm: true})
	if err != nil {
		return map[string]any{"software": item.ID, "service": item.Service, "action": action, "verified": false}, err
	}
	return map[string]any{"software": item.ID, "service": item.Service, "action": action, "source": result.Source, "output": result.Output, "verified": true}, nil
}

func (r *StructuredMutationRunner) softwareMetadata(ctx context.Context, user hosts.User, request Request) (any, error) {
	softwareID, _ := request.Arguments["software"].(string)
	if strings.TrimSpace(softwareID) == "" {
		softwareID, _ = request.Arguments["softwareId"].(string)
	}
	item, ok := software.GetSoftware(softwareID)
	if !ok {
		return nil, software.ErrUnsupportedSoftware
	}
	switch request.Tool.Name {
	case "software.config":
		return map[string]any{"software": item.ID, "configPaths": item.ConfigPaths, "verified": true}, nil
	case "software.logs":
		return map[string]any{"software": item.ID, "logPaths": item.LogPaths, "verified": true}, nil
	case "software.verify":
		if r.Callbacks.Software == nil {
			return nil, ErrMutationUnavailable
		}
		version, _ := request.Arguments["version"].(string)
		installation, err := r.Callbacks.Software.Verify(ctx, user, request.HostID, item.ID, version, "verify")
		if err != nil {
			return map[string]any{"hostId": request.HostID, "software": item.ID, "installation": installation, "verified": false}, err
		}
		return map[string]any{"hostId": request.HostID, "software": item.ID, "installation": installation, "verified": true}, nil
	default:
		return map[string]any{"software": item.ID, "verify": item.Verify, "healthCheck": item.HealthCheck, "verified": false}, nil
	}
}

func (r *StructuredMutationRunner) waitSoftwareTask(ctx context.Context, user hosts.User, id string) (map[string]any, error) {
	poll := r.Poll
	if poll <= 0 {
		poll = 200 * time.Millisecond
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		task, err := r.Callbacks.Software.Get(ctx, user, id)
		if err != nil {
			return map[string]any{"taskId": id, "verified": false}, err
		}
		result := map[string]any{"taskId": task.ID, "hostId": task.HostID, "operation": task.Operation, "softwareId": task.Software, "version": task.Version, "status": task.Status, "phase": task.Phase, "progress": task.Progress, "task": task, "verified": task.Status == software.Success}
		if task.Terminal() {
			if task.Status != software.Success {
				message := task.ErrorMessage
				if message == "" {
					message = task.Message
				}
				return result, fmt.Errorf("software task %s: %s", task.Status, message)
			}
			return result, nil
		}
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (r *StructuredMutationRunner) service(ctx context.Context, user hosts.User, request Request) (any, error) {
	if r.Callbacks.Operations == nil {
		return nil, ErrMutationUnavailable
	}
	serviceName, _ := request.Arguments["service"].(string)
	if strings.TrimSpace(serviceName) == "" {
		return nil, ErrInvalidArguments
	}
	action := strings.TrimPrefix(request.Tool.Name, "service.")
	operation := protocol.OperationRequest{Area: "services", Action: action, Name: serviceName, Confirm: true}
	result, err := r.Callbacks.Operations.Run(ctx, user, request.HostID, operation)
	if err != nil {
		return map[string]any{"hostId": request.HostID, "service": serviceName, "action": action, "verified": false}, err
	}
	if action == "restart" {
		status, verifyErr := r.Callbacks.Operations.Run(ctx, user, request.HostID, protocol.OperationRequest{Area: "services", Action: "status", Name: serviceName})
		if verifyErr != nil {
			return map[string]any{"hostId": request.HostID, "service": serviceName, "action": action, "source": result.Source, "output": result.Output, "verified": false}, fmt.Errorf("%w: %v", ErrMutationVerification, verifyErr)
		}
		return map[string]any{"hostId": request.HostID, "service": serviceName, "action": action, "source": result.Source, "output": result.Output, "status": status.Output, "verified": true}, nil
	}
	return map[string]any{"hostId": request.HostID, "service": serviceName, "action": action, "source": result.Source, "output": result.Output, "verified": true}, nil
}

func mutationSchema(required []string, properties map[string]SchemaProperty, strong bool) Schema {
	if properties == nil {
		properties = map[string]SchemaProperty{}
	}
	properties["confirm"] = SchemaProperty{Type: "boolean", Description: "Confirm this structured V8 operation"}
	required = append(required, "confirm")
	if strong {
		properties["strongConfirm"] = SchemaProperty{Type: "boolean", Description: "Strong confirmation for a destructive operation"}
		required = append(required, "strongConfirm")
	}
	return Schema{Type: "object", Required: required, Properties: properties}
}

func mutatingManifest() Manifest {
	text := func(value string) SchemaProperty { return SchemaProperty{Type: "string", Description: value} }
	object := func(value string) SchemaProperty { return SchemaProperty{Type: "object", Description: value} }
	tools := []ToolDefinition{
		{Name: "software.search", Description: "Search the server owned software catalog", Connector: ConnectorV8Operations, Permission: "host.read", ReadOnly: true, Risk: "L1", InputSchema: Schema{Type: "object", Properties: map[string]SchemaProperty{"query": text("Catalog search text")}}, OutputSchema: Schema{Type: "object"}},
		{Name: "software.info", Description: "Read one software catalog entry", Connector: ConnectorV8Operations, Permission: "host.read", ReadOnly: true, Risk: "L1", InputSchema: Schema{Type: "object", Required: []string{"software"}, Properties: map[string]SchemaProperty{"software": text("Catalog software identifier")}}, OutputSchema: Schema{Type: "object"}},
		{Name: "software.versions", Description: "List supported versions from the software catalog", Connector: ConnectorV8Operations, Permission: "host.read", ReadOnly: true, Risk: "L1", InputSchema: Schema{Type: "object", Required: []string{"software"}, Properties: map[string]SchemaProperty{"software": text("Catalog software identifier")}}, OutputSchema: Schema{Type: "object"}},
		{Name: "software.dependencies", Description: "Resolve catalog dependencies without executing changes", Connector: ConnectorV8Operations, Permission: "host.read", ReadOnly: true, Risk: "L1", InputSchema: Schema{Type: "object", Required: []string{"software"}, Properties: map[string]SchemaProperty{"software": text("Catalog software identifier")}}, OutputSchema: Schema{Type: "object"}},
		{Name: "software.plan", Description: "Build an ordered multi software plan from the catalog", Connector: ConnectorV8Operations, Permission: "host.read", ReadOnly: true, Risk: "L1", InputSchema: Schema{Type: "object", Required: []string{"software"}, Properties: map[string]SchemaProperty{"software": {Type: "array", Description: "Catalog software identifiers in requested dependency order"}, "version": text("Common catalog version when applicable"), "versionPolicy": text("latest or recommended; stable/lts require catalog channel metadata")}}, OutputSchema: Schema{Type: "object"}},
		{Name: "software.detect", Description: "Detect installed catalog software and versions", Connector: ConnectorV8Operations, Permission: "host.read", ReadOnly: true, Risk: "L1", InputSchema: Schema{Type: "object"}, OutputSchema: Schema{Type: "object"}},
		{Name: "software.install", Description: "Install catalog software through the V8 task executor", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"software"}, map[string]SchemaProperty{"software": text("Catalog software identifier"), "softwareId": text("Deprecated alias for software"), "version": text("Catalog version"), "versionPolicy": text("latest or recommended; stable/lts require catalog channel metadata"), "options": object("Catalog-owned install options"), "targetDir": text("Validated deployment target")}, false), OutputSchema: Schema{Type: "object"}},
		{Name: "software.upgrade", Description: "Upgrade catalog software through the V8 task executor", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"software"}, map[string]SchemaProperty{"software": text("Catalog software identifier"), "softwareId": text("Deprecated alias for software"), "version": text("Catalog version"), "versionPolicy": text("latest or recommended; stable/lts require catalog channel metadata"), "options": object("Catalog-owned upgrade options"), "targetDir": text("Validated deployment target")}, false), OutputSchema: Schema{Type: "object"}},
		{Name: "software.uninstall", Description: "Uninstall catalog software through the V8 task executor", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L3", InputSchema: mutationSchema([]string{"software", "strongConfirm"}, map[string]SchemaProperty{"software": text("Catalog software identifier"), "softwareId": text("Deprecated alias for software"), "version": text("Catalog version"), "versionPolicy": text("latest or recommended; stable/lts require catalog channel metadata"), "options": object("Catalog-owned uninstall options"), "targetDir": text("Validated deployment target")}, true), OutputSchema: Schema{Type: "object"}},
		{Name: "software.status", Description: "Read the catalog software service status", Connector: ConnectorV8Operations, Permission: "host.read", ReadOnly: true, Risk: "L1", InputSchema: Schema{Type: "object", Required: []string{"software"}, Properties: map[string]SchemaProperty{"software": text("Catalog software identifier")}}, OutputSchema: Schema{Type: "object"}},
		{Name: "software.start", Description: "Start a catalog software service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"software"}, map[string]SchemaProperty{"software": text("Catalog software identifier")}, false), OutputSchema: Schema{Type: "object"}},
		{Name: "software.stop", Description: "Stop a catalog software service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"software"}, map[string]SchemaProperty{"software": text("Catalog software identifier")}, false), OutputSchema: Schema{Type: "object"}},
		{Name: "software.restart", Description: "Restart a catalog software service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"software"}, map[string]SchemaProperty{"software": text("Catalog software identifier")}, false), OutputSchema: Schema{Type: "object"}},
		{Name: "software.config", Description: "Read catalog configuration paths", Connector: ConnectorV8Operations, Permission: "host.read", ReadOnly: true, Risk: "L1", InputSchema: Schema{Type: "object", Required: []string{"software"}, Properties: map[string]SchemaProperty{"software": text("Catalog software identifier")}}, OutputSchema: Schema{Type: "object"}},
		{Name: "software.logs", Description: "Read catalog log locations", Connector: ConnectorV8Operations, Permission: "host.read", ReadOnly: true, Risk: "L1", InputSchema: Schema{Type: "object", Required: []string{"software"}, Properties: map[string]SchemaProperty{"software": text("Catalog software identifier")}}, OutputSchema: Schema{Type: "object"}},
		{Name: "software.verify", Description: "Verify installed software against server observed inventory", Connector: ConnectorV8Operations, Permission: "host.read", ReadOnly: true, Risk: "L1", InputSchema: Schema{Type: "object", Required: []string{"software"}, Properties: map[string]SchemaProperty{"software": text("Catalog software identifier"), "version": text("Optional expected catalog version")}}, OutputSchema: Schema{Type: "object"}},
		{Name: "service.status", Description: "Read a service status through the V8 operations service", Connector: ConnectorV8Operations, Permission: "host.read", ReadOnly: true, Risk: "L1", InputSchema: Schema{Type: "object", Required: []string{"service"}, Properties: map[string]SchemaProperty{"service": text("System service name")}}, OutputSchema: Schema{Type: "object"}},
	}
	for _, action := range []string{"start", "stop", "restart", "enable", "disable"} {
		tools = append(tools, ToolDefinition{Name: "service." + action, Description: "Run a structured service lifecycle operation", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"service"}, map[string]SchemaProperty{"service": text("System service name")}, false), OutputSchema: Schema{Type: "object"}})
	}
	tools = append(tools,
		ToolDefinition{Name: "docker.container.create", Description: "Create one low-privilege acceptance Docker container through the V8 Docker task service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"containerName", "imageRef", "cpuMilli", "memoryMiB"}, map[string]SchemaProperty{"containerName": text("server-panel-acceptance-* container name"), "imageRef": text("Approved Alpine or BusyBox image"), "cpuMilli": {Type: "integer", Description: "Bounded CPU limit in millicores"}, "memoryMiB": {Type: "integer", Description: "Bounded memory limit in MiB"}}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "docker.container.start", Description: "Start a Docker container through the V8 Docker task service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"containerId"}, map[string]SchemaProperty{"containerId": text("Authorized Docker container identifier")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "docker.container.restart", Description: "Restart a Docker container through the V8 Docker task service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"containerId"}, map[string]SchemaProperty{"containerId": text("Authorized Docker container identifier")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "docker.container.stop", Description: "Stop a Docker container through the V8 Docker task service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"containerId"}, map[string]SchemaProperty{"containerId": text("Authorized Docker container identifier")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "docker.container.remove", Description: "Remove a Docker container after strong confirmation through the V8 Docker task service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L3", InputSchema: mutationSchema([]string{"containerId"}, map[string]SchemaProperty{"containerId": text("Authorized Docker container identifier")}, true), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "app.install", Description: "Install an application template through the V8 application service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"templateId"}, map[string]SchemaProperty{"templateId": text("Application catalog template"), "instanceId": text("Optional instance identifier"), "name": text("Optional instance name"), "ports": object("Validated port bindings")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "app.upgrade", Description: "Upgrade an application instance through the V8 application service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"instanceId"}, map[string]SchemaProperty{"instanceId": text("Application instance identifier")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "app.rollback", Description: "Rollback an application instance through the V8 application service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L3", InputSchema: mutationSchema([]string{"instanceId"}, map[string]SchemaProperty{"instanceId": text("Application instance identifier")}, true), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "app.uninstall", Description: "Uninstall an application instance through the V8 application service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L3", InputSchema: mutationSchema([]string{"instanceId"}, map[string]SchemaProperty{"instanceId": text("Application instance identifier"), "deleteData": {Type: "boolean", Description: "Delete validated persistent data"}}, true), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "website.create", Description: "Create a validated website configuration", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"domain", "root"}, map[string]SchemaProperty{"domain": text("Validated domain"), "root": text("Validated website root"), "proxy": text("Validated proxy target")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "website.update", Description: "Update a validated website configuration", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"domain", "root"}, map[string]SchemaProperty{"domain": text("Validated domain"), "root": text("Validated website root"), "proxy": text("Validated proxy target")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "website.delete", Description: "Delete a validated website configuration", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L3", InputSchema: mutationSchema([]string{"domain"}, map[string]SchemaProperty{"domain": text("Validated domain")}, true), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "database.create", Description: "Create a database through the V8 database service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"engine", "database"}, map[string]SchemaProperty{"engine": text("Database engine"), "database": text("Database identifier")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "database.backup", Description: "Create a verified database backup through the V8 database service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"engine", "database", "backupPath"}, map[string]SchemaProperty{"engine": text("Database engine"), "database": text("Database identifier"), "backupPath": text("Validated backup path")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "database.restore", Description: "Restore a checksum verified database backup", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L3", InputSchema: mutationSchema([]string{"engine", "database", "restoreDatabase", "backupPath", "expectedSha256"}, map[string]SchemaProperty{"engine": text("Database engine"), "database": text("Database identifier"), "restoreDatabase": text("Target database identifier"), "backupPath": text("Validated backup path"), "expectedSha256": text("Expected SHA256")}, true), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "file.write", Description: "Write bounded data through the V8 file service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"path"}, map[string]SchemaProperty{"path": text("Absolute file path"), "data": text("File content (up to 256 KiB); omit or leave empty to create an empty file")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "file.mkdir", Description: "Create a validated directory through the V8 file service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"path"}, map[string]SchemaProperty{"path": text("Validated directory path")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "file.move", Description: "Move a validated file through the V8 file service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L2", InputSchema: mutationSchema([]string{"path", "target"}, map[string]SchemaProperty{"path": text("Validated source path"), "target": text("Validated destination path")}, false), OutputSchema: Schema{Type: "object"}},
		ToolDefinition{Name: "file.delete", Description: "Delete a validated file through the V8 file service", Connector: ConnectorV8Operations, Permission: "host.write", Risk: "L3", InputSchema: mutationSchema([]string{"path"}, map[string]SchemaProperty{"path": text("Validated file path")}, true), OutputSchema: Schema{Type: "object"}},
	)
	return Manifest{ID: ConnectorV8Operations, Name: "V8 Structured Operations", Version: "1.0.0", Type: ConnectorHost, Capabilities: []string{"docker.write", "software.write", "service.write", "application.write", "website.write", "database.write", "file.write"}, Permissions: []string{"host.read", "host.write"}, Tools: tools}
}
