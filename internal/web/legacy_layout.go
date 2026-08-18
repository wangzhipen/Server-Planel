package web

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"strings"
)

// legacyLayout is the single Go-rendered management shell. The visual tokens
// and component CSS come from the legacy Server Panel assets; V4 page content
// is injected into this shell by pagePhase21.
const legacyLayout = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/legacy/css/styles.css"><link rel="stylesheet" href="/legacy/css/v3.css"><link rel="stylesheet" href="/static/css/styles.css"><title>{{.Title}} - Server Panel</title>{{.Head}}</head><body><div class="app"><header class="topbar"><h1 class="app-brand"><span class="app-brand-icon" data-ui-icon="server" aria-hidden="true"></span><a href="/dashboard">Server Panel</a></h1><div class="topbar-right"><label class="global-host-context"><span data-ui-icon="server" aria-hidden="true"></span><form method="get" action="{{.Page}}"><select name="host" aria-label="Select host"><option value="">Select host</option>{{range .Hosts}}<option value="{{.ID}}" {{if $.Selected}}{{if eq $.Selected.ID .ID}}selected{{end}}{{end}}>{{.Name}}</option>{{end}}</select></form></label><span class="conn-indicator"><span class="dot"></span>{{.User.Username}} / {{.User.Role}}</span><a class="btn btn-secondary btn-sm" href="/logout">Logout</a></div></header><nav class="tabs" id="panelNavigation" aria-label="Server Panel navigation"><a class="tab {{if eq .Page "/dashboard"}}active{{end}}" href="/dashboard">Dashboard</a><a class="tab {{if eq .Page "/servers"}}active{{end}}" href="/servers">Servers</a><a class="tab {{if eq .Page "/monitor"}}active{{end}}" href="/monitor">Monitoring</a><a class="tab {{if eq .Page "/terminal"}}active{{end}}" href="/terminal">Terminal</a><a class="tab {{if eq .Page "/files"}}active{{end}}" href="/files">Files</a><a class="tab {{if eq .Page "/transfers"}}active{{end}}" href="/transfers">Transfers</a><a class="tab {{if eq .Page "/software"}}active{{end}}" href="/software">Software</a><a class="tab {{if eq .Page "/host-operations"}}active{{end}}" href="/host-operations">Operations</a><a class="tab {{if eq .Page "/alerts"}}active{{end}}" href="/alerts">Alerts</a><a class="tab {{if eq .Page "/audit"}}active{{end}}" href="/audit">Audit</a><a class="tab {{if eq .Page "/ai"}}active{{end}}" href="/ai">AI</a><a class="tab {{if eq .Page "/agents"}}active{{end}}" href="/agents">Agents</a><a class="tab {{if eq .Page "/settings"}}active{{end}}" href="/settings">Settings</a></nav><main class="legacy-main">{{.Content}}</main></div>{{.Scripts}}</body></html>`

const legacyPendingContent = `<main><section class="card legacy-page"><div class="ui-page-head"><div><h2>{{.Pending.Title}}</h2><p class="panel-subtitle">{{.Pending.Description}}</p></div><span class="ui-status-badge">UI merged</span></div>{{if .Selected}}<div class="ui-host-context"><strong>{{.Selected.Name}}</strong><span>{{.Selected.Address}}</span><small>Host context is owned by the Go session</small></div>{{end}}<div class="ui-subtabs" role="tablist">{{range .Pending.Tabs}}<button type="button" class="active" role="tab">{{.}}</button>{{end}}</div><div class="ui-state"><strong>Backend pending</strong><p>{{.Pending.Backend}}</p></div><div class="ui-toolbar"><button type="button" class="btn btn-primary" disabled>{{.Pending.Primary}}</button><button type="button" class="btn btn-secondary" disabled>Refresh</button></div></section></main>`

const legacyServersContent = `<main><section class="card legacy-page"><div class="ui-page-head"><div><h2>Servers</h2><p class="panel-subtitle">Manage authorized hosts and open the unified workspace.</p></div><button type="button" class="btn btn-primary" disabled>Add server</button></div><div class="table-wrap"><table class="table"><thead><tr><th>Name</th><th>Address</th><th>Connection</th><th>Status</th><th>Actions</th></tr></thead><tbody>{{range .Hosts}}<tr><td><strong>{{.Name}}</strong></td><td>{{.Address}}</td><td><span class="ui-status-badge">{{.ConnectionMode}}</span></td><td><span class="ui-status-badge">{{if .Enabled}}enabled{{else}}disabled{{end}}</span></td><td><a class="btn btn-secondary btn-sm" href="/hosts/{{.ID}}/overview">Open</a></td></tr>{{else}}<tr><td colspan="5" class="ui-state">No authorized hosts</td></tr>{{end}}</tbody></table></div></section></main>`

type legacyPendingPage struct {
	Title       string
	Description string
	Backend     string
	Primary     string
	Tabs        []string
}

func legacyPendingFor(path string) legacyPendingPage {
	pages := map[string]legacyPendingPage{
		"/dashboard":       {"Dashboard", "Overview of the authorized Server Panel estate.", "Dashboard aggregates are pending Go data wiring; no placeholder metrics are shown.", "Open Servers", []string{"Overview", "Monitoring", "Terminal", "Files", "Transfers", "Software", "Operations", "Remote desktop"}},
		"/software":        {"Software", "Software catalog and deployment workspace.", "Software deployment backend is pending the next Go migration milestone.", "Create deployment", []string{"Catalog", "Deployment tasks"}},
		"/host-operations": {"Operations", "Services, processes, and ports for the selected host.", "Host operations backend is pending the next Go migration milestone.", "Open operations", []string{"Services", "Processes", "Ports"}},
		"/services":        {"Services", "Service management for the selected host.", "Service management backend is pending the next Go migration milestone.", "Start service", []string{"Services", "Processes", "Ports"}},
		"/processes":       {"Processes", "Process management for the selected host.", "Process management backend is pending the next Go migration milestone.", "Inspect process", []string{"Services", "Processes", "Ports"}},
		"/ports":           {"Ports", "Port management for the selected host.", "Port management backend is pending the next Go migration milestone.", "Inspect ports", []string{"Services", "Processes", "Ports"}},
		"/alerts":          {"Alerts", "Alert rules, notification channels, and history.", "Alerting backend is pending the next Go migration milestone.", "Create rule", []string{"Rules", "Channels", "History"}},
		"/audit":           {"Audit", "Security and operator activity history.", "Audit UI is merged; the Go audit data source is pending.", "Export audit", []string{"Events", "Retention"}},
		"/ai":              {"AI Assistant", "Assistant conversations and provider settings.", "AI backend is pending the next Go migration milestone.", "New conversation", []string{"Assistant", "Providers", "Usage"}},
		"/agents":          {"Agents", "Agent identity, heartbeat, tunnel, and provisioning.", "Agent management UI is merged; management APIs beyond V4 enrollment are pending.", "Provision agent", []string{"Agents", "Provision"}},
		"/settings":        {"Settings", "Panel, credential, AI, and security settings.", "Settings persistence UI is merged; remaining Go settings APIs are pending.", "Save settings", []string{"General", "Credentials", "AI", "Security"}},
	}
	if page, ok := pages[path]; ok {
		return page
	}
	return pages["/dashboard"]
}

func legacyParts(raw string) (template.HTML, template.HTML, template.HTML, error) {
	mainStart := strings.Index(raw, "<main")
	mainEnd := strings.Index(raw, "</main>")
	if mainStart < 0 {
		return template.HTML(raw), "", "", nil
	}
	if mainEnd < mainStart {
		return "", "", "", fmt.Errorf("rendered page has an invalid main element")
	}
	mainEnd += len("</main>")
	mainTagEnd := strings.Index(raw[mainStart:mainEnd], ">")
	if mainTagEnd < 0 {
		return "", "", "", fmt.Errorf("rendered page has an invalid main element")
	}
	// Keep the rendered main element and its data bindings. The unified shell
	// places page content inside a section, but dropping the opening tag would
	// silently disable runtimes that scope themselves by data attributes.
	content := raw[mainStart:mainEnd]
	var head, scripts strings.Builder
	for rest := raw; ; {
		start := strings.Index(rest, "<style")
		if start < 0 {
			break
		}
		end := strings.Index(rest[start:], "</style>")
		if end < 0 {
			break
		}
		end += start + len("</style>")
		head.WriteString(rest[start:end])
		rest = rest[end:]
	}
	for rest := raw; ; {
		start := strings.Index(rest, "<script")
		if start < 0 {
			break
		}
		end := strings.Index(rest[start:], "</script>")
		if end < 0 {
			break
		}
		end += start + len("</script>")
		scripts.WriteString(rest[start:end])
		rest = rest[end:]
	}
	return template.HTML(content), template.HTML(head.String()), template.HTML(scripts.String()), nil
}

func (s *Server) renderUnifiedPage(writer http.ResponseWriter, page string, data map[string]any, view *template.Template) error {
	var rendered bytes.Buffer
	if err := view.Execute(&rendered, data); err != nil {
		return err
	}
	content, head, scripts, err := legacyParts(rendered.String())
	if err != nil {
		return err
	}
	data["Content"], data["Head"], data["Scripts"] = content, head, scripts
	data["Page"], data["Route"], data["Navigation"] = page, productionRoute(page), productionNavigation()
	return s.legacyShell.Execute(writer, data)
}
