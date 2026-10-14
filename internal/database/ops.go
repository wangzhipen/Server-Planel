package database

import (
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// Operations tooling (MySQL / MariaDB). Every statement is fixed text; the
// only request values that reach SQL are a validated identifier (database,
// table) or a numeric thread id. Results are tab-separated rows returned in
// DatabaseResponse.Rows so the panel and the agent share one parser.

var opsStatus = []string{
	"Uptime", "Threads_connected", "Threads_running", "Max_used_connections", "Questions", "Slow_queries",
	"Aborted_connects", "Aborted_clients", "Connections", "Innodb_buffer_pool_read_requests", "Innodb_buffer_pool_reads",
	"Innodb_buffer_pool_pages_total", "Innodb_buffer_pool_pages_free", "Innodb_row_lock_waits", "Created_tmp_disk_tables",
	"Created_tmp_tables", "Opened_tables", "Table_locks_waited", "Com_select", "Com_insert", "Com_update", "Com_delete",
	"Bytes_received", "Bytes_sent", "Select_full_join", "Sort_merge_passes",
}

var opsVariables = []string{
	"version", "version_comment", "max_connections", "innodb_buffer_pool_size", "slow_query_log", "long_query_time",
	"table_open_cache", "tmp_table_size", "max_heap_table_size", "query_cache_type", "query_cache_size",
	"character_set_server", "wait_timeout", "innodb_log_file_size", "log_bin", "innodb_file_per_table", "max_allowed_packet",
}

var systemSchemas = "'mysql','information_schema','performance_schema','sys'"

func opsAction(action string) bool { return strings.HasPrefix(action, "ops_") }

// validateOps checks the operation-specific fields. Read actions need no
// confirmation; kill and table maintenance do.
func validateOps(request protocol.DatabaseRequest, action string) error {
	switch action {
	case "ops_overview", "ops_processes":
		return nil
	case "ops_tables":
		if request.Database != "" && !SafeIdentifier(request.Database) {
			return ErrInvalid
		}
		return nil
	case "ops_kill":
		if id, err := strconv.ParseUint(request.Target, 10, 63); err != nil || id == 0 || !request.Confirm {
			return ErrInvalid
		}
		return nil
	case "ops_optimize", "ops_analyze", "ops_check":
		if !SafeIdentifier(request.Database) || !SafeIdentifier(request.Target) || systemSchema(request.Database) {
			return ErrInvalid
		}
		if action != "ops_check" && !request.Confirm {
			return ErrInvalid
		}
		return nil
	}
	return ErrInvalid
}

func systemSchema(name string) bool {
	return strings.Contains(systemSchemas, "'"+strings.ToLower(name)+"'")
}

func quotedList(names []string) string {
	quoted := make([]string, len(names))
	for index, name := range names {
		quoted[index] = "'" + name + "'"
	}
	return strings.Join(quoted, ",")
}

// OpsSQL returns the fixed SQL for an operations action, or "" when the
// action is not an operations action.
func OpsSQL(request protocol.DatabaseRequest) string {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	clean := func(column string) string {
		return "REPLACE(REPLACE(REPLACE(COALESCE(" + column + ",''),CHAR(10),' '),CHAR(13),' '),CHAR(9),' ')"
	}
	switch action {
	case "ops_overview":
		return "SHOW GLOBAL STATUS WHERE Variable_name IN (" + quotedList(opsStatus) + "); SHOW GLOBAL VARIABLES WHERE Variable_name IN (" + quotedList(opsVariables) + ")"
	case "ops_processes":
		return "SELECT ID," + clean("USER") + "," + clean("HOST") + "," + clean("DB") + "," + clean("COMMAND") + ",TIME," + clean("STATE") + ",LEFT(" + clean("INFO") + ",400) FROM information_schema.PROCESSLIST WHERE COMMAND NOT IN ('Daemon','Binlog Dump') AND ID<>CONNECTION_ID() ORDER BY TIME DESC LIMIT 200"
	case "ops_tables":
		filter := " AND TABLE_SCHEMA NOT IN (" + systemSchemas + ")"
		if request.Database != "" {
			filter += " AND TABLE_SCHEMA=" + quoteString(request.Database)
		}
		return "SELECT TABLE_SCHEMA,TABLE_NAME,COALESCE(ENGINE,''),COALESCE(TABLE_ROWS,0),COALESCE(DATA_LENGTH,0),COALESCE(INDEX_LENGTH,0),COALESCE(DATA_FREE,0),COALESCE(TABLE_COLLATION,'') FROM information_schema.TABLES WHERE TABLE_TYPE='BASE TABLE'" + filter + " ORDER BY COALESCE(DATA_LENGTH,0)+COALESCE(INDEX_LENGTH,0) DESC LIMIT 500"
	case "ops_kill":
		return "KILL " + request.Target
	case "ops_optimize":
		return "OPTIMIZE TABLE " + quoteIdentifier(request.Database) + "." + quoteIdentifier(request.Target)
	case "ops_analyze":
		return "ANALYZE TABLE " + quoteIdentifier(request.Database) + "." + quoteIdentifier(request.Target)
	case "ops_check":
		return "CHECK TABLE " + quoteIdentifier(request.Database) + "." + quoteIdentifier(request.Target)
	}
	return ""
}

func parseOpsRows(output string) [][]string {
	rows := make([][]string, 0)
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		rows = append(rows, strings.Split(line, "\t"))
	}
	return rows
}
