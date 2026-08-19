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
const legacyLayout = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/legacy/css/styles.css"><link rel="stylesheet" href="/legacy/css/v3.css"><link rel="stylesheet" href="/static/css/styles.css"><title>{{.Title}} - Server Panel</title>{{.Head}}</head><body><div class="app"><header class="topbar"><h1 class="app-brand"><span class="app-brand-icon" data-ui-icon="server" aria-hidden="true"></span><a href="/dashboard">Server Panel</a></h1><div class="topbar-right"><label class="global-host-context"><span data-ui-icon="server" aria-hidden="true"></span><form method="get" action="{{.Page}}"><select name="host" aria-label="Select host"><option value="">Select host</option>{{range .Hosts}}<option value="{{.ID}}" {{if $.Selected}}{{if eq $.Selected.ID .ID}}selected{{end}}{{end}}>{{.Name}}</option>{{end}}</select></form></label><span class="conn-indicator"><span class="dot"></span>{{.User.Username}} / {{.User.Role}}</span><a class="btn btn-secondary btn-sm" href="/logout">Logout</a></div></header><nav class="tabs" id="panelNavigation" aria-label="Server Panel navigation"><a class="tab {{if eq .Page "/dashboard"}}active{{end}}" href="/dashboard">Dashboard</a><a class="tab {{if eq .Page "/servers"}}active{{end}}" href="/servers">Servers</a><a class="tab {{if eq .Page "/monitor"}}active{{end}}" href="/monitor">Monitoring</a><a class="tab {{if eq .Page "/terminal"}}active{{end}}" href="/terminal">Terminal</a><a class="tab {{if eq .Page "/files"}}active{{end}}" href="/files">Files</a><a class="tab {{if eq .Page "/transfers"}}active{{end}}" href="/transfers">Transfers</a><a class="tab {{if eq .Page "/software"}}active{{end}}" href="/software">Software</a><a class="tab {{if eq .Page "/host-operations"}}active{{end}}" href="/host-operations">Operations</a><a class="tab {{if eq .Page "/alerts"}}active{{end}}" href="/alerts">Alerts</a><a class="tab {{if eq .Page "/audit"}}active{{end}}" href="/audit">Audit</a><a class="tab {{if eq .Page "/ai"}}active{{end}}" href="/ai">AI</a><a class="tab {{if eq .Page "/agents"}}active{{end}}" href="/agents">Agents</a><a class="tab {{if eq .Page "/settings"}}active{{end}}" href="/settings">Settings</a></nav><div class="legacy-main">{{.Content}}</div></div>{{.Scripts}}</body></html>`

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
