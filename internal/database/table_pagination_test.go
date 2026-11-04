package database

import (
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"strings"
	"testing"
)

func TestTableListPagesBeyondThousandAndFiltersOnServer(t *testing.T) {
	r := protocol.DatabaseRequest{Action: "data_tables", Engine: "mysql", Database: "app", Limit: 100, Offset: 1000}
	result, err := ExecuteRows(r, func(query string) (string, error) {
		if strings.HasPrefix(query, "SELECT COUNT") {
			return "1010", nil
		}
		if !strings.Contains(query, "LIMIT 101 OFFSET 1000") {
			t.Fatal(query)
		}
		var out strings.Builder
		for n := 1000; n < 1010; n++ {
			fmt.Fprintf(&out, "[\"table_%04d\"]\n", n)
		}
		return out.String(), nil
	})
	if err != nil || result.Total != 1010 || len(result.Tables) != 10 || result.HasMore || result.Tables[9] != "table_1009" {
		t.Fatal(result, err)
	}
	for _, mode := range []string{"exact", "contains"} {
		r.Offset = 0
		r.TableSearch = "table_1009"
		r.TableMatch = mode
		result, err = ExecuteRows(r, func(query string) (string, error) {
			if mode == "exact" && !strings.Contains(query, "BINARY TABLE_NAME=") {
				t.Fatal(query)
			}
			if mode == "contains" && !strings.Contains(query, "LOCATE(LOWER(") {
				t.Fatal(query)
			}
			if strings.Contains(query, "table_1009") {
				t.Fatal("search was not encoded", query)
			}
			if strings.HasPrefix(query, "SELECT COUNT") {
				return "1", nil
			}
			return "[\"table_1009\"]", nil
		})
		if err != nil || len(result.Tables) != 1 {
			t.Fatal(result, err)
		}
	}
}
