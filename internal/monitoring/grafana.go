package monitoring

import (
	"encoding/json"
	"strings"
)

var grafanaUnits = map[string]string{"percent": "percent", "bytes": "bytes", "bytesPerSecond": "Bps", "perSecond": "ops", "count": "short", "ms": "ms"}

// GrafanaDashboard renders the panel catalog as a dashboard to import into
// Grafana with the panel's Prometheus as its data source. It shows the same
// panels from the same series as the built-in dashboards.
func GrafanaDashboard() ([]byte, error) {
	panels := []map[string]any{}
	id, y := 1, 0
	for _, section := range panelSections {
		panels = append(panels, map[string]any{"id": id, "type": "row", "title": section.Title, "gridPos": map[string]int{"h": 1, "w": 24, "x": 0, "y": y}})
		id++
		y++
		width, height := 12, 8
		if section.ID == "overview" {
			width, height = 3, 4
		}
		for index, panel := range section.Panels {
			perRow := 24 / width
			panels = append(panels, grafanaPanel(panel, id, map[string]int{"h": height, "w": width, "x": index % perRow * width, "y": y + index/perRow*height}))
			id++
		}
		y += (len(section.Panels) + 24/width - 1) / (24 / width) * height
	}
	variable := func(name, label, query string, hide int) map[string]any {
		return map[string]any{"name": name, "label": label, "type": "query", "hide": hide, "refresh": 2, "sort": 1, "datasource": map[string]string{"type": "prometheus", "uid": "${DS_PROMETHEUS}"}, "query": map[string]any{"query": query, "refId": "var"}, "definition": query}
	}
	return json.MarshalIndent(map[string]any{
		"__inputs": []map[string]string{{"name": "DS_PROMETHEUS", "label": "Prometheus", "type": "datasource", "pluginId": "prometheus", "pluginName": "Prometheus"}},
		"title":    "Server Panel hosts", "uid": "server-panel-hosts", "tags": []string{"server-panel", "node"}, "schemaVersion": 39, "version": 1, "refresh": "30s", "time": map[string]string{"from": "now-6h", "to": "now"},
		"templating": map[string]any{"list": []map[string]any{
			variable("host", "Host", `label_values(server_panel_host_online, host_name)`, 0),
			variable("host_id", "Host ID", `label_values(server_panel_host_online{host_name="$host"}, host_id)`, 2),
		}},
		"panels": panels,
	}, "", "  ")
}

func grafanaPanel(panel Panel, id int, position map[string]int) map[string]any {
	defaults := map[string]any{"unit": grafanaUnits[panel.Unit]}
	if panel.Max > 0 {
		defaults["min"], defaults["max"] = 0, panel.Max
	}
	custom := map[string]any{"fillOpacity": 12, "showPoints": "never", "lineWidth": 1}
	if panel.Stack {
		custom["stacking"] = map[string]string{"mode": "normal"}
		custom["fillOpacity"] = 40
	}
	defaults["custom"] = custom
	targets := []map[string]any{}
	overrides := []map[string]any{}
	for index, query := range panel.Queries {
		refID := string(rune('A' + index))
		expr := strings.ReplaceAll(fillHost(query.Expr, `host_id="$host_id"`), "$r", "$__rate_interval")
		targets = append(targets, map[string]any{"refId": refID, "expr": expr, "legendFormat": legendField.ReplaceAllString(query.Legend, "{{$1}}"), "datasource": map[string]string{"type": "prometheus", "uid": "${DS_PROMETHEUS}"}})
		if query.Negate {
			overrides = append(overrides, map[string]any{"matcher": map[string]string{"id": "byFrameRefID", "options": refID}, "properties": []map[string]string{{"id": "custom.transform", "value": "negative-Y"}}})
		}
	}
	out := map[string]any{"id": id, "title": panel.Title, "description": panel.Help, "gridPos": position, "targets": targets, "fieldConfig": map[string]any{"defaults": defaults, "overrides": overrides}, "datasource": map[string]string{"type": "prometheus", "uid": "${DS_PROMETHEUS}"}}
	if panel.Kind == "stat" {
		out["type"] = "stat"
		delete(custom, "stacking")
		defaults["thresholds"] = grafanaThresholds(panel)
		out["options"] = map[string]any{"graphMode": "area", "colorMode": "value", "reduceOptions": map[string]any{"calcs": []string{"lastNotNull"}}}
		return out
	}
	out["type"] = "timeseries"
	out["options"] = map[string]any{"legend": map[string]any{"displayMode": "table", "placement": "bottom", "calcs": []string{"lastNotNull", "mean", "max"}}, "tooltip": map[string]string{"mode": "multi", "sort": "desc"}}
	return out
}

func grafanaThresholds(panel Panel) map[string]any {
	steps := []map[string]any{{"color": "green", "value": nil}}
	if panel.Warn > 0 {
		steps = append(steps, map[string]any{"color": "orange", "value": panel.Warn})
	}
	if panel.Crit > 0 {
		steps = append(steps, map[string]any{"color": "red", "value": panel.Crit})
	}
	return map[string]any{"mode": "absolute", "steps": steps}
}
