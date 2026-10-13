package operations

import (
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"strings"
	"testing"
)

func TestWebsiteRootRejectsTraversalAndNginxConfigInjection(t *testing.T) {
	for _, value := range []string{"/var/www/../../etc", "/opt/server-panel/www/../secrets", "/var/www/x;", "/var/www/x { alias /etc; }", "/var/www/x#", "/var/www//x", "/var/www/x\"", "/var/www/x\ny"} {
		if safeWebsiteRoot(value) {
			t.Fatalf("unsafe root accepted: %q", value)
		}
	}
	for _, value := range []string{"/var/www/example", "/opt/server-panel/www/example.test", "/home/ubuntu/www/example.test"} {
		if !safeWebsiteRoot(value) {
			t.Fatal(value)
		}
	}
}

func TestManagedWebsiteRootPreparationPreservesExistingDataAndOwnership(t *testing.T) {
	command, err := websiteCommand(protocol.OperationRequest{Action: "create", Domain: "vm.example.test", Root: "/home/ubuntu/www/vm", Port: 43127, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"readlink -m", "getent passwd", "outside the authenticated home", `mkdir -p -- "$root"`, "nginx -t", "systemctl reload-or-restart nginx"} {
		if !strings.Contains(command, part) {
			t.Fatal(part)
		}
	}
	if strings.Contains(command, "chown") || strings.Contains(command, "chmod") || strings.Contains(command, "index.html >") || strings.Contains(command, "sudo -n install") {
		t.Fatal("existing content or permissions changed")
	}
}

func TestWebsiteStagingAndPermissionsPreserveMaskAndRollback(t *testing.T) {
	command, err := websiteCommand(protocol.OperationRequest{Area: "website", Action: "update", Domain: "vm.example.test", Root: "/home/ubuntu/www/vm", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"$(mktemp ", "trap cleanup EXIT", "setfacl -n -m", "getfacl -p", `grep -q "^user:$worker:"`, `setfacl --restore="$aclBackup"`, `"$aclAfter"`} {
		if !strings.Contains(command, required) {
			t.Fatalf("missing safe staging/ACL boundary: %s", required)
		}
	}
	if strings.Contains(command, "setfacl -m ") || strings.Contains(command, ".$$.conf") {
		t.Fatal("mask recalculation or predictable temporary filename")
	}
}
