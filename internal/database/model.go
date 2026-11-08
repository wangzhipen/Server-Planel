// Package database owns the closed MySQL/MariaDB management contract.
package database

import (
	"errors"
	"path"
	"strings"
	"unicode"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

var (
	ErrInvalid     = errors.New("database request is invalid")
	ErrUnavailable = errors.New("database executor is unavailable")
	// ErrNotInstalled distinguishes a reachable host from a host that does not
	// have the selected database client/server installed. Callers can present
	// an actionable capability state instead of a generic panel outage.
	ErrNotInstalled   = errors.New("database engine is not installed")
	ErrDenied         = errors.New("database access denied")
	ErrBackupNotFound = errors.New("database backup does not exist")
)

var allowedActions = map[string]struct{}{
	"status": {}, "size": {}, "list_databases": {}, "create_database": {}, "delete_database": {},
	"list_users": {}, "create_user": {}, "update_user_password": {}, "delete_user": {},
	"grant": {}, "revoke": {}, "list_permissions": {}, "backup": {}, "restore": {},
	"ops_overview": {}, "ops_processes": {}, "ops_tables": {}, "ops_kill": {}, "ops_optimize": {}, "ops_analyze": {}, "ops_check": {},
}

func NormalizeEngine(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "postgres" || value == "postgresql" {
		return "postgresql"
	}
	if value == "mariadb" {
		return value
	}
	if value == "mysql" {
		return value
	}
	return ""
}

func SafeIdentifier(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 64 {
		return false
	}
	for _, char := range value {
		if !(char == '_' || char == '$' || unicode.IsLetter(char) || unicode.IsDigit(char)) {
			return false
		}
	}
	return true
}

func SafePassword(value string) bool {
	if value == "" || len(value) > 256 {
		return false
	}
	for _, char := range value {
		if char == '\x00' || char == '\r' || char == '\n' {
			return false
		}
	}
	return true
}

func SafeBackupPath(value string, roots []string) bool {
	value = path.Clean(strings.TrimSpace(value))
	if value == "." || !path.IsAbs(value) {
		return false
	}
	for _, root := range roots {
		root = path.Clean(strings.TrimSpace(root))
		if root == "" {
			continue
		}
		if root == "/" && path.IsAbs(value) || value == root || strings.HasPrefix(value, strings.TrimRight(root, "/")+"/") {
			return true
		}
	}
	return false
}

func ValidateRequest(request protocol.DatabaseRequest, backupRoots []string) error {
	if _, ok := allowedActions[strings.ToLower(strings.TrimSpace(request.Action))]; !ok && !RowAction(request.Action) && request.Action != SQLAction {
		return ErrInvalid
	}
	if NormalizeEngine(request.Engine) == "" {
		return ErrInvalid
	}
	if request.Port == 0 {
		request.Port = 3306
	}
	if request.Port < 1 || request.Port > 65535 || !SafeIdentifier(request.AdminUsername) || request.AdminPassword != "" && !SafePassword(request.AdminPassword) {
		return ErrInvalid
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	engine := NormalizeEngine(request.Engine)
	if RowAction(action) {
		return validateRows(request)
	}
	if action == SQLAction {
		return validateSQL(request)
	}
	if engine == "postgresql" {
		switch action {
		case "status", "size", "list_databases", "backup", "restore":
		default:
			if !postgresManagementActions[action] {
				return ErrInvalid
			}
			// Database privileges in PostgreSQL are not MySQL's table-level
			// set; the panel offers connect, read, read/write and ownership.
			if (action == "grant" || action == "revoke") && !postgresLevels[PostgresLevel(request.Permission)] {
				return ErrInvalid
			}
		}
	}
	if request.Database != "" && !SafeIdentifier(request.Database) || request.User != "" && !SafeIdentifier(request.User) {
		return ErrInvalid
	}
	if opsAction(action) {
		return validateOps(request, action)
	}
	switch action {
	case "size":
		if !SafeIdentifier(request.Database) {
			return ErrInvalid
		}
	case "create_database", "delete_database":
		if !SafeIdentifier(request.Database) || !request.Confirm {
			return ErrInvalid
		}
	case "create_user":
		if !SafeIdentifier(request.User) || !SafePassword(request.Password) || !request.Confirm {
			return ErrInvalid
		}
	case "update_user_password":
		if !SafeIdentifier(request.User) || !SafePassword(request.Password) || !request.Confirm {
			return ErrInvalid
		}
	case "delete_user":
		if !SafeIdentifier(request.User) || !request.Confirm {
			return ErrInvalid
		}
	case "grant":
		if !SafeIdentifier(request.Database) || !SafeIdentifier(request.User) || request.Permission != "" && engine != "postgresql" && !safePermission(request.Permission) || !request.Confirm {
			return ErrInvalid
		}
	case "revoke":
		if !SafeIdentifier(request.Database) || !SafeIdentifier(request.User) || request.Permission != "" && engine != "postgresql" && !safePermission(request.Permission) || !request.Confirm {
			return ErrInvalid
		}
	case "list_permissions":
		if !SafeIdentifier(request.User) {
			return ErrInvalid
		}
	case "backup":
		if !SafeIdentifier(request.Database) || !SafeBackupPath(request.BackupPath, backupRoots) {
			return ErrInvalid
		}
	case "restore":
		if !SafeIdentifier(request.Database) || !SafeIdentifier(request.RestoreDatabase) || !SafeBackupPath(request.BackupPath, backupRoots) || !request.Confirm || !safeSHA256(request.ExpectedSHA256) {
			return ErrInvalid
		}
	}
	return nil
}

// databasePrivileges are the database-level MySQL privileges the panel
// grants and revokes; a request may name several, separated by commas.
var databasePrivileges = map[string]bool{
	"ALL PRIVILEGES": true, "SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true,
	"CREATE": true, "DROP": true, "ALTER": true, "INDEX": true, "REFERENCES": true,
	"CREATE VIEW": true, "SHOW VIEW": true, "TRIGGER": true, "EVENT": true, "EXECUTE": true,
	"CREATE ROUTINE": true, "ALTER ROUTINE": true, "LOCK TABLES": true, "CREATE TEMPORARY TABLES": true,
}

func safePermission(value string) bool {
	items := strings.Split(value, ",")
	if len(items) > len(databasePrivileges) {
		return false
	}
	for _, item := range items {
		item = strings.Join(strings.Fields(strings.ToUpper(item)), " ")
		if !databasePrivileges[item] || item == "ALL PRIVILEGES" && len(items) > 1 {
			return false
		}
	}
	return true
}

func safeSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range strings.ToLower(value) {
		if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'f') {
			return false
		}
	}
	return true
}
