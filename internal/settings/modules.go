package settings

import (
	"context"
	"database/sql"
	"encoding/json"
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
	// SSO and AuditKeep are settings sections rather than pages: single
	// sign-on (Settings → Security) and audit keeping (the audit page's
	// archive, seals and evidence view). Audit records and seals are made
	// either way; the switch only shows or hides their screens.
	SSO       bool `json:"sso"`
	AuditKeep bool `json:"auditKeep"`
}

// laterSwitches are the switches added after the first ones. A panel that
// saved its switches before they existed gets them from use, once.
var laterSwitches = []struct {
	key    string
	inUse  func(ctx context.Context, s *Service, db *sql.DB) bool
	turnOn func(*Modules)
}{
	{"sso", ssoInUse, func(m *Modules) { m.SSO = true }},
	{"auditKeep", auditKeepInUse, func(m *Modules) { m.AuditKeep = true }},
}

// ssoInUse: an OIDC provider or an LDAP directory is turned on.
func ssoInUse(ctx context.Context, s *Service, _ *sql.DB) bool {
	var config struct {
		OIDC struct {
			Enabled bool `json:"enabled"`
		} `json:"oidc"`
		LDAP struct {
			Enabled bool `json:"enabled"`
		} `json:"ldap"`
	}
	found, err := s.getJSON(ctx, "auth.sso", &config)
	return err == nil && found && (config.OIDC.Enabled || config.LDAP.Enabled)
}

// auditKeepInUse: audit segments were archived to an off-panel target (the
// daily seals are made on every panel, so they are no sign).
func auditKeepInUse(ctx context.Context, _ *Service, db *sql.DB) bool {
	if db == nil {
		return false
	}
	var one int
	return db.QueryRowContext(ctx, "SELECT 1 FROM audit_archive LIMIT 1").Scan(&one) == nil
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
	query  string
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
	if err != nil {
		return value, false, err
	}
	if found {
		// Saved before the later switches existed: settle those from use.
		var present map[string]json.RawMessage
		if _, err := s.getJSON(ctx, modulesKey, &present); err != nil {
			return value, false, err
		}
		missing := false
		for _, item := range laterSwitches {
			if _, ok := present[item.key]; !ok {
				missing = true
				if item.inUse(ctx, s, db) {
					item.turnOn(&value)
				}
			}
		}
		if !missing {
			return value, false, nil
		}
		return value, true, s.setJSON(ctx, modulesKey, value)
	}
	for _, item := range laterSwitches {
		if item.inUse(ctx, s, db) {
			item.turnOn(&value)
		}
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
