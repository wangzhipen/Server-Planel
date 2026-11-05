package backupcenter

import (
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"strings"
	"testing"
)

func TestRestoreVerificationRequiresExactListedTargetAndBoundConnection(t *testing.T) {
	if restoreDatabaseListed(protocol.DatabaseResponse{Output: "8.0.42"}, "missing") {
		t.Fatal("server version accepted as target")
	}
	if restoreDatabaseListed(protocol.DatabaseResponse{Databases: []protocol.DatabaseEntry{{Name: "shop_old"}}}, "shop") {
		t.Fatal("partial database match")
	}
	if !restoreDatabaseListed(protocol.DatabaseResponse{Databases: []protocol.DatabaseEntry{{Name: "shop"}}}, "shop") {
		t.Fatal("Agent target absent")
	}
	if !restoreDatabaseListed(protocol.DatabaseResponse{Output: "shop\nother"}, "shop") {
		t.Fatal("Direct target absent")
	}
	for _, engine := range []string{"mysql", "mariadb", "postgresql"} {
		command, err := remoteDatabaseCommand(protocol.DatabaseRequest{Action: "size", Engine: engine, AdminUsername: "root", Port: 3306, Database: "shop"})
		if err != nil || !strings.Contains(command, "shop") || strings.Contains(command, "SELECT VERSION()") {
			t.Fatalf("verification not target bound: %s %v", command, err)
		}
	}
}
