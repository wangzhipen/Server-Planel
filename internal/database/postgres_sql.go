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
		switch PostgresLevel(request.Permission) {
		case "CONNECT":
			return pgResetTables(request.User) + "; GRANT CONNECT, TEMPORARY ON DATABASE " + database + " TO " + user
		case "READ":
			return pgResetTables(request.User) + "; GRANT CONNECT ON DATABASE " + database + " TO " + user + "; GRANT USAGE ON SCHEMA public TO " + user +
				"; GRANT SELECT ON ALL TABLES IN SCHEMA public TO " + user + "; GRANT SELECT ON ALL SEQUENCES IN SCHEMA public TO " + user +
				"; " + pgDefaults("GRANT SELECT ON TABLES TO", request.User) + "; " + pgDefaults("GRANT SELECT ON SEQUENCES TO", request.User)
		case "READWRITE":
			return pgResetTables(request.User) + "; GRANT CONNECT, TEMPORARY ON DATABASE " + database + " TO " + user + "; GRANT USAGE ON SCHEMA public TO " + user +
				"; GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO " + user + "; GRANT USAGE, SELECT, UPDATE ON ALL SEQUENCES IN SCHEMA public TO " + user +
				"; " + pgDefaults("GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO", request.User) + "; " + pgDefaults("GRANT USAGE, SELECT, UPDATE ON SEQUENCES TO", request.User)
		}
		// Database-level "all privileges" does not reach the tables inside;
		// owning the database does, which is what "give this app its own
		// database" means in practice.
		return "GRANT ALL PRIVILEGES ON DATABASE " + database + " TO " + user + "; ALTER DATABASE " + database + " OWNER TO " + user
	case "revoke":
		return pgResetTables(request.User) + "; REVOKE ALL PRIVILEGES ON DATABASE " + database + " FROM " + user
	}
	return ""
}

// PostgreSQL has no MySQL-style list of database privileges; the panel sets
// one of these levels on a database (the schema "public" and its tables).
var postgresLevels = map[string]bool{"ALL PRIVILEGES": true, "CONNECT": true, "READ": true, "READWRITE": true}

// PostgresLevel normalizes a requested level; empty means ownership.
func PostgresLevel(permission string) string {
	level := strings.Join(strings.Fields(strings.ToUpper(permission)), " ")
	if level == "" {
		return "ALL PRIVILEGES"
	}
	return level
}

// PostgresInDatabase reports whether a statement must run connected to the
// request's database (schema and table grants) rather than to "postgres".
func PostgresInDatabase(request protocol.DatabaseRequest) bool {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	return action == "revoke" || action == "grant" && PostgresLevel(request.Permission) != "ALL PRIVILEGES"
}

// pgResetTables removes the user's table, sequence, schema and default
// privileges in the current database, so setting a level replaces the old
// one instead of adding to it.
func pgResetTables(name string) string {
	user := pgIdentifier(name)
	return "REVOKE ALL ON ALL TABLES IN SCHEMA public FROM " + user + "; REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM " + user +
		"; REVOKE ALL ON SCHEMA public FROM " + user + "; " + pgDefaults("REVOKE ALL ON TABLES FROM", name) + "; " + pgDefaults("REVOKE ALL ON SEQUENCES FROM", name)
}

// pgDefaults applies a default-privilege clause for tables created later by
// the database owner and by the administrator running the statement.
func pgDefaults(clause, name string) string {
	body := "DECLARE o text; BEGIN SELECT pg_get_userbyid(datdba) INTO o FROM pg_database WHERE datname = current_database(); " +
		"EXECUTE format('ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public " + clause + " %I', o, " + pgString(name) + "); " +
		"IF o <> current_user THEN EXECUTE format('ALTER DEFAULT PRIVILEGES IN SCHEMA public " + clause + " %I', " + pgString(name) + "); END IF; END"
	return "DO $sp$" + body + "$sp$"
}
