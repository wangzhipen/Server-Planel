package api

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
)

func TestDatabaseTarget(t *testing.T) {
	for _, tc := range []struct {
		name            string
		action          string
		request         protocol.DatabaseRequest
		kind            recovery.Kind
		database, table string
	}{
		{"drop database", "delete_database", protocol.DatabaseRequest{Database: "shop"}, recovery.KindDatabase, "shop", ""},
		{"drop user", "delete_user", protocol.DatabaseRequest{}, recovery.KindDBUser, "", ""},
		{"sql drop database", databaseservice.SQLAction, protocol.DatabaseRequest{SQL: "DROP DATABASE IF EXISTS `shop`;"}, recovery.KindDatabase, "shop", ""},
		{"sql drop table", databaseservice.SQLAction, protocol.DatabaseRequest{Database: "shop", SQL: "drop table orders"}, recovery.KindDatabase, "shop", "orders"},
		{"sql truncate qualified", databaseservice.SQLAction, protocol.DatabaseRequest{Engine: "mysql", SQL: "TRUNCATE TABLE `crm`.`leads`"}, recovery.KindDatabase, "crm", "leads"},
		{"read only", databaseservice.SQLAction, protocol.DatabaseRequest{ReadOnly: true, SQL: "DROP TABLE x"}, "", "", ""},
		{"select", databaseservice.SQLAction, protocol.DatabaseRequest{Database: "shop", SQL: "SELECT 1"}, "", "", ""},
	} {
		kind, database, table := databaseTarget(tc.action, tc.request)
		if kind != tc.kind || database != tc.database || table != tc.table {
			t.Errorf("%s: got %q %q %q, want %q %q %q", tc.name, kind, database, table, tc.kind, tc.database, tc.table)
		}
	}
}
