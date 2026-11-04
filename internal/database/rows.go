package database

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

const RowsCapability = "database.rows"
const TablesCapability = "database.tables.paged"

var (
	ErrAuthentication  = errors.New("database authentication failed")
	ErrConnection      = errors.New("database connection refused")
	ErrRowsUnsupported = errors.New("database rows require an upgraded MySQL Agent")
	ErrRowConflict     = errors.New("database row changed or no longer exists; refresh before retrying")
	ErrResultTooLarge  = errors.New("database result is too large; reduce page size")
	ErrValueRejected   = errors.New("database value rejected; check field types, required values and unique keys")
)

// ClassifyCommandError returns only fixed classifications, never SQL, rows or
// credentials from remote stderr. Unknown errors remain private.
func ClassifyCommandError(output string) error {
	s := strings.ToLower(output)
	switch {
	case strings.Contains(s, "1062"), strings.Contains(s, "1364"), strings.Contains(s, "1406"), strings.Contains(s, "1292"), strings.Contains(s, "1366"), strings.Contains(s, "1451"), strings.Contains(s, "1452"):
		return ErrValueRejected
	case strings.Contains(s, "1045"), strings.Contains(s, "access denied"), strings.Contains(s, "password authentication failed"), strings.Contains(s, "no password supplied"):
		return ErrAuthentication
	case strings.Contains(s, "2002"), strings.Contains(s, "2003"), strings.Contains(s, "connection refused"), strings.Contains(s, "could not connect"):
		return ErrConnection
	case strings.Contains(s, "1698"):
		return ErrAuthentication
	case strings.Contains(s, "executable file not found"), strings.Contains(s, "command not found"):
		return ErrNotInstalled
	default:
		// Keep the database's own first error line: "unavailable" alone
		// left the operator guessing (unknown database, missing privilege…).
		if reason := commandReason(output); reason != "" {
			return fmt.Errorf("%w: %s", ErrUnavailable, reason)
		}
		return ErrUnavailable
	}
}

// commandReason is the first ERROR line a client printed, without
// anything that looks like a credential.
func commandReason(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		upper := strings.ToUpper(line)
		if strings.HasPrefix(upper, "ERROR") || strings.HasPrefix(upper, "FATAL") || strings.Contains(upper, "ERROR ") {
			if strings.Contains(strings.ToLower(line), "password") && !strings.Contains(strings.ToLower(line), "using password") {
				return "the database reported an error"
			}
			if len(line) > 240 {
				line = line[:240]
			}
			return line
		}
	}
	return ""
}

func RowAction(action string) bool {
	switch action {
	case "data_tables", "data_columns", "data_query", "data_insert", "data_update", "data_delete":
		return true
	}
	return false
}
func RowWrite(action string) bool {
	return action == "data_insert" || action == "data_update" || action == "data_delete"
}
func validateRows(r protocol.DatabaseRequest) error {
	if len(r.TableSearch) > 128 || !utf8.ValidString(r.TableSearch) || (r.TableMatch != "" && r.TableMatch != "contains" && r.TableMatch != "exact") {
		return ErrInvalid
	}
	if (r.Engine != "mysql" && r.Engine != "mariadb") || !SafeIdentifier(r.Database) || r.Action != "data_tables" && !SafeIdentifier(r.Table) || r.Limit < 0 || r.Limit > 100 || r.Offset < 0 || r.Offset > 1000000 {
		return ErrInvalid
	}
	if RowWrite(r.Action) && (!r.Confirm || systemSchema(r.Database)) {
		return ErrInvalid
	}
	total := 0
	for _, values := range []map[string]*string{r.Filters, r.Values, r.Key, r.Original} {
		if len(values) > 128 {
			return ErrInvalid
		}
		for key, value := range values {
			if !SafeIdentifier(key) {
				return ErrInvalid
			}
			if value != nil {
				total += len(*value)
				if !utf8.ValidString(*value) || len(*value) > 16384 {
					return ErrInvalid
				}
			}
		}
	}
	if len(r.Filters) > 10 || total > 48000 {
		return ErrInvalid
	}
	return nil
}
func hexValue(value *string) string {
	if value == nil {
		return "NULL"
	}
	return "X'" + hex.EncodeToString([]byte(*value)) + "'"
}
func textValue(value *string) string {
	if value == nil {
		return "NULL"
	}
	// An introduced literal is coercible to the column's collation. CONVERT
	// has implicit collation strength and conflicts with legacy unicode_ci
	// primary keys when the server default is MySQL 8's 0900_ai_ci.
	return "_utf8mb4 " + hexValue(value)
}
func binaryColumn(c protocol.DatabaseColumn) bool {
	kind := strings.ToLower(c.Type)
	return strings.Contains(kind, "blob") || strings.Contains(kind, "binary") || strings.HasPrefix(kind, "bit(") || strings.Contains(kind, "geometry")
}
func sortedKeys(values map[string]*string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
func predicates(values map[string]*string) string {
	parts := make([]string, 0, len(values))
	for _, key := range sortedKeys(values) {
		value := "NULL"
		if values[key] != nil {
			value = "'" + strings.ToUpper(hex.EncodeToString([]byte(*values[key]))) + "'"
		}
		parts = append(parts, "HEX(CONVERT("+quoteIdentifier(key)+" USING utf8mb4)) <=> "+value)
	}
	return strings.Join(parts, " AND ")
}
func primaryLookup(values map[string]*string, primary map[string]bool) string {
	parts := []string{}
	for _, key := range sortedKeys(values) {
		if primary[key] {
			parts = append(parts, quoteIdentifier(key)+" <=> "+textValue(values[key]))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " AND ") + " AND "
}

// ExecuteRows is shared by native Agent and Direct SSH. The runner is the
// existing authenticated database client, not a browser-provided SQL channel.
// Row values travel as hex, preserving NULL, empty strings, newlines and big
// integers without delimiter ambiguity or dependence on sql_mode escaping.
func ExecuteRows(r protocol.DatabaseRequest, run func(string) (string, error)) (protocol.DatabaseResponse, error) {
	response := protocol.DatabaseResponse{Success: true}
	if err := validateRows(r); err != nil {
		return response, err
	}
	if r.Action == "data_tables" {
		where := "TABLE_SCHEMA=" + hexValue(&r.Database) + " AND TABLE_TYPE='BASE TABLE'"
		if r.TableSearch != "" {
			if r.TableMatch == "exact" {
				where += " AND BINARY TABLE_NAME=" + hexValue(&r.TableSearch)
			} else {
				where += " AND LOCATE(LOWER(" + hexValue(&r.TableSearch) + "),LOWER(TABLE_NAME))>0"
			}
		}
		count, err := run("SELECT COUNT(*) FROM information_schema.TABLES WHERE " + where)
		if err != nil {
			return response, err
		}
		response.Total, err = strconv.Atoi(strings.TrimSpace(count))
		if err != nil || response.Total < 0 {
			return response, ErrInvalid
		}
		limit := r.Limit
		if limit == 0 {
			limit = 100
		}
		out, err := run("SELECT JSON_ARRAY(TABLE_NAME) FROM information_schema.TABLES WHERE " + where + " ORDER BY BINARY TABLE_NAME LIMIT " + strconv.Itoa(limit+1) + " OFFSET " + strconv.Itoa(r.Offset))
		if err != nil {
			return response, err
		}
		response.Tables = []string{}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if line == "" {
				continue
			}
			var row []string
			if json.Unmarshal([]byte(line), &row) != nil || len(row) != 1 {
				return response, ErrResultTooLarge
			}
			response.Tables = append(response.Tables, row[0])
		}
		if len(response.Tables) > limit {
			response.HasMore = true
			response.Tables = response.Tables[:limit]
		}
		return response, nil
	}
	out, err := run("SELECT JSON_ARRAY(COLUMN_NAME,COLUMN_TYPE,IS_NULLABLE,COLUMN_KEY,EXTRA,IF(COLUMN_DEFAULT IS NULL,'NO','YES')) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=" + hexValue(&r.Database) + " AND TABLE_NAME=" + hexValue(&r.Table) + " ORDER BY ORDINAL_POSITION LIMIT 129")
	if err != nil {
		return response, err
	}
	columns := map[string]protocol.DatabaseColumn{}
	primary := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		var row []string
		if json.Unmarshal([]byte(line), &row) != nil || len(row) != 6 || !SafeIdentifier(row[0]) {
			return response, ErrInvalid
		}
		c := protocol.DatabaseColumn{Name: row[0], Type: row[1], Nullable: row[2] == "YES", Primary: row[3] == "PRI", Generated: strings.Contains(row[4], "GENERATED") && !strings.Contains(row[4], "DEFAULT_GENERATED"), AutoIncrement: strings.Contains(row[4], "auto_increment")}
		c.HasDefault = row[5] == "YES"
		response.Columns = append(response.Columns, c)
		columns[c.Name] = c
		if c.Primary {
			primary[c.Name] = true
		}
	}
	if len(columns) == 0 || len(columns) > 128 {
		return response, ErrInvalid
	}
	if r.Action == "data_columns" {
		return response, nil
	}
	for _, values := range []map[string]*string{r.Filters, r.Values, r.Key, r.Original} {
		for key := range values {
			if _, ok := columns[key]; !ok {
				return response, ErrInvalid
			}
		}
	}
	table := quoteIdentifier(r.Database) + "." + quoteIdentifier(r.Table)
	if r.Action == "data_query" {
		limit := r.Limit
		if limit == 0 {
			limit = 50
		}
		fields := make([]string, 0, len(columns))
		order := []string{}
		for _, c := range response.Columns {
			expression := "CONVERT(" + quoteIdentifier(c.Name) + " USING utf8mb4)"
			if binaryColumn(c) {
				expression = "CONCAT('0x',HEX(" + quoteIdentifier(c.Name) + "))"
			}
			fields = append(fields, "IF("+quoteIdentifier(c.Name)+" IS NULL,NULL,HEX("+expression+"))")
			if c.Primary {
				order = append(order, quoteIdentifier(c.Name))
			}
		}
		if len(order) == 0 {
			order = append(order, quoteIdentifier(response.Columns[0].Name))
		}
		query := "SELECT JSON_ARRAY(" + strings.Join(fields, ",") + ") FROM " + table
		if len(r.Filters) > 0 {
			query += " WHERE " + primaryLookup(r.Filters, primary) + predicates(r.Filters)
		}
		query += " ORDER BY " + strings.Join(order, ",") + " LIMIT " + strconv.Itoa(limit+1) + " OFFSET " + strconv.Itoa(r.Offset)
		out, err = run(query)
		if err != nil {
			return response, err
		}
		if len(out) >= 2<<20 {
			return response, ErrResultTooLarge
		}
		response.Records = [][]*string{}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if line == "" {
				continue
			}
			var encoded []*string
			if json.Unmarshal([]byte(line), &encoded) != nil || len(encoded) != len(columns) {
				return response, ErrResultTooLarge
			}
			row := make([]*string, len(encoded))
			for i, value := range encoded {
				if value == nil {
					continue
				}
				bytes, e := hex.DecodeString(*value)
				if e != nil {
					return response, ErrInvalid
				}
				text := string(bytes)
				if !utf8.Valid(bytes) {
					text = "0x" + *value
				}
				row[i] = &text
			}
			response.Records = append(response.Records, row)
		}
		if len(response.Records) > limit {
			response.HasMore = true
			response.Records = response.Records[:limit]
		}
		return response, nil
	}
	if !RowWrite(r.Action) {
		return response, ErrInvalid
	}
	if r.Action != "data_insert" {
		for _, c := range response.Columns {
			if binaryColumn(c) {
				return response, ErrInvalid
			}
		}
	}
	// Writes require an actual base table. Views and system schemas are not
	// mutation targets, even if they expose something resembling a primary key.
	base, err := run("SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA=" + hexValue(&r.Database) + " AND TABLE_NAME=" + hexValue(&r.Table) + " AND TABLE_TYPE='BASE TABLE'")
	if err != nil {
		return response, err
	}
	if strings.TrimSpace(base) != "1" {
		return response, ErrInvalid
	}
	for key, value := range r.Values {
		c := columns[key]
		if c.Generated || strings.Contains(strings.ToLower(c.Type), "blob") || strings.Contains(strings.ToLower(c.Type), "binary") || value == nil && !c.Nullable {
			return response, ErrInvalid
		}
	}
	query := ""
	if r.Action == "data_insert" {
		if len(r.Values) == 0 {
			return response, ErrInvalid
		}
		names, values := []string{}, []string{}
		for _, key := range sortedKeys(r.Values) {
			names = append(names, quoteIdentifier(key))
			values = append(values, textValue(r.Values[key]))
		}
		query = "INSERT INTO " + table + " (" + strings.Join(names, ",") + ") VALUES (" + strings.Join(values, ",") + ")"
	} else {
		// All primary-key parts and the complete original snapshot are required.
		// Stale edits cannot overwrite a concurrently changed row.
		if len(primary) == 0 || len(r.Key) != len(primary) || len(r.Original) != len(columns) {
			return response, ErrInvalid
		}
		for key := range primary {
			value, ok := r.Key[key]
			original := r.Original[key]
			if !ok || value == nil || original == nil || *value != *original {
				return response, ErrInvalid
			}
		}
		where := primaryLookup(r.Key, primary) + predicates(r.Key) + " AND " + predicates(r.Original)
		if r.Action == "data_delete" {
			query = "DELETE FROM " + table + " WHERE " + where + " LIMIT 1"
		} else {
			if len(r.Values) == 0 {
				return response, ErrInvalid
			}
			set := []string{}
			for _, key := range sortedKeys(r.Values) {
				if primary[key] {
					return response, ErrInvalid
				}
				set = append(set, quoteIdentifier(key)+"="+textValue(r.Values[key]))
			}
			query = "UPDATE " + table + " SET " + strings.Join(set, ",") + " WHERE " + where + " LIMIT 1"
		}
	}
	resultSQL := "; SELECT ROW_COUNT()"
	if r.Action == "data_insert" {
		resultSQL += ", LAST_INSERT_ID()"
	}
	out, err = run("SET SESSION sql_mode=CONCAT_WS(',',@@sql_mode,'STRICT_ALL_TABLES'); " + query + resultSQL)
	if err != nil {
		return response, err
	}
	result := strings.Split(strings.TrimSpace(out), "\t")
	count, e := strconv.Atoi(result[0])
	if e != nil {
		return response, ErrUnavailable
	}
	if count != 1 {
		return response, ErrRowConflict
	}
	response.AffectedRows = count
	if r.Action == "data_insert" && len(result) == 2 {
		if _, err := strconv.ParseUint(result[1], 10, 64); err != nil {
			return response, ErrUnavailable
		}
		response.InsertID = result[1]
	}
	response.Columns = nil
	return response, nil
}
