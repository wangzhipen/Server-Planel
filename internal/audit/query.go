package audit

import (
	"strconv"
	"strings"
	"time"
)

// Categories group action codes for the audit page's filter; an action
// belongs to the first category whose prefix it starts with.
var Categories = map[string][]string{
	"account":  {"auth.", "user.", "session.", "mfa.", "account."},
	"host":     {"host.", "host_operation.", "agent.", "service.", "process.", "cron.", "probe.", "portmap."},
	"terminal": {"terminal.", "remote_desktop.", "desktop."},
	"files":    {"file.", "transfer."},
	"website":  {"website.", "host_operation.website."},
	"software": {"software.", "docker.", "compose.", "app.", "market.", "host_operation.market."},
	"security": {"security.", "firewall."},
	"backup":   {"backup.", "restore."},
	"ai":       {"ai.", "mcp.", "provider."},
	"system":   {"settings.", "panel.", "audit.", "notification.", "license.", "plugin."},
}

// systemNoise are high-volume records that say nothing a person did: the
// gateway's per-request rows, inventory refreshes, socket admissions, file
// browsing and the closing half of sessions. They are hidden unless asked for.
var systemNoise = []string{
	"api.v8.request", "host.inventory.refresh", "ws.v8.connect",
	"file.agent.list", "file.agent.stat", "file.agent.drives", "file.agent.capabilities", "file.agent.read",
	"file.agent.session.open", "file.agent.session.close",
	"terminal.agent.shell.session.close", "remote_desktop.session.close",
	// The service.* entry already records these; this is the step underneath.
	"host_operation.services.start", "host_operation.services.stop", "host_operation.services.restart",
	"host_operation.services.reload", "host_operation.services.enable", "host_operation.services.disable",
}

// SensitivePatterns are SQL LIKE patterns (lower case) for actions worth a
// second look: deleting, credentials and accounts, security settings, panel
// settings, restores and rollbacks, and commands run on hosts. The audit
// page highlights the same list (frontend/src/pages/audit-format.ts).
var SensitivePatterns = []string{
	"%delete%", "%remove%", "%purge%", "%uninstall%", "%rmdir%",
	"%password%", "%api_token%", "%token.create%", "user.%", "%grant%", "mfa.%",
	"security.policy%", "security.guard%", "security.tamper%", "security.whitelist%", "security.exception%", "security.host.%", "settings.panel_migration.%", "settings.panel_diagnostics.%", "%firewall%",
	"settings.%", "panel.%", "%restore%", "%rollback%",
	"%host_exec%", "ai.action.auto%", "%chmod%",
}

var sensitiveSQL = func() string {
	parts := make([]string, 0, len(SensitivePatterns))
	for _, pattern := range SensitivePatterns {
		parts = append(parts, "LOWER(action) LIKE '"+pattern+"'")
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}()

// IsSensitive reports whether action matches one of SensitivePatterns.
func IsSensitive(action string) bool {
	action = strings.ToLower(action)
	for _, pattern := range SensitivePatterns {
		if likeMatch(pattern, action) {
			return true
		}
	}
	return false
}

// likeMatch is SQL LIKE with % only.
func likeMatch(pattern, value string) bool {
	parts := strings.Split(pattern, "%")
	if !strings.HasPrefix(value, parts[0]) {
		return false
	}
	value = value[len(parts[0]):]
	last := len(parts) - 1
	for index := 1; index < last; index++ {
		at := strings.Index(value, parts[index])
		if at < 0 {
			return false
		}
		value = value[at+len(parts[index]):]
	}
	if last == 0 {
		return value == ""
	}
	return strings.HasSuffix(value, parts[last])
}

// IsNoise reports whether action is one of the high-volume records that say
// nothing a person did.
func IsNoise(action string) bool {
	for _, noise := range systemNoise {
		if action == noise {
			return true
		}
	}
	return false
}

// Summary counts what a filtered audit view holds.
type Summary struct {
	Total   int `json:"total"`
	Failed  int `json:"failed"`
	Logins  int `json:"logins"`
	Users   int `json:"users"`
	Hosts   int `json:"hosts"`
	Changes int `json:"changes"`
	// Sensitive counts actions matching SensitivePatterns.
	Sensitive int `json:"sensitive"`
}

// conditions renders the filter as " AND …" clauses with "?" placeholders;
// timeArg converts a time to what the store compares created_at with.
func (filter Filter) conditions(timeArg func(time.Time) any) (string, []any) {
	var clause strings.Builder
	args := []any{}
	add := func(sql string, values ...any) {
		clause.WriteString(" AND " + sql)
		args = append(args, values...)
	}
	if filter.UserID != "" {
		add("user_id=?", filter.UserID)
	}
	if filter.HostID != "" {
		add("host_id=?", filter.HostID)
	}
	if filter.Action != "" {
		add("action=?", filter.Action)
	}
	switch filter.Outcome {
	case "":
	case "failed":
		add("outcome IN (?,?,?)", FailedOutcomes[0], FailedOutcomes[1], FailedOutcomes[2])
	default:
		add("outcome=?", filter.Outcome)
	}
	for _, excluded := range excludedActions(filter.ExcludeAction) {
		add("action<>?", excluded)
	}
	if !filter.Since.IsZero() {
		add("created_at>=?", timeArg(filter.Since.UTC()))
	}
	if !filter.Until.IsZero() {
		add("created_at<?", timeArg(filter.Until.UTC()))
	}
	if prefixes := Categories[filter.Category]; len(prefixes) > 0 {
		parts := make([]string, 0, len(prefixes))
		for _, prefix := range prefixes {
			parts = append(parts, "action LIKE ?")
			args = append(args, prefix+"%")
		}
		clause.WriteString(" AND (" + strings.Join(parts, " OR ") + ")")
	}
	if filter.Sensitive {
		clause.WriteString(" AND " + sensitiveSQL)
	}
	if !filter.IncludeSystem && filter.Action == "" {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(systemNoise)), ",")
		clause.WriteString(" AND action NOT IN (" + placeholders + ")")
		for _, action := range systemNoise {
			args = append(args, action)
		}
		// Engines run probes and upgrades on Windows hosts as PowerShell
		// commands every few minutes; on Linux hosts those are not recorded.
		clause.WriteString(" AND NOT (action='host_operation.exec.powershell' AND COALESCE(user_id,'') IN ('probe-engine','agent-upgrade'))")
	}
	if query := strings.ToLower(strings.TrimSpace(filter.Query)); query != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(query) + "%"
		add("(LOWER(action) LIKE ? OR LOWER(target) LIKE ? OR LOWER(message) LIKE ? OR LOWER(username) LIKE ?)", like, like, like, like)
	}
	return clause.String(), args
}

var summarySelect = `SELECT COUNT(*),
	COALESCE(SUM(CASE WHEN outcome IN ('failed','denied','unverified') THEN 1 ELSE 0 END),0),
	COALESCE(SUM(CASE WHEN action='auth.login' THEN 1 ELSE 0 END),0),
	COUNT(DISTINCT user_id),
	COUNT(DISTINCT host_id),
	COALESCE(SUM(CASE WHEN action NOT LIKE 'auth.%' AND action NOT LIKE '%.session.%' AND action NOT LIKE '%.test' THEN 1 ELSE 0 END),0),
	COALESCE(SUM(CASE WHEN ` + sensitiveSQL + ` THEN 1 ELSE 0 END),0)
	FROM audit_events WHERE 1=1`

// dollarPlaceholders turns "?" placeholders into Postgres "$n".
func dollarPlaceholders(query string) string {
	var out strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			out.WriteString("$" + strconv.Itoa(n))
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}
