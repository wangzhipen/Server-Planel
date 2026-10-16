package database

import (
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// PostgreSQL management statements, run with psql --tuples-only --no-align
// against the "postgres" database. Rows that carry two columns are joined
// with chr(9) so ParseResponse can split them the same way as MySQL output.

func pgIdentifier(value string) string { return `"` + strings.ReplaceAll(value, `"`, `""`) + `"` }
func pgString(value string) string {
	return "'" + strings.NewReplacer("'", "''", "\x00", "").Replace(value) + "'"
}

var postgresManagementActions = map[string]bool{
	"create_database": true, "delete_database": true, "list_users": true, "list_permissions": true,
	"create_user": true, "update_user_password": true, "delete_user": true, "grant": true, "revoke": true,
}

// PostgresSQL returns the statement for a PostgreSQL management action, or
// "" when the action is not one.
func PostgresSQL(request protocol.DatabaseRequest) string {
	database, user := pgIdentifier(request.Database), pgIdentifier(request.User)
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
	case "create_database":
		return "CREATE DATABASE " + database
	case "delete_database":
		return "DROP DATABASE " + database
	case "list_users":
		return "SELECT rolname || chr(9) || CASE WHEN rolsuper THEN 'superuser' ELSE 'login' END FROM pg_roles WHERE rolcanlogin AND rolname !~ '^pg_' ORDER BY rolname"
	case "list_permissions":
		return "SELECT 'OWNER ' || datname FROM pg_database d JOIN pg_roles r ON r.oid = d.datdba WHERE r.rolname = " + pgString(request.User) + " AND NOT d.datistemplate UNION ALL SELECT 'GRANT ' || datname FROM pg_database WHERE NOT datistemplate AND datacl::text LIKE " + pgString("%"+request.User+"=%") + " ORDER BY 1"
	case "create_user":
		return "CREATE ROLE " + user + " LOGIN PASSWORD " + pgString(request.Password)
	case "update_user_password":
		return "ALTER ROLE " + user + " PASSWORD " + pgString(request.Password)
	case "delete_user":
		return "DROP ROLE " + user
	case "grant":
		// Database-level "all privileges" does not reach the tables inside;
		// owning the database does, which is what "give this app its own
		// database" means in practice.
		return "GRANT ALL PRIVILEGES ON DATABASE " + database + " TO " + user + "; ALTER DATABASE " + database + " OWNER TO " + user
	case "revoke":
		return "REVOKE ALL PRIVILEGES ON DATABASE " + database + " FROM " + user
	}
	return ""
}
