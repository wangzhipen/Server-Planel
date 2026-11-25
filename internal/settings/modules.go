package settings

import (
	"context"
	"database/sql"
)

// modulesKey stores which heavy modules the panel's interface shows.
const modulesKey = "ui.modules"

// Modules says which heavy modules the panel's interface shows: Kubernetes,
// the VM lab, MCP (AI capabilities and connectors) and plugins. A panel run by
// one person rarely needs them, so each is off until an administrator turns
// it on in Settings. It is a panel-wide setting, the same on every device and
// in the Windows client.
//
// Hiding is an interface matter only: a module that is off keeps its routes,
// its data and its APIs (the gateway still answers them with the usual
// permission checks); its navigation entries, search and launcher entries and
// dashboard cards are left out, and its address shows a notice instead.
type Modules struct {
	K8s     bool `json:"k8s"`
	VMLab   bool `json:"vmlab"`
	MCP     bool `json:"mcp"`
	Plugins bool `json:"plugins"`
}

// Modules returns the saved module switches; never saved means all off
// (SeedModulesFromUse saves them at start-up on a panel that used a module
// before the switches existed).
func (s *Service) Modules(ctx context.Context) (Modules, error) {
	value := Modules{}
	_, err := s.getJSON(ctx, modulesKey, &value)
	return value, err
}

// SaveModules stores the module switches.
func (s *Service) SaveModules(ctx context.Context, value Modules) (Modules, error) {
	return value, s.setJSON(ctx, modulesKey, value)
}

// moduleUseQueries tell whether a panel already uses a module: a Kubernetes
// cluster, a VM lab instance, or a plugin someone installed (built-in plugins
// do not count). MCP has no such sign (its connectors are seeded), so it
// stays off.
var moduleUseQueries = []struct {
	query string
	turnOn func(*Modules)
}{
	{"SELECT 1 FROM k8s_clusters LIMIT 1", func(m *Modules) { m.K8s = true }},
	{"SELECT 1 FROM vmlab_instances LIMIT 1", func(m *Modules) { m.VMLab = true }},
	{"SELECT 1 FROM plugins WHERE NOT built_in LIMIT 1", func(m *Modules) { m.Plugins = true }},
}

// SeedModulesFromUse runs once, on a panel where the switches were never
// saved: a module the panel already uses is turned on, so upgrading does not
// hide a cluster, a VM or a plugin someone relies on. A fresh panel saves all
// off. Once saved (here or by an administrator) it does nothing.
func (s *Service) SeedModulesFromUse(ctx context.Context, db *sql.DB) (Modules, bool, error) {
	value := Modules{}
	found, err := s.getJSON(ctx, modulesKey, &value)
	if err != nil || found {
		return value, false, err
	}
	if db != nil {
		for _, item := range moduleUseQueries {
			var one int
			// A missing table (the module never started) reads as unused.
			if db.QueryRowContext(ctx, item.query).Scan(&one) == nil {
				item.turnOn(&value)
			}
		}
	}
	return value, true, s.setJSON(ctx, modulesKey, value)
}
