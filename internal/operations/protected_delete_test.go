package operations

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestProtectedDelete(t *testing.T) {
	for _, tc := range []struct {
		area, action string
		want         bool
	}{
		{"website", "delete", true}, {"Cron", "DELETE", true}, {"firewall", "close", true},
		{"website", "create", false}, {"firewall", "open", false}, {"processes", "terminate", false},
	} {
		if got := ProtectedDelete(protocol.OperationRequest{Area: tc.area, Action: tc.action}); got != tc.want {
			t.Errorf("%s.%s = %v, want %v", tc.area, tc.action, got, tc.want)
		}
	}
	paths := WebsitePaths("Shop.Example.com")
	if paths[0] != "/etc/nginx/conf.d/server-panel-shop-example-com.conf" || len(paths) != 4 {
		t.Fatalf("paths = %v", paths)
	}
	if CronPath("backup") != "/etc/cron.d/server-panel-backup" {
		t.Fatal("cron path")
	}
}
