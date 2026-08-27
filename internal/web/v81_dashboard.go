package web

import "strings"

// v81DashboardTemplate adds the small V8.1 operations summary to the stable
// dashboard shell. Existing cards, CSS, and inventory runtime remain intact.
func v81DashboardTemplate() string {
	anchor := `<div class="stat-card"><small>Agent Tunnel</small><strong>{{if .Dashboard}}{{.Dashboard.TunnelStatus.Ready}} / {{.Dashboard.TunnelStatus.Unavailable}}{{else}}-{{end}}</strong></div>`
	replacement := anchor + `<div class="stat-card"><small>健康评分</small><strong>{{if .Dashboard}}{{.Dashboard.Health.Score}} / 100{{else}}-{{end}}</strong></div><div class="stat-card"><small>风险提示</small><strong>{{if .Dashboard}}{{len .Dashboard.Health.Risks}}{{else}}-{{end}}</strong></div><div class="stat-card"><small>AI 建议</small><strong><a href="/hosts/{{.Selected.ID}}/overview?ai=diagnostic">只读分析</a></strong></div>`
	return strings.Replace(productionDashboardContent, anchor, replacement, 1)
}
