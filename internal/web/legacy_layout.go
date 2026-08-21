package web

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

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
	raw := rendered.String()
	if page == "/audit" {
		raw = strings.Replace(raw, `<div class="inline-actions">`, `<div class="inline-actions"><a class="btn btn-secondary btn-sm" href="/tasks#/tasks">任务中心</a><a class="btn btn-secondary btn-sm" href="/system-logs#/system-logs">系统日志</a><a class="btn btn-secondary btn-sm" href="/health-checks#/health-checks">健康巡检</a>`, 1)
		if user, ok := data["User"].(auth.User); ok && user.Role == "admin" {
			raw = strings.Replace(raw, `</div></div><form class="log-filters"`, `<a class="btn btn-secondary btn-sm" href="/backups#/backups">备份中心</a><a class="btn btn-secondary btn-sm" href="/license#/license">License</a></div></div><form class="log-filters"`, 1)
		}
	}
	content, head, scripts, err := legacyParts(raw)
	if err != nil {
		return err
	}
	data["Content"], data["Head"], data["Scripts"] = content, head, scripts
	data["Page"], data["Route"], data["Navigation"] = page, productionRoute(page), productionNavigation()
	return s.legacyShell.Execute(writer, data)
}
