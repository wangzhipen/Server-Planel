// Package auditrules is the small built-in set of detection rules over the
// audit trail (log audit design 7.2, LA4): brute force, a login after
// failures, logins from new places, root logins, account changes and
// container shells from outside the panel, cleared logs, gaps, silent
// Agents, ledger mismatches, clock jumps, error surges, website attacks and
// integrity changes. Each hit is a finding; findings go to the alert hub or
// to the duty card, and they are kept for the weekly report.
package auditrules

import (
	"errors"
	"sort"
)

// Rule ids.
const (
	RuleBruteForce      = "brute_force"
	RuleFailThenSuccess = "fail_then_success"
	RuleNewOrigin       = "new_origin"
	RuleRootLogin       = "root_login"
	RuleOutsideAccount  = "outside_account"
	RuleLogCleared      = "log_cleared"
	RuleLogGap          = "log_gap"
	RuleAgentSilent     = "agent_silent"
	RuleLedger          = "ledger_mismatch"
	RuleClockJump       = "clock_jump"
	RuleErrorSurge      = "error_surge"
	RuleWebAttack       = "web_attack"
	RuleContainerExec   = "container_exec"
	RuleIntegrity       = "integrity_outside"
	// RuleK8sOutside is a sensitive Kubernetes change made outside the
	// panel: RBAC, Secret reads, exec, or a write to a Secret, Ingress or
	// NetworkPolicy by kubectl or another tool (LA6).
	RuleK8sOutside = "k8s_outside"
	// RuleBulkDelete is a bulk delete in a guarded directory (LA8).
	RuleBulkDelete = "bulk_delete"
	// RuleDBDelete is a DROP, TRUNCATE or mass DELETE in a database (LA8b).
	RuleDBDelete = "db_delete"
)

// Where a finding goes.
const (
	RouteAlert  = "alert"  // the alert hub (and its channels)
	RouteDecide = "decide" // the duty card, "needs you"
	RouteWatch  = "watch"  // the duty card, "watching"
)

// Levels.
const (
	LevelCritical = "critical"
	LevelWarning  = "warning"
	LevelInfo     = "info"
)

// Rule describes one rule and its defaults.
type Rule struct {
	ID    string `json:"id"`
	Route string `json:"route"`
	Level string `json:"level"`
	// Tunable says which of Threshold, Window and Factor the rule uses.
	Tunable []string `json:"tunable"`
	Default Setting  `json:"default"`
}

// Setting is how one rule is set. Threshold, Window (minutes) and Factor
// mean what the rule says: brute force counts Threshold failures within
// Window; web attacks Threshold 404s within Window or Factor attack hits
// within an hour; error surges need Threshold errors and Factor times the
// usual; a silent Agent is one quiet for Threshold minutes.
type Setting struct {
	Enabled   bool `json:"enabled"`
	Threshold int  `json:"threshold,omitempty"`
	Window    int  `json:"window,omitempty"`
	Factor    int  `json:"factor,omitempty"`
}

// Rules in display order.
var Rules = []Rule{
	{ID: RuleBruteForce, Route: RouteAlert, Level: LevelWarning, Tunable: []string{"threshold", "window"}, Default: Setting{Enabled: true, Threshold: 20, Window: 10}},
	{ID: RuleFailThenSuccess, Route: RouteDecide, Level: LevelWarning, Tunable: []string{"threshold", "window"}, Default: Setting{Enabled: true, Threshold: 5, Window: 60}},
	{ID: RuleNewOrigin, Route: RouteWatch, Level: LevelInfo, Default: Setting{Enabled: true}},
	{ID: RuleRootLogin, Route: RouteWatch, Level: LevelInfo, Default: Setting{Enabled: true}},
	{ID: RuleOutsideAccount, Route: RouteDecide, Level: LevelWarning, Default: Setting{Enabled: true}},
	{ID: RuleLogCleared, Route: RouteAlert, Level: LevelCritical, Default: Setting{Enabled: true}},
	{ID: RuleLogGap, Route: RouteAlert, Level: LevelWarning, Default: Setting{Enabled: true}},
	{ID: RuleAgentSilent, Route: RouteAlert, Level: LevelWarning, Tunable: []string{"threshold"}, Default: Setting{Enabled: true, Threshold: 10}},
	{ID: RuleLedger, Route: RouteAlert, Level: LevelCritical, Default: Setting{Enabled: true}},
	{ID: RuleClockJump, Route: RouteWatch, Level: LevelInfo, Default: Setting{Enabled: true}},
	{ID: RuleErrorSurge, Route: RouteAlert, Level: LevelWarning, Tunable: []string{"threshold", "factor"}, Default: Setting{Enabled: true, Threshold: 20, Factor: 5}},
	{ID: RuleWebAttack, Route: RouteAlert, Level: LevelWarning, Tunable: []string{"threshold", "window", "factor"}, Default: Setting{Enabled: true, Threshold: 100, Window: 5, Factor: 10}},
	{ID: RuleContainerExec, Route: RouteWatch, Level: LevelInfo, Default: Setting{Enabled: true}},
	{ID: RuleIntegrity, Route: RouteDecide, Level: LevelWarning, Default: Setting{Enabled: true}},
	{ID: RuleK8sOutside, Route: RouteDecide, Level: LevelWarning, Default: Setting{Enabled: true}},
	{ID: RuleBulkDelete, Route: RouteDecide, Level: LevelWarning, Default: Setting{Enabled: true}},
	{ID: RuleDBDelete, Route: RouteDecide, Level: LevelWarning, Default: Setting{Enabled: true}},
}

func ruleByID(id string) (Rule, bool) {
	for _, rule := range Rules {
		if rule.ID == id {
			return rule, true
		}
	}
	return Rule{}, false
}

// Config is every rule's setting plus the weekly report switch.
type Config struct {
	Rules        map[string]Setting `json:"rules"`
	WeeklyReport bool               `json:"weeklyReport"`
}

// DefaultConfig is what a new panel starts with.
func DefaultConfig() Config {
	config := Config{Rules: map[string]Setting{}, WeeklyReport: true}
	for _, rule := range Rules {
		config.Rules[rule.ID] = rule.Default
	}
	return config
}

// ErrInvalid is a setting out of range.
var ErrInvalid = errors.New("detection rule setting is invalid")

// normalize fills missing rules from the defaults and checks the ranges.
func normalize(config Config) (Config, error) {
	out := DefaultConfig()
	out.WeeklyReport = config.WeeklyReport
	for id, setting := range config.Rules {
		rule, ok := ruleByID(id)
		if !ok {
			return out, ErrInvalid
		}
		merged := rule.Default
		merged.Enabled = setting.Enabled
		for _, name := range rule.Tunable {
			switch name {
			case "threshold":
				if setting.Threshold < 1 || setting.Threshold > 100000 {
					return out, ErrInvalid
				}
				merged.Threshold = setting.Threshold
			case "window":
				if setting.Window < 1 || setting.Window > 1440 {
					return out, ErrInvalid
				}
				merged.Window = setting.Window
			case "factor":
				if setting.Factor < 1 || setting.Factor > 1000 {
					return out, ErrInvalid
				}
				merged.Factor = setting.Factor
			}
		}
		out.Rules[id] = merged
	}
	return out, nil
}

// RuleIDs lists the rule ids, sorted, for checks.
func RuleIDs() []string {
	ids := make([]string, 0, len(Rules))
	for _, rule := range Rules {
		ids = append(ids, rule.ID)
	}
	sort.Strings(ids)
	return ids
}
