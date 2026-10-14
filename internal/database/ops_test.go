package database

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestOpsRequestsAreValidatedAndFixed(t *testing.T) {
	base := protocol.DatabaseRequest{Engine: "mariadb", Port: 3306, AdminUsername: "root"}
	with := func(action, database, target string, confirm bool) protocol.DatabaseRequest {
		r := base
		r.Action, r.Database, r.Target, r.Confirm = action, database, target, confirm
		return r
	}
	for name, request := range map[string]protocol.DatabaseRequest{
		"overview":         with("ops_overview", "", "", false),
		"processes":        with("ops_processes", "", "", false),
		"tables all":       with("ops_tables", "", "", false),
		"tables one":       with("ops_tables", "shop", "", false),
		"kill":             with("ops_kill", "", "42", true),
		"optimize":         with("ops_optimize", "shop", "orders", true),
		"check no confirm": with("ops_check", "shop", "orders", false),
	} {
		if err := ValidateRequest(request, nil); err != nil {
			t.Fatalf("%s rejected: %v", name, err)
		}
		if OpsSQL(request) == "" {
			t.Fatalf("%s has no SQL", name)
		}
	}
	for name, request := range map[string]protocol.DatabaseRequest{
		"kill without confirm":     with("ops_kill", "", "42", false),
		"kill non numeric":         with("ops_kill", "", "42; DROP DATABASE x", true),
		"kill zero":                with("ops_kill", "", "0", true),
		"optimize without confirm": with("ops_optimize", "shop", "orders", false),
		"optimize system schema":   with("ops_optimize", "mysql", "user", true),
		"table injection":          with("ops_analyze", "shop", "orders`; DROP", true),
		"tables injection":         with("ops_tables", "shop'--", "", false),
		"unknown":                  with("ops_shell", "", "", true),
		"postgres": func() protocol.DatabaseRequest {
			r := with("ops_overview", "", "", false)
			r.Engine = "postgresql"
			return r
		}(),
	} {
		if err := ValidateRequest(request, nil); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	if sql := OpsSQL(with("ops_optimize", "shop", "orders", true)); sql != "OPTIMIZE TABLE `shop`.`orders`" {
		t.Fatalf("optimize sql %q", sql)
	}
	if sql := OpsSQL(with("ops_tables", "shop", "", false)); !strings.Contains(sql, "TABLE_SCHEMA='shop'") || !strings.Contains(sql, "NOT IN ('mysql'") {
		t.Fatalf("tables sql %q", sql)
	}
	command, err := commandFor(with("ops_kill", "", "42", true))
	if err != nil || !strings.Contains(command, "--execute='KILL 42'") {
		t.Fatalf("command %q err %v", command, err)
	}
}

func TestOpsResponseRows(t *testing.T) {
	response := ParseResponse(protocol.DatabaseRequest{Action: "ops_processes"}, "7\tapp\t10.0.0.5:5122\tshop\tQuery\t31\tSending data\tSELECT * FROM orders\n8\tapp\tlocalhost\t\tSleep\t2\t\t\n")
	if len(response.Rows) != 2 || response.Rows[0][5] != "31" || response.Rows[1][3] != "" || response.Output != "" {
		t.Fatalf("rows=%q output=%q", response.Rows, response.Output)
	}
}
