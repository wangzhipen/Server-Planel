package database

import (
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"strings"
	"testing"
)

const columnFixture = `["id","bigint","NO","PRI","","NO"]
["text","text","YES","","","NO"]`

func stringPtr(s string) *string { return &s }
func dataRequest(action string) protocol.DatabaseRequest {
	return protocol.DatabaseRequest{Action: action, Engine: "mysql", Database: "app", Table: "items", AdminUsername: "root", Port: 3306, Confirm: true}
}
func TestRowsPreserveExactValuesAndBoundPagination(t *testing.T) {
	r := dataRequest("data_query")
	r.Limit = 1
	r.Filters = map[string]*string{"text": stringPtr("a'\\\n中")}
	var query string
	response, err := ExecuteRows(r, func(sql string) (string, error) {
		if strings.Contains(sql, "information_schema.COLUMNS") {
			return columnFixture, nil
		}
		query = sql
		return "[\"39303037313939323534373430393933\",null]\n[\"32\",\"\"]", nil
	})
	if err != nil || !response.HasMore || len(response.Records) != 1 || *response.Records[0][0] != "9007199254740993" || response.Records[0][1] != nil {
		t.Fatalf("response=%+v err=%v", response, err)
	}
	if strings.Contains(query, "a'") || !strings.Contains(query, "'61275C0AE4B8AD'") || !strings.Contains(query, "LIMIT 2 OFFSET 0") {
		t.Fatalf("unsafe or unbounded query: %s", query)
	}
}
func TestRowsWriteRequiresPrimaryAndUnchangedOriginal(t *testing.T) {
	for _, action := range []string{"data_update", "data_delete"} {
		r := dataRequest(action)
		r.Values = map[string]*string{"text": stringPtr("new")}
		writes := 0
		run := func(sql string) (string, error) {
			if strings.Contains(sql, "information_schema.COLUMNS") {
				return columnFixture, nil
			}
			if strings.HasPrefix(sql, "SELECT COUNT") {
				return "1", nil
			}
			writes++
			return "1", nil
		}
		if _, err := ExecuteRows(r, run); !errors.Is(err, ErrInvalid) || writes != 0 {
			t.Fatal("unkeyed mutation accepted")
		}
		r.Key = map[string]*string{"id": stringPtr("1")}
		r.Original = map[string]*string{"id": stringPtr("1"), "text": nil}
		var write string
		_, err := ExecuteRows(r, func(sql string) (string, error) {
			if strings.HasPrefix(sql, "SET SESSION") {
				write = sql
				return "0", nil
			}
			return run(sql)
		})
		if !errors.Is(err, ErrRowConflict) || !strings.Contains(write, "LIMIT 1") || !strings.Contains(write, "HEX(CONVERT(`text` USING utf8mb4)) <=> NULL") {
			t.Fatalf("missing conflict/NULL/one-row guard: %s %v", write, err)
		}
	}
}
func TestRowsRejectsUnsafeInputBeforeExecution(t *testing.T) {
	for _, change := range []func(*protocol.DatabaseRequest){func(r *protocol.DatabaseRequest) { r.Database = "mysql" }, func(r *protocol.DatabaseRequest) { r.Table = "x`; DROP DATABASE app" }, func(r *protocol.DatabaseRequest) { r.Confirm = false }, func(r *protocol.DatabaseRequest) { r.Limit = 101 }, func(r *protocol.DatabaseRequest) {
		r.Values = map[string]*string{"text": stringPtr(strings.Repeat("x", 16385))}
	}} {
		r := dataRequest("data_insert")
		change(&r)
		_, err := ExecuteRows(r, func(string) (string, error) { t.Fatal("invalid request reached executor"); return "", nil })
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("unsafe request accepted: %+v %v", r, err)
		}
	}
}
func TestRowsExplicitEmptyStringAndNullStayDistinct(t *testing.T) {
	r := dataRequest("data_insert")
	r.Values = map[string]*string{"id": stringPtr("4"), "text": stringPtr("")}
	_, err := ExecuteRows(r, func(sql string) (string, error) {
		if strings.Contains(sql, "information_schema.COLUMNS") {
			return columnFixture, nil
		}
		if strings.HasPrefix(sql, "SELECT COUNT") {
			return "1", nil
		}
		if !strings.Contains(sql, "X''") || strings.Contains(sql, "NULL") {
			t.Fatalf("empty string changed: %s", sql)
		}
		return "1", nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
func TestDatabaseCommandErrorsAreClassifiedWithoutSecrets(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		expected error
	}{{"ERROR 1045 password secret", ErrAuthentication}, {"ERROR 2003 refused", ErrConnection}, {"ERROR 1062 duplicate secret-row", ErrValueRejected}, {"unclassified secret", ErrUnavailable}} {
		if got := ClassifyCommandError(tc.raw); !errors.Is(got, tc.expected) || strings.Contains(got.Error(), "secret") {
			t.Fatalf("bad classification: %v", got)
		}
	}
}

func TestRowsInsertIDIsNotRounded(t *testing.T) {
	r := dataRequest("data_insert")
	r.Values = map[string]*string{"text": stringPtr("中文")}
	response, err := ExecuteRows(r, func(sql string) (string, error) {
		if strings.Contains(sql, "information_schema.COLUMNS") {
			return columnFixture, nil
		}
		if strings.HasPrefix(sql, "SELECT COUNT") {
			return "1", nil
		}
		if !strings.Contains(sql, "_utf8mb4 X'e4b8ade69687'") {
			t.Fatalf("value charset conversion missing: %s", sql)
		}
		return "1\t18446744073709551615", nil
	})
	if err != nil || response.InsertID != "18446744073709551615" {
		t.Fatalf("insert identity lost precision: %+v %v", response, err)
	}
}

func TestUnclassifiedErrorsKeepTheDatabaseReason(t *testing.T) {
	err := ClassifyCommandError("mysql: [Warning] Using a password on the command line interface can be insecure.\nERROR 1049 (42000): Unknown database 'shop'")
	if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "Unknown database 'shop'") {
		t.Fatalf("err=%v", err)
	}
	if !errors.Is(ClassifyCommandError("ERROR 1698 (28000): Access denied for user 'root'@'localhost'"), ErrAuthentication) {
		t.Fatal("1698 is an authentication failure")
	}
}
