package web

import (
	"html/template"
	"net/http"
	"strings"
	"time"
)

// productionHostWorkspaceContent is the single host-scoped landing surface.
// Existing module pages remain the execution surfaces; this page only
// provides one authorized, capability-labelled entry point for them.
const productionHostWorkspaceContent = `<main data-v72-host-workspace data-host-id="{{.WorkspaceHost.ID}}"><section class="card"><div class="panel-heading"><div><h2>主机工作空间</h2><p class="panel-subtitle">{{.WorkspaceHost.Name}} · {{.WorkspaceHost.Address}} · {{.WorkspaceHost.ConnectionMode}}</p></div><span class="ui-status-badge">{{.WorkspaceHost.OS}}</span></div><div class="stats-grid"><div class="stat-card"><small>主机状态</small><strong>{{.WorkspaceStatus}}</strong></div><div class="stat-card"><small>执行模式</small><strong>{{.WorkspaceHost.ConnectionMode}}</strong></div><div class="stat-card"><small>能力数量</small><strong>{{len .WorkspaceCapabilities}}</strong></div><div class="stat-card"><small>最后同步</small><strong>{{.Now}}</strong></div></div></section><section class="card"><div class="panel-heading"><div><h2>管理模块</h2><p class="panel-subtitle">Agent 与 Direct SSH 共用同一入口；不支持的能力由服务端标记。</p></div></div><div class="stats-grid workspace-module-grid">{{range .WorkspaceModules}}<a class="stat-card" href="{{.Href}}"><small>{{.Title}}</small><strong>{{.Status}}</strong></a>{{end}}</div></section>{{if .InventoryEnabled}}<section class="card" data-v5-inventory data-host-id="{{.WorkspaceHost.ID}}"><div class="panel-heading"><div><h2>Linux 主机概览</h2><p class="panel-subtitle">Inventory 数据来自主机 Agent。</p></div><button class="btn btn-secondary btn-sm" type="button" data-inventory-refresh>刷新</button></div><div class="stats-grid" data-inventory-summary><div class="stat-card"><small>状态</small><strong data-inventory-status>等待采集</strong></div><div class="stat-card"><small>系统</small><strong data-inventory-system>-</strong></div><div class="stat-card"><small>CPU</small><strong data-inventory-cpu>-</strong></div><div class="stat-card"><small>内存</small><strong data-inventory-memory>-</strong></div><div class="stat-card"><small>磁盘</small><strong data-inventory-disk>-</strong></div><div class="stat-card"><small>网络</small><strong data-inventory-network>-</strong></div></div><table class="table"><tbody data-inventory-list><tr><td class="empty-hint">等待 Agent inventory</td></tr></tbody></table></section>{{end}}</main>{{if .InventoryEnabled}}<script src="/static/js/inventory-runtime.js"></script>{{end}}`

type workspaceModule struct {
	Title  string
	Href   string
	Status string
}

func (s *Server) hostWorkspaceOverview(writer http.ResponseWriter, request *http.Request, hostID string) {
	user, ok := s.currentAuthUser(writer, request)
	if !ok || s.services.Hosts == nil {
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(toHostUser(user), hostID)
	if err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	capabilities := defaultHostCapabilities(host)
	status := "online"
	inventoryEnabled := false
	if s.services.Agents != nil && strings.EqualFold(host.ConnectionMode, "agent") {
		if record, readErr := s.services.Agents.ByHost(request.Context(), host.ID); readErr != nil || record.Status != "online" {
			status = "offline"
		} else {
			for _, capability := range record.Identity.Capabilities {
				if strings.EqualFold(strings.TrimSpace(capability), "inventory") {
					inventoryEnabled = true
					break
				}
			}
		}
	}
	capabilitySet := map[string]bool{}
	for _, capability := range capabilities {
		capabilitySet[strings.ToLower(strings.TrimSpace(capability))] = true
	}
	module := func(title, href, capability string) workspaceModule {
		state := "unsupported"
		if capability == "" || capabilitySet[strings.ToLower(capability)] {
			state = "ready"
		}
		if status == "offline" && capability != "" {
			state = "offline"
		}
		return workspaceModule{Title: title, Href: href, Status: state}
	}
	base := "/hosts/" + host.ID + "/"
	modules := []workspaceModule{
		module("Overview", base+"overview", ""), module("Monitoring", base+"monitoring", "monitoring"),
		module("Terminal", base+"terminal", "terminal"), module("Files", base+"files", "files"),
		module("Transfer", base+"transfers", "transfer"), module("Software", base+"software", "software"),
		module("Services", base+"operations", "operations"), module("Processes", base+"operations", "operations"),
		module("Docker", base+"docker", "docker"), module("Apps", "/apps?host="+host.ID, "apps"),
		module("Website", "/websites?host="+host.ID, "website"), module("Database", "/database?host="+host.ID, "database"),
		module("Cron", "/cron?host="+host.ID, "cron"), module("Network", "/network?host="+host.ID, "network"),
		module("Backup", "/backups?host="+host.ID, "backup"), module("Logs", "/system-logs?host="+host.ID, "logs"),
	}
	visible, _ := s.services.Hosts.AccessibleHosts(toHostUser(user))
	view := template.Must(template.New("v72-host-workspace").Parse(productionHostWorkspaceContent))
	data := map[string]any{"User": user, "Hosts": visible, "Selected": host, "WorkspaceHost": host, "WorkspaceStatus": status, "WorkspaceCapabilities": capabilities, "WorkspaceModules": modules, "InventoryEnabled": inventoryEnabled, "Page": request.URL.Path, "Title": "Host Workspace", "Now": time.Now().Format("2006-01-02 15:04"), "Route": productionRoute("/dashboard"), "Navigation": productionNavigation()}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.renderUnifiedPage(writer, request.URL.Path, data, view); err != nil {
		http.Error(writer, "page rendering failed", http.StatusInternalServerError)
	}
}
