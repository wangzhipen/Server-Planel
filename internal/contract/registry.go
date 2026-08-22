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
	"sort"
	"strings"
)

const Version = "v7.1"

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
	{Name: "runtime.meta", Method: "GET", Path: "/api/v7/runtime", Response: "RuntimeMeta", Feature: "runtime"},
	{Name: "runtime.events", Method: "GET", Path: "/api/v7/runtime/events", Response: "text/event-stream", Feature: "runtime"},
	{Name: "features.list", Method: "GET", Path: "/api/v7/features", Response: "FeatureManifest", Permission: "authenticated", Feature: "runtime"},
	{Name: "hosts.list", Method: "GET", Path: "/api/v4/hosts", Response: "HostList", Permission: "authenticated", Feature: "servers"},
	{Name: "hosts.capabilities", Method: "GET", Path: "/api/v7/hosts/{hostId}/capabilities", Response: "HostCapabilityManifest", Permission: "host-access", Feature: "servers"},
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
	{Name: "plugins.list", Method: "GET", Path: "/api/v7/plugins", Response: "PluginList", Permission: "authenticated", Feature: "plugins"},
	{Name: "automation.list", Method: "GET", Path: "/api/v7/automation", Response: "AutomationList", Permission: "authenticated", Feature: "automation"},
	{Name: "ai.stream", Method: "POST", Path: "/api/v4/ai/chat/stream", Request: "AIRequest", Response: "text/event-stream", Permission: "authenticated", Feature: "ai"},
	{Name: "users.list", Method: "GET", Path: "/api/v4/users", Response: "UserList", Permission: "admin", Feature: "users"},
	{Name: "settings.panel", Method: "GET", Path: "/api/v4/settings/panel", Response: "PanelSettings", Permission: "admin", Feature: "settings"},
}

func Routes() []Route {
	copyRoutes := append([]Route(nil), routes...)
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
