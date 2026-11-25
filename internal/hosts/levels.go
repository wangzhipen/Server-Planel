package hosts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Level is what a user may do on one host. A user's effective level on a
// host is the lower of what their role allows and the strongest grant they
// hold for it (directly or through a host group); expired grants count as
// none. Every host route, service and AI tool asks the same question.
type Level int

const (
	LevelNone Level = iota
	// LevelView reads metrics, lists, logs and settings.
	LevelView
	// LevelOperate makes changes: start and stop services, edit files and
	// cron, create websites and databases, install software.
	LevelOperate
	// LevelManage also deletes and uninstalls, kills processes, closes ports
	// and opens a root terminal.
	LevelManage
)

// Roles. RoleMember is shown as 运维人员 (operator); RoleUser is a regular
// user whose grants never go beyond operate.
const (
	RoleAdmin    = "admin"
	RoleMember   = "member"
	RoleUser     = "user"
	RoleReadOnly = "readonly"
	// RoleAuditor (审计员, LA5) only reads audit records, logs, recordings
	// and reports, on every host, and changes nothing.
	RoleAuditor = "auditor"
)

// SeesAudit says a role reads every host's audit records: administrators
// and auditors.
func SeesAudit(role string) bool { return role == RoleAdmin || role == RoleAuditor }

// ErrLevel wraps ErrDenied, so every handler that maps a denied host to 403
// does the same for too little permission.
var ErrLevel = fmt.Errorf("%w: your permission on this host does not allow this action", ErrDenied)

// LevelChecker is implemented by AccessResolver; services that only hold
// a narrower host-access interface use it when it is there.
type LevelChecker interface {
	HostLevel(user User, hostID string) (Level, error)
}

// RequireLevel checks need through access when it can tell levels apart;
// otherwise only administrators pass a change (the old rule).
func RequireLevel(access any, user User, hostID string, need Level) error {
	if need <= LevelView || user.Role == RoleAdmin {
		return nil
	}
	checker, ok := access.(LevelChecker)
	if !ok {
		return ErrLevel
	}
	level, err := checker.HostLevel(user, hostID)
	if err != nil {
		return err
	}
	if level < need {
		return ErrLevel
	}
	return nil
}

func (l Level) String() string {
	switch l {
	case LevelView:
		return "view"
	case LevelOperate:
		return "operate"
	case LevelManage:
		return "manage"
	}
	return "none"
}

// ParseLevel reads a stored or submitted level; unknown values are none.
func ParseLevel(value string) Level {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "view", "read", "readonly":
		return LevelView
	case "operate", "write":
		return LevelOperate
	case "manage", "admin":
		return LevelManage
	}
	return LevelNone
}

// RoleCap is the most a role may do on any host.
func RoleCap(role string) Level {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case RoleAdmin, RoleMember:
		return LevelManage
	case RoleUser:
		return LevelOperate
	case RoleReadOnly, RoleAuditor:
		return LevelView
	}
	return LevelNone
}

// GrantLevelFunc returns the strongest live grant a user holds for a host.
type GrantLevelFunc func(userID, hostID string) (Level, error)

func (r *AccessResolver) grantLevel(userID, hostID string) (Level, error) {
	if r.levels != nil {
		return r.levels(userID, hostID)
	}
	allowed, err := r.allowed(userID, hostID)
	if err != nil || !allowed {
		return LevelNone, err
	}
	// Grants made before levels existed operate.
	return LevelOperate, nil
}

// HostLevel is the user's effective level on a host (none when the host is
// missing or disabled).
func (r *AccessResolver) HostLevel(user User, hostID string) (Level, error) {
	if r == nil || r.repository == nil {
		return LevelNone, ErrDenied
	}
	host, err := r.repository.Get(hostID)
	if err != nil || !host.Enabled {
		return LevelNone, nil
	}
	if user.Role == RoleAdmin {
		return LevelManage, nil
	}
	if user.Role == RoleAuditor {
		return LevelView, nil
	}
	grant, err := r.grantLevel(user.ID, hostID)
	if err != nil {
		return LevelNone, err
	}
	if cap := RoleCap(user.Role); grant > cap {
		grant = cap
	}
	return grant, nil
}

// AuthorizeLevel returns the host when the user holds at least need on it.
// A user without any access gets ErrDenied; one with too little gets
// ErrLevel, so the caller can explain what is missing.
func (r *AccessResolver) AuthorizeLevel(user User, hostID string, need Level) (Host, error) {
	host, err := r.AuthorizeHost(user, hostID)
	if err != nil {
		return Host{}, err
	}
	level, err := r.HostLevel(user, hostID)
	if err != nil {
		return Host{}, err
	}
	if level < need {
		return Host{}, ErrLevel
	}
	return host, nil
}

// SQL grant lookups: direct grants, host-group grants (for every host bound
// to the group) and the legacy access table; expired grants are ignored.
func sqlGrantLevel(database *sql.DB, placeholder func(int) string) GrantLevelFunc {
	direct := "SELECT level, expires_at FROM user_host_permissions WHERE user_id=" + placeholder(1) + " AND host_id=" + placeholder(2)
	group := "SELECT g.level, g.expires_at FROM user_host_group_permissions g JOIN host_group_bindings b ON b.group_id=g.group_id WHERE g.user_id=" + placeholder(1) + " AND b.host_id=" + placeholder(2)
	legacy := "SELECT 1 FROM user_host_access WHERE user_id=" + placeholder(1) + " AND host_id=" + placeholder(2)
	// Without the level columns (a schema not yet upgraded) a grant operates.
	fallback := map[string]string{
		direct: "SELECT 'operate', NULL FROM user_host_permissions WHERE user_id=" + placeholder(1) + " AND host_id=" + placeholder(2),
		group:  "SELECT 'operate', NULL FROM user_host_group_permissions g JOIN host_group_bindings b ON b.group_id=g.group_id WHERE g.user_id=" + placeholder(1) + " AND b.host_id=" + placeholder(2),
	}
	return func(userID, hostID string) (Level, error) {
		best := LevelNone
		modernGrant := false
		now := time.Now()
		for _, query := range []string{direct, group} {
			rows, err := database.Query(query, userID, hostID)
			if err != nil && isMissingColumn(err) {
				rows, err = database.Query(fallback[query], userID, hostID)
			}
			if err != nil {
				if isMissingSQLiteTable(err) || isMissingColumn(err) {
					continue
				}
				return LevelNone, err
			}
			for rows.Next() {
				modernGrant = true
				var level sql.NullString
				var expires any
				if err := rows.Scan(&level, &expires); err != nil {
					rows.Close()
					return LevelNone, err
				}
				if until, ok := grantExpiry(expires); ok && until.Before(now) {
					continue
				}
				value := ParseLevel(level.String)
				if !level.Valid || level.String == "" {
					value = LevelOperate
				}
				if value > best {
					best = value
				}
			}
			rowErr := rows.Err()
			rows.Close()
			if rowErr != nil {
				return LevelNone, rowErr
			}
		}
		// An expired or restrictive modern grant must never revive a stale
		// legacy operate grant. Legacy fallback is only for unmigrated users.
		if modernGrant {
			return best, nil
		}
		var one int
		err := database.QueryRow(legacy, userID, hostID).Scan(&one)
		if err == nil {
			return LevelOperate, nil
		}
		if errors.Is(err, sql.ErrNoRows) || isMissingSQLiteTable(err) {
			return LevelNone, nil
		}
		return LevelNone, err
	}
}

// grantExpiry reads expires_at as PostgreSQL (time) or SQLite (text) returns it.
func grantExpiry(value any) (time.Time, bool) {
	switch typed := value.(type) {
	case time.Time:
		return typed, !typed.IsZero()
	case string:
		return parseGrantTime(typed)
	case []byte:
		return parseGrantTime(string(typed))
	}
	return time.Time{}, false
}

func parseGrantTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05.999999999-07",
		"2006-01-02 15:04:05-07",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

func isMissingColumn(err error) bool {
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "no such column") || (strings.Contains(text, "column") && strings.Contains(text, "does not exist"))
}

// AccessSchema adds grant levels and expiry to the grant tables (PostgreSQL,
// idempotent; the panel runs it at startup).
var AccessSchema = []string{
	`ALTER TABLE user_host_permissions ADD COLUMN IF NOT EXISTS level text NOT NULL DEFAULT 'operate'`,
	`ALTER TABLE user_host_permissions ADD COLUMN IF NOT EXISTS expires_at timestamptz`,
	`ALTER TABLE user_host_group_permissions ADD COLUMN IF NOT EXISTS level text NOT NULL DEFAULT 'operate'`,
	`ALTER TABLE user_host_group_permissions ADD COLUMN IF NOT EXISTS expires_at timestamptz`,
}

// EnsureAccessSchema applies AccessSchema.
func EnsureAccessSchema(ctx context.Context, database *sql.DB) error {
	for _, statement := range AccessSchema {
		if _, err := database.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}
