// Package contract is the Go-owned registry for the public HTTP contract.
//
// The registry deliberately contains metadata rather than handler code.  It is
// the single input used to calculate the contract hash and to generate the
// browser API map.  Adding a route without updating this file is rejected by
// the contract tests.
package contract

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	v8generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"sort"
	"strings"
)

const Version = "v7.5"

type Route struct {
	Name       string `json:"name"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	Request    string `json:"request,omitempty"`
	Response   string `json:"response,omitempty"`
	Permission string `json:"permission,omitempty"`
	Feature    string `json:"feature,omitempty"`
	Capability string `json:"capability,omitempty"`
	Breaking   bool   `json:"breaking,omitempty"`
}

var routes = []Route{
	{Name: "runtime.manifest", Method: "GET", Path: "/api/runtime", Response: "RuntimeManifest", Feature: "runtime"},
	{Name: "runtime.meta", Method: "GET", Path: "/api/v7/runtime", Response: "RuntimeMeta", Feature: "runtime"},
	{Name: "runtime.events", Method: "GET", Path: "/api/v7/runtime/events", Response: "text/event-stream", Feature: "runtime"},
	{Name: "features.list", Method: "GET", Path: "/api/v7/features", Response: "FeatureManifest", Permission: "authenticated", Feature: "runtime"},
	{Name: "hosts.list", Method: "GET", Path: "/api/v4/hosts", Response: "HostList", Permission: "authenticated", Feature: "servers"},
	{Name: "hosts.capabilities", Method: "GET", Path: "/api/v7/hosts/{hostId}/capabilities", Response: "HostCapabilityManifest", Permission: "host-access", Feature: "servers"},
	{Name: "hosts.inventory", Method: "GET", Path: "/api/v4/hosts/{hostId}/inventory", Response: "Inventory", Permission: "host-access", Feature: "servers", Capability: "inventory"},
	{Name: "hosts.agent", Method: "GET", Path: "/api/v4/hosts/{hostId}/agent", Response: "AgentStatus", Permission: "host-access", Feature: "servers"},
	{Name: "credentials.list", Method: "GET", Path: "/api/v4/credentials", Response: "CredentialList", Permission: "admin", Feature: "servers"},
	{Name: "audit.list", Method: "GET", Path: "/api/v4/audit", Response: "AuditList", Permission: "authenticated", Feature: "audit"},
	{Name: "tasks.list", Method: "GET", Path: "/api/v4/tasks", Response: "TaskList", Permission: "authenticated", Feature: "tasks"},
	{Name: "tasks.detail", Method: "GET", Path: "/api/v4/tasks/{taskId}", Response: "Task", Permission: "authenticated", Feature: "tasks"},
	{Name: "systemLogs.list", Method: "GET", Path: "/api/v4/system-logs", Response: "SystemLogList", Permission: "authenticated", Feature: "logs"},
	{Name: "healthChecks.list", Method: "GET", Path: "/api/v4/health-checks", Response: "HealthCheckList", Permission: "authenticated", Feature: "health"},
	{Name: "healthChecks.run", Method: "POST", Path: "/api/v4/health-checks", Request: "HealthCheckRequest", Response: "HealthCheck", Permission: "host-access", Feature: "health", Capability: "monitoring"},
	{Name: "backups.detail", Method: "GET", Path: "/api/v4/backups/{backupId}", Response: "Backup", Permission: "admin", Feature: "backup"},
	{Name: "license.current", Method: "GET", Path: "/api/v4/license", Response: "License", Permission: "authenticated", Feature: "license"},
	{Name: "alerts.list", Method: "GET", Path: "/api/v4/alerts", Response: "AlertList", Permission: "authenticated", Feature: "monitoring"},
	{Name: "settings.panel.update", Method: "PATCH", Path: "/api/v4/settings/panel", Request: "PanelSettings", Response: "PanelSettings", Permission: "admin", Feature: "settings"},
	{Name: "users.detail", Method: "GET", Path: "/api/v4/users/{userId}", Response: "User", Permission: "admin", Feature: "users"},
	{Name: "ai.conversations", Method: "GET", Path: "/api/v4/ai/conversations", Response: "AIConversationList", Permission: "authenticated", Feature: "ai"},
	{Name: "ai.providers", Method: "GET", Path: "/api/v4/ai/providers", Response: "AIProviderList", Permission: "admin", Feature: "ai"},
	{Name: "ai.providerCapabilityOverride", Method: "GET", Path: "/api/v4/ai/providers/{providerId}/capability-override", Response: "ProviderCapabilityOverride", Permission: "admin", Feature: "ai"},
	{Name: "ai.providerCapabilityOverride.save", Method: "POST", Path: "/api/v4/ai/providers/{providerId}/capability-override", Request: "ProviderCapabilityOverrideInput", Response: "ProviderCapabilityOverride", Permission: "admin", Feature: "ai"},
	{Name: "ai.providerCapabilityOverride.delete", Method: "DELETE", Path: "/api/v4/ai/providers/{providerId}/capability-override", Response: "MCPResult", Permission: "admin", Feature: "ai"},
	{Name: "hostOperations.run", Method: "POST", Path: "/api/v4/hosts/{hostId}/operations", Request: "OperationRequest", Response: "OperationResponse", Permission: "host-access", Feature: "services"},
	{Name: "database.snapshot", Method: "GET", Path: "/api/v4/hosts/{hostId}/database", Response: "DatabaseSnapshot", Permission: "host-access", Feature: "database", Capability: "database"},
	{Name: "docker.action", Method: "POST", Path: "/api/v4/hosts/{hostId}/docker", Request: "DockerRequest", Response: "DockerResponse", Permission: "host-access", Feature: "docker", Capability: "docker"},
	{Name: "plugins.mutate", Method: "POST", Path: "/api/v7/plugins", Request: "PluginRequest", Response: "Plugin", Permission: "admin", Feature: "plugins"},
	{Name: "automation.run", Method: "POST", Path: "/api/v7/automation/{workflowId}/run", Response: "AutomationRun", Permission: "admin", Feature: "automation"},
	{Name: "dashboard.snapshot", Method: "GET", Path: "/api/v4/dashboard", Response: "DashboardSnapshot", Permission: "authenticated", Feature: "dashboard"},
	{Name: "monitor.current", Method: "GET", Path: "/api/v4/hosts/{hostId}/monitor/current", Response: "MonitoringSample", Permission: "host-access", Feature: "monitoring", Capability: "monitoring"},
	{Name: "monitor.history", Method: "GET", Path: "/api/v4/hosts/{hostId}/monitor/history", Response: "MonitoringHistory", Permission: "host-access", Feature: "monitoring", Capability: "monitoring"},
	{Name: "files.list", Method: "WS", Path: "/ws/v4/files", Response: "FileStream", Permission: "host-access", Feature: "files", Capability: "files"},
	{Name: "terminal.open", Method: "WS", Path: "/ws/v4/terminal", Response: "TerminalStream", Permission: "host-access", Feature: "terminal", Capability: "terminal"},
	{Name: "transfer.list", Method: "GET", Path: "/api/v4/transfers", Response: "TransferList", Permission: "authenticated", Feature: "transfer"},
	{Name: "software.catalog", Method: "GET", Path: "/api/v4/software/catalog", Response: "SoftwareCatalog", Permission: "authenticated", Feature: "software"},
	{Name: "docker.containers", Method: "GET", Path: "/api/v4/hosts/{hostId}/docker", Response: "DockerSnapshot", Permission: "host-access", Feature: "docker", Capability: "docker"},
	{Name: "apps.catalog", Method: "GET", Path: "/api/v4/apps/catalog", Response: "ApplicationCatalog", Permission: "authenticated", Feature: "apps"},
	{Name: "website.manage", Method: "POST", Path: "/api/v4/hosts/{hostId}/website", Request: "WebsiteRequest", Response: "WebsiteResponse", Permission: "host-access", Feature: "website", Capability: "website", Breaking: true},
	{Name: "database.manage", Method: "POST", Path: "/api/v4/hosts/{hostId}/database", Request: "DatabaseRequest", Response: "DatabaseResponse", Permission: "host-access", Feature: "database", Capability: "database", Breaking: true},
	{Name: "backup.list", Method: "GET", Path: "/api/v4/backups", Response: "BackupList", Permission: "authenticated", Feature: "backup"},
	{Name: "backup.policies", Method: "GET", Path: "/api/v7/backups/policies", Response: "BackupPolicyList", Permission: "authenticated", Feature: "backupPolicies"},
	{Name: "backup.policies.save", Method: "POST", Path: "/api/v7/backups/policies", Request: "BackupPolicy", Response: "BackupPolicy", Permission: "admin", Feature: "backupPolicies"},
	{Name: "plugins.list", Method: "GET", Path: "/api/v7/plugins", Response: "PluginList", Permission: "authenticated", Feature: "plugins"},
	{Name: "automation.list", Method: "GET", Path: "/api/v7/automation", Response: "AutomationList", Permission: "authenticated", Feature: "automation"},
	{Name: "ai.stream", Method: "POST", Path: "/api/v4/ai/chat/stream", Request: "AIRequest", Response: "text/event-stream", Permission: "authenticated", Feature: "ai"},
	{Name: "ai.health.inspect", Method: "GET", Path: "/api/v7/ai/health", Response: "AIHealthReport", Permission: "host-access", Feature: "ai", Capability: "monitoring"},
	{Name: "ai.incident.analyze", Method: "GET", Path: "/api/v7/ai/incidents", Response: "AIIncidentReport", Permission: "host-access", Feature: "ai", Capability: "monitoring"},
	{Name: "ai.context.preview", Method: "GET", Path: "/api/v7/ai/context", Response: "AIContext", Permission: "host-access", Feature: "ai"},
	{Name: "ai.knowledge", Method: "GET", Path: "/api/v7/ai/knowledge", Response: "AIKnowledgeList", Permission: "authenticated", Feature: "ai"},
	{Name: "ai.knowledge.add", Method: "POST", Path: "/api/v7/ai/knowledge", Request: "AIKnowledgeEntry", Response: "AIKnowledgeEntry", Permission: "admin", Feature: "ai"},
	{Name: "users.list", Method: "GET", Path: "/api/v4/users", Response: "UserList", Permission: "admin", Feature: "users"},
	{Name: "settings.panel", Method: "GET", Path: "/api/v4/settings/panel", Response: "PanelSettings", Permission: "admin", Feature: "settings"},
	{Name: "diagnostics.report", Method: "GET", Path: "/api/v7/diagnostics", Response: "DiagnosticsReport", Permission: "admin", Feature: "diagnostics"},
	{Name: "updates.current", Method: "GET", Path: "/api/v7/updates", Response: "UpdateMetadata", Permission: "admin", Feature: "updates"},
	{Name: "updates.action", Method: "POST", Path: "/api/v7/updates", Request: "UpdateAction", Response: "UpdateMetadata", Permission: "admin", Feature: "updates"},
	{Name: "hostWorkspace.snapshot", Method: "GET", Path: "/api/v7/hosts/{hostId}/workspace", Response: "HostWorkspace", Permission: "host-access", Feature: "servers"},
	{Name: "hosts.overview", Method: "GET", Path: "/api/v7/hosts/overview", Response: "MultiHostOverview", Permission: "authenticated", Feature: "multiHost"},
	{Name: "hosts.batch", Method: "POST", Path: "/api/v7/hosts/batch", Request: "BatchHostOperation", Response: "BatchHostResult", Permission: "host-access", Feature: "batchOperations"},
	{Name: "apps.manifests", Method: "GET", Path: "/api/v7/apps/manifests", Response: "ApplicationManifestList", Permission: "authenticated", Feature: "appMarketplace"},
	{Name: "apps.lifecycle", Method: "POST", Path: "/api/v7/hosts/{hostId}/apps/{appId}/lifecycle", Request: "ApplicationLifecycleRequest", Response: "ApplicationLifecycleResult", Permission: "host-access", Feature: "appLifecycle", Capability: "docker"},
	{Name: "apps.protection", Method: "POST", Path: "/api/v7/hosts/{hostId}/apps/{appId}/protection", Request: "ApplicationDataProtectionRequest", Response: "ApplicationDataProtectionPlan", Permission: "host-access", Feature: "appLifecycle", Capability: "docker"},
	{Name: "plugins.contract", Method: "GET", Path: "/api/v7/plugins/{pluginId}/contract", Response: "PluginContract", Permission: "authenticated", Feature: "pluginContract"},
	{Name: "notifications.list", Method: "GET", Path: "/api/v7/notifications", Response: "NotificationList", Permission: "authenticated", Feature: "notifications"},
	{Name: "notifications.read", Method: "POST", Path: "/api/v7/notifications/{notificationId}/read", Response: "Notification", Permission: "authenticated", Feature: "notifications"},
	{Name: "search.global", Method: "GET", Path: "/api/v7/search", Response: "GlobalSearchResult", Permission: "authenticated", Feature: "globalSearch"},
	{Name: "quickActions.list", Method: "GET", Path: "/api/v7/quick-actions", Response: "QuickActionList", Permission: "authenticated", Feature: "quickActions"},
	{Name: "ai.multihost", Method: "GET", Path: "/api/v7/ai/multihost", Response: "MultiHostAIContext", Permission: "authenticated", Feature: "aiMultiHost"},
	{Name: "ai.compare", Method: "GET", Path: "/api/v7/ai/compare", Response: "HostComparison", Permission: "host-access", Feature: "aiMultiHost"},
	{Name: "ai.appAdvice", Method: "GET", Path: "/api/v7/ai/app-advice", Response: "ApplicationAdvice", Permission: "host-access", Feature: "aiAppAssistant"},
	{Name: "mcp.connectors", Method: "GET", Path: "/api/v7/mcp/connectors", Response: "MCPConnectorList", Permission: "authenticated", Feature: "mcpConnectors"},
	{Name: "mcp.connectors.install", Method: "POST", Path: "/api/v7/mcp/connectors", Request: "MCPManifest", Response: "MCPConnector", Permission: "admin", Feature: "mcpConnectors"},
	{Name: "mcp.connector.update", Method: "PATCH", Path: "/api/v7/mcp/connectors/{connectorId}", Request: "MCPConnectorUpdate", Response: "MCPConnector", Permission: "admin", Feature: "mcpConnectors"},
	{Name: "mcp.connector.remove", Method: "DELETE", Path: "/api/v7/mcp/connectors/{connectorId}", Response: "MCPResult", Permission: "admin", Feature: "mcpConnectors"},
	{Name: "mcp.tools", Method: "GET", Path: "/api/v7/mcp/tools", Response: "MCPToolList", Permission: "authenticated", Feature: "mcpConnectors"},
	{Name: "mcp.contract", Method: "GET", Path: "/api/v7/mcp/contract", Response: "MCPContract", Permission: "authenticated", Feature: "mcpConnectors"},
	{Name: "mcp.invoke", Method: "POST", Path: "/api/v7/mcp/invoke", Request: "MCPInvokeRequest", Response: "MCPInvokeResult", Permission: "host-access", Feature: "mcpConnectors"},
}

func Routes() []Route {
	copyRoutes := append([]Route(nil), routes...)
	for _, route := range v8generated.Routes() {
		copyRoutes = append(copyRoutes, Route{Name: "v8." + route.Name, Method: route.Method, Path: route.Path, Request: route.Request, Response: route.Response, Permission: route.Permission, Feature: "v8"})
	}
	sort.Slice(copyRoutes, func(i, j int) bool {
		if copyRoutes[i].Path == copyRoutes[j].Path {
			return copyRoutes[i].Method < copyRoutes[j].Method
		}
		return copyRoutes[i].Path < copyRoutes[j].Path

	})
	return copyRoutes
}

func Hash() string {
	data, _ := json.Marshal(Routes())
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func JavaScript() string {
	items := make([]string, 0, len(Routes()))
	for _, route := range Routes() {
		items = append(items, "{"+
			"name:"+quote(route.Name)+",method:"+quote(route.Method)+",path:"+quote(route.Path)+
			",request:"+quote(route.Request)+",response:"+quote(route.Response)+",permission:"+quote(route.Permission)+
			",feature:"+quote(route.Feature)+",capability:"+quote(route.Capability)+",breaking:"+boolString(route.Breaking)+"}")
	}
	var b strings.Builder
	b.WriteString("// Code generated by cmd/contractgen; DO NOT EDIT.\n")
	b.WriteString("globalThis.SERVER_PANEL_API_CONTRACT = Object.freeze({version:")
	b.WriteString(quote(Version))
	b.WriteString(",hash:")
	b.WriteString(quote(Hash()))
	b.WriteString(",routes:Object.freeze([")
	b.WriteString(strings.Join(items, ","))
	b.WriteString("]),api:Object.freeze({")
	for i, route := range Routes() {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(quote(route.Name))
		b.WriteString(":Object.freeze({method:")
		b.WriteString(quote(route.Method))
		b.WriteString(",path:")
		b.WriteString(quote(route.Path))
		b.WriteString("})")
	}
	b.WriteString("}),API:Object.freeze({")
	b.WriteString(nestedJavaScriptAPI())
	b.WriteString("})});\n")
	b.WriteString("globalThis.API = globalThis.SERVER_PANEL_API_CONTRACT.API;\n")
	return b.String()
}

// nestedJavaScriptAPI is kept separate from the flat map so generated code can
// offer both API["hosts.list"] and API.hosts.list without making the browser
// invent paths.
func nestedJavaScriptAPI() string {
	groups := map[string][]Route{}
	for _, route := range Routes() {
		parts := strings.SplitN(route.Name, ".", 2)
		group := parts[0]
		groups[group] = append(groups[group], route)
	}
	groupNames := make([]string, 0, len(groups))
	for group := range groups {
		groupNames = append(groupNames, group)
	}
	sort.Strings(groupNames)
	var b strings.Builder
	for i, group := range groupNames {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(quote(group))
		b.WriteString(":Object.freeze({")
		items := groups[group]
		for j, route := range items {
			if j > 0 {
				b.WriteByte(',')
			}
			parts := strings.SplitN(route.Name, ".", 2)
			name := parts[len(parts)-1]
			b.WriteString(quote(name))
			b.WriteString(":Object.freeze({method:")
			b.WriteString(quote(route.Method))
			b.WriteString(",path:")
			b.WriteString(quote(route.Path))
			b.WriteString("})")
		}
		b.WriteString("})")
	}
	return b.String()
}

func quote(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func boolString(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
