// Package aireadiness owns the server-side truth used to decide whether a
// module may be advertised to AI. A registered MCP descriptor is not enough:
// the service, permission, host capability, execution and verification seams
// must all be usable for the current principal and host.
package aireadiness

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/mcp"
)

type Status string

const (
	Ready         Status = "READY"
	Degraded      Status = "DEGRADED"
	Unavailable   Status = "UNAVAILABLE"
	EnvLimitation Status = "ENV_LIMITATION"
)

type RealStatus string

const (
	RealPass          RealStatus = "PASS_REAL"
	AutoPass          RealStatus = "PASS_AUTOMATED"
	RealPartial       RealStatus = "PARTIAL"
	RealEnvLimitation RealStatus = "ENV_LIMITATION"
	RealFail          RealStatus = "FAIL"
)

// ModuleAIReadiness is the public readiness contract. It intentionally
// contains only bounded capability names and reasons; host output, arguments
// and secrets never enter this structure.
type ModuleAIReadiness struct {
	Module            string     `json:"module"`
	Status            Status     `json:"status"`
	Capabilities      []string   `json:"capabilities,omitempty"`
	RequiredTools     []string   `json:"requiredTools,omitempty"`
	MissingTools      []string   `json:"missingTools,omitempty"`
	PermissionReady   bool       `json:"permissionReady"`
	ExecutionReady    bool       `json:"executionReady"`
	VerificationReady bool       `json:"verificationReady"`
	AuditReady        bool       `json:"auditReady"`
	RealValidated     bool       `json:"realValidated"`
	RealStatus        RealStatus `json:"realStatus"`
	HostRequired      bool       `json:"hostRequired"`
	Reason            string     `json:"reason,omitempty"`
}

type ToolSource interface {
	Tools(context.Context) []mcp.ToolDefinition
	ToolStatus(string) string
}

type HostSnapshot struct {
	Present      bool
	Online       bool
	Capabilities map[string]bool
	Reason       string
}

type HostProbe func(context.Context, string, string, string) (HostSnapshot, error)

type Spec struct {
	Module            string
	Capabilities      []string
	RequiredTools     []string
	HostRequired      bool
	ServiceBound      bool
	Permission        string
	VerificationReady bool
	AuditReady        bool
	RealValidated     bool
	RealStatus        RealStatus
}

type Options struct {
	Services map[string]bool
	Probe    HostProbe
	Audit    bool
	Runtime  bool
	Now      func() time.Time
	CacheTTL time.Duration
}

type cacheEntry struct {
	expires time.Time
	snap    HostSnapshot
	err     error
}

type Registry struct {
	source   ToolSource
	specs    map[string]Spec
	services map[string]bool
	probe    HostProbe
	audit    bool
	runtime  bool
	now      func() time.Time
	ttl      time.Duration
	mu       sync.Mutex
	cache    map[string]cacheEntry
	// refreshing holds the probes under way, so one host is probed once.
	refreshing map[string]chan struct{}
}

const (
	// staleLimit is how long a host's last known state may stand in for a new
	// one while that is being fetched.
	staleLimit = 5 * time.Minute
	// firstProbeWait is how long a request waits for a host never probed
	// before. A probe reaches the host; a chat must not wait for a slow one.
	firstProbeWait = 300 * time.Millisecond
	probeTimeout   = 15 * time.Second
)

func NewRegistry(source ToolSource, options Options) *Registry {
	now := options.Now
	if now == nil {
		now = time.Now
	}
	ttl := options.CacheTTL
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	services := map[string]bool{}
	for key, value := range options.Services {
		services[strings.ToLower(strings.TrimSpace(key))] = value
	}
	r := &Registry{source: source, specs: defaultSpecs(), services: services, probe: options.Probe, audit: options.Audit, runtime: options.Runtime, now: now, ttl: ttl, cache: map[string]cacheEntry{}, refreshing: map[string]chan struct{}{}}
	for name, spec := range r.specs {
		if bound, ok := services[name]; ok {
			spec.ServiceBound = bound
			r.specs[name] = spec
		}
	}
	return r
}

func (r *Registry) Get(ctx context.Context, module string) ModuleAIReadiness {
	items := r.ForUser(ctx, "", "", "")
	module = strings.ToLower(strings.TrimSpace(module))
	for _, item := range items {
		if item.Module == module {
			return item
		}
	}
	return ModuleAIReadiness{Module: module, Status: Unavailable, Reason: "module is not registered"}
}

func (r *Registry) List(ctx context.Context) []ModuleAIReadiness {
	return r.ForUser(ctx, "", "", "")
}

func (r *Registry) ForHost(ctx context.Context, hostID string) []ModuleAIReadiness {
	return r.ForUser(ctx, "", "admin", hostID)
}

func (r *Registry) ForUser(ctx context.Context, userID, role, hostID string) []ModuleAIReadiness {
	return r.evaluate(ctx, userID, role, hostID).modules
}

// A single request sees one set of bindings and host capabilities. Keeping
// this local avoids caching a principal's tool permissions across requests.
type evaluation struct {
	modules     []ModuleAIReadiness
	definitions []mcp.ToolDefinition
	statuses    map[string]string
	host        HostSnapshot
}

func (r *Registry) evaluate(ctx context.Context, userID, role, hostID string) evaluation {
	if r == nil {
		return evaluation{}
	}
	snapshot := HostSnapshot{}
	hostID = strings.TrimSpace(hostID)
	if hostID != "" {
		snapshot.Present = true
		snapshot.Online = true
		if r.probe != nil {
			key := strings.Join([]string{userID, role, hostID}, "\x00")
			snapshot = r.probed(ctx, key, userID, role, hostID)
		}
	}
	tools := map[string]mcp.ToolDefinition{}
	statuses := map[string]string{}
	var definitions []mcp.ToolDefinition
	if r.source != nil {
		definitions = r.source.Tools(ctx)
		for _, tool := range definitions {
			name := strings.ToLower(strings.TrimSpace(tool.Name))
			tools[name] = tool
			statuses[name] = strings.ToUpper(strings.TrimSpace(r.source.ToolStatus(name)))
		}
	}
	modules := make([]string, 0, len(r.specs))
	for module := range r.specs {
		modules = append(modules, module)
	}
	sort.Strings(modules)
	result := make([]ModuleAIReadiness, 0, len(modules))
	for _, module := range modules {
		spec := r.specs[module]
		item := ModuleAIReadiness{Module: module, Status: Ready, Capabilities: append([]string(nil), spec.Capabilities...), RequiredTools: append([]string(nil), spec.RequiredTools...), HostRequired: spec.HostRequired, PermissionReady: permissionReady(role, spec.Permission), ExecutionReady: spec.ServiceBound, VerificationReady: spec.VerificationReady, AuditReady: spec.AuditReady && r.audit, RealValidated: spec.RealValidated, RealStatus: spec.RealStatus}
		if item.RealStatus == "" {
			item.RealStatus = RealEnvLimitation
		}
		if !spec.ServiceBound {
			item.Status = Unavailable
			item.ExecutionReady = false
			item.Reason = "service binding is unavailable"
		}
		for _, required := range spec.RequiredTools {
			name := strings.ToLower(strings.TrimSpace(required))
			tool, exists := tools[name]
			if !exists || statuses[name] != "AVAILABLE" {
				item.MissingTools = append(item.MissingTools, name)
				continue
			}
			if !tool.ReadOnly && !item.PermissionReady {
				item.MissingTools = append(item.MissingTools, name)
			}
		}
		if len(item.MissingTools) > 0 && item.Status == Ready {
			item.Status = Unavailable
			item.ExecutionReady = false
			item.Reason = "required tool binding is unavailable"
		}
		if !item.PermissionReady && item.Status == Ready {
			item.Status = Degraded
			item.ExecutionReady = false
			item.Reason = "permission is not available for this principal"
		}
		if spec.HostRequired {
			if hostID == "" {
				item.Status = Degraded
				item.ExecutionReady = false
				item.Reason = "HOST_REQUIRED"
			} else if !snapshot.Present || !snapshot.Online {
				item.Status = Degraded
				item.ExecutionReady = false
				item.Reason = firstReason(snapshot.Reason, "HOST_OFFLINE")
			} else if len(spec.Capabilities) > 0 && len(snapshot.Capabilities) > 0 {
				missing := missingCapabilities(spec.Capabilities, snapshot.Capabilities)
				if len(missing) > 0 {
					item.Status = Degraded
					item.ExecutionReady = false
					item.Reason = "CAPABILITY_UNAVAILABLE: " + strings.Join(missing, ",")
				}
			}
		}
		if !r.runtime && item.Status == Ready {
			item.Status = Degraded
			item.ExecutionReady = false
			item.Reason = "runtime health is unavailable"
		}
		if module == "monitoring" && !r.services["monitoring"] && item.Status == Ready {
			item.Status = Degraded
			item.ExecutionReady = false
			item.Reason = "Prometheus/monitoring service is unavailable"
		}
		if !item.VerificationReady && item.Status == Ready {
			item.Status = Degraded
			item.ExecutionReady = false
			item.Reason = "verification binding is unavailable"
		}
		if !item.AuditReady && item.Status == Ready {
			item.Status = Degraded
			item.ExecutionReady = false
			item.Reason = "audit binding is unavailable"
		}
		result = append(result, item)
	}
	return evaluation{modules: result, definitions: definitions, statuses: statuses, host: snapshot}
}

func (r *Registry) ExplainUnavailable(ctx context.Context, module string, userID, role, hostID string) string {
	item := r.GetForUser(ctx, module, userID, role, hostID)
	if item.Status == Ready {
		return ""
	}
	return item.Reason
}

func (r *Registry) GetForUser(ctx context.Context, module, userID, role, hostID string) ModuleAIReadiness {
	for _, item := range r.ForUser(ctx, userID, role, hostID) {
		if item.Module == strings.ToLower(strings.TrimSpace(module)) {
			return item
		}
	}
	return ModuleAIReadiness{Module: strings.ToLower(strings.TrimSpace(module)), Status: Unavailable, Reason: "module is not registered"}
}

func (r *Registry) ToolAvailable(ctx context.Context, userID, role, hostID string, tool mcp.ToolDefinition) bool {
	if r == nil || r.source == nil || !permissionReady(role, tool.Permission) {
		return false
	}
	return r.evaluate(ctx, userID, role, hostID).allows(role, hostID, tool)
}

// AvailableTools builds the assistant's catalogue in a single pass. Execution
// still performs the gateway's live authorization and plan checks.
func (r *Registry) AvailableTools(ctx context.Context, userID, role, hostID string) []mcp.ToolDefinition {
	e := r.evaluate(ctx, userID, role, hostID)
	result := make([]mcp.ToolDefinition, 0, len(e.definitions))
	for _, tool := range e.definitions {
		if e.allows(role, hostID, tool) {
			result = append(result, tool)
		}
	}
	return result
}

func (e evaluation) allows(role, hostID string, tool mcp.ToolDefinition) bool {
	name := strings.ToLower(strings.TrimSpace(tool.Name))
	if e.statuses[name] != "AVAILABLE" || !permissionReady(role, tool.Permission) {
		return false
	}
	if tool.HostRequired && strings.TrimSpace(hostID) == "" {
		return false
	}
	if strings.HasPrefix(name, "docker.") && !tool.ReadOnly && (!e.host.Online || !e.host.Capabilities["docker.write"]) {
		return false
	}
	module := ModuleForTool(name)
	for _, item := range e.modules {
		if item.Module == module {
			return item.Status == Ready
		}
	}
	return false
}

func ModuleForTool(tool string) string {
	tool = strings.ToLower(strings.TrimSpace(tool))
	switch {
	case strings.HasPrefix(tool, "host.") || strings.HasPrefix(tool, "linux.host."):
		return "host"
	case strings.HasPrefix(tool, "docker."):
		return "docker"
	case strings.HasPrefix(tool, "software."):
		return "software"
	case strings.HasPrefix(tool, "service."), strings.HasPrefix(tool, "process."), strings.HasPrefix(tool, "port."), strings.HasPrefix(tool, "linux.process."), strings.HasPrefix(tool, "linux.service."):
		return "system"
	case strings.HasPrefix(tool, "monitor."):
		return "monitoring"
	case strings.HasPrefix(tool, "task."):
		return "task"
	case strings.HasPrefix(tool, "app."):
		return "applications"
	case strings.HasPrefix(tool, "website."):
		return "website"
	case strings.HasPrefix(tool, "database."):
		return "database"
	case strings.HasPrefix(tool, "file."):
		return "files"
	default:
		return "ai_mcp"
	}
}

func (r *Registry) probed(ctx context.Context, key, userID, role, hostID string) HostSnapshot {
	now := r.now()
	r.mu.Lock()
	item, known := r.cache[key]
	if known && now.Before(item.expires) {
		r.mu.Unlock()
		return item.snap
	}
	finished, running := r.refreshing[key]
	if !running {
		finished = make(chan struct{})
		r.refreshing[key] = finished
		go r.refresh(context.WithoutCancel(ctx), key, userID, role, hostID, finished)
	}
	r.mu.Unlock()
	if known && now.Before(item.expires.Add(staleLimit)) {
		return item.snap
	}
	if running {
		// Only the first caller waits: one request asks about every tool.
		return HostSnapshot{Present: true, Online: true}
	}
	select {
	case <-finished:
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.cache[key].snap
	case <-time.After(firstProbeWait):
	case <-ctx.Done():
	}
	// Not known yet: assume the host is there. A tool that needs a capability
	// stays off until the probe confirms it, and any call still checks the host.
	return HostSnapshot{Present: true, Online: true}
}

func (r *Registry) refresh(ctx context.Context, key, userID, role, hostID string, finished chan struct{}) {
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	snapshot, err := r.probe(probeCtx, userID, role, hostID)
	if err != nil {
		snapshot = HostSnapshot{Present: true, Online: false, Reason: "HOST_OFFLINE"}
	}
	r.mu.Lock()
	r.cache[key] = cacheEntry{expires: r.now().Add(r.ttl), snap: snapshot, err: err}
	delete(r.refreshing, key)
	r.mu.Unlock()
	close(finished)
}

func permissionReady(role, permission string) bool {
	permission = strings.ToLower(strings.TrimSpace(permission))
	if permission == "" || permission == "authenticated" || permission == "monitor.read" || permission == "host.read" {
		return strings.TrimSpace(role) != ""
	}
	if strings.Contains(permission, "admin") || strings.Contains(permission, "write") {
		return strings.EqualFold(strings.TrimSpace(role), "admin")
	}
	return strings.TrimSpace(role) != ""
}

func missingCapabilities(required []string, available map[string]bool) []string {
	result := []string{}
	for _, value := range required {
		key := strings.ToLower(strings.TrimSpace(value))
		if key == "" || available[key] {
			continue
		}
		result = append(result, key)
	}
	return result
}

func firstReason(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	return fallback
}

func defaultSpecs() map[string]Spec {
	// Execution modules require a real verification seam. The registry keeps
	// them visible as DEGRADED/UNAVAILABLE until the seam is actually bound.
	return map[string]Spec{
		"host":           {Module: "host", RequiredTools: []string{"host.info", "host.capabilities"}, HostRequired: true, ServiceBound: true, Permission: "host.read", VerificationReady: true, AuditReady: true},
		"terminal":       {Module: "terminal", Capabilities: []string{"terminal"}, RequiredTools: []string{"linux.log.read"}, HostRequired: true, Permission: "host.read", VerificationReady: true, AuditReady: true},
		"files":          {Module: "files", Capabilities: []string{"files"}, RequiredTools: []string{"file.write", "file.mkdir", "file.move", "file.delete"}, HostRequired: true, Permission: "host.write", VerificationReady: true, AuditReady: true},
		"system":         {Module: "system", Capabilities: []string{"services", "processes", "ports"}, RequiredTools: []string{"service.list", "service.status", "process.list", "process.inspect", "port.list"}, HostRequired: true, ServiceBound: true, Permission: "host.read", VerificationReady: true, AuditReady: true},
		"docker":         {Module: "docker", Capabilities: []string{"docker"}, RequiredTools: []string{"docker.list", "docker.inspect", "docker.container.logs"}, HostRequired: true, Permission: "host.read", VerificationReady: true, AuditReady: true},
		"compose":        {Module: "compose", Capabilities: []string{"compose"}, RequiredTools: []string{"docker.compose.status"}, HostRequired: true, Permission: "host.read", VerificationReady: true, AuditReady: true},
		"website":        {Module: "website", Capabilities: []string{"websites"}, RequiredTools: []string{"website.create", "website.update", "website.delete"}, HostRequired: true, Permission: "host.write", VerificationReady: false, AuditReady: true},
		"database":       {Module: "database", Capabilities: []string{"databases"}, RequiredTools: []string{"database.create", "database.backup", "database.restore"}, HostRequired: true, Permission: "host.write", VerificationReady: false, AuditReady: true},
		"backup":         {Module: "backup", Capabilities: []string{"backup", "restore"}, RequiredTools: []string{"database.backup", "database.restore"}, HostRequired: true, Permission: "host.write", VerificationReady: false, AuditReady: true},
		"software":       {Module: "software", Capabilities: []string{"software"}, RequiredTools: []string{"software.search", "software.info", "software.versions", "software.dependencies", "software.plan", "software.detect", "software.install", "software.status", "software.verify"}, HostRequired: false, Permission: "host.read", VerificationReady: true, AuditReady: true},
		"monitoring":     {Module: "monitoring", Capabilities: []string{"monitoring"}, RequiredTools: []string{"monitor.current", "monitor.range", "monitor.alerts", "monitor.prometheus.status"}, HostRequired: false, ServiceBound: true, Permission: "monitor.read", VerificationReady: true, AuditReady: true},
		"alerts":         {Module: "alerts", Capabilities: []string{"alerts"}, RequiredTools: []string{"monitor.alerts"}, HostRequired: true, ServiceBound: true, Permission: "host.read", VerificationReady: true, AuditReady: true},
		"task":           {Module: "task", Capabilities: []string{"tasks"}, RequiredTools: []string{"task.list", "task.get"}, HostRequired: true, ServiceBound: true, Permission: "host.read", VerificationReady: true, AuditReady: true},
		"applications":   {Module: "applications", Capabilities: []string{"applications"}, RequiredTools: []string{"app.install", "app.upgrade", "app.rollback", "app.uninstall"}, HostRequired: true, Permission: "host.write", VerificationReady: true, AuditReady: true},
		"blueprint":      {Module: "blueprint", Capabilities: []string{"blueprint.catalog"}, RequiredTools: []string{}, HostRequired: false, Permission: "authenticated", ServiceBound: true, VerificationReady: true, AuditReady: true},
		"remote_desktop": {Module: "remote_desktop", Capabilities: []string{"remote_desktop.status"}, RequiredTools: []string{}, HostRequired: true, Permission: "host.read", VerificationReady: true, AuditReady: true},
		"ai_mcp":         {Module: "ai_mcp", Capabilities: []string{"mcp"}, RequiredTools: []string{}, HostRequired: false, Permission: "authenticated", ServiceBound: true, VerificationReady: true, AuditReady: true},
	}
}
