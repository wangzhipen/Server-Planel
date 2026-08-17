package operations

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestValidationRejectsArbitraryCommandsAndUnconfirmedMutations(t *testing.T) {
	if err := validate(protocol.OperationRequest{Area: "services", Action: "status", Name: "nginx; rm -rf /"}); err != ErrInvalidRequest {
		t.Fatalf("unsafe service name = %v", err)
	}
	if err := validate(protocol.OperationRequest{Area: "processes", Action: "terminate", PID: 42}); err != ErrConfirmation {
		t.Fatalf("unconfirmed process termination = %v", err)
	}
	if err := validate(protocol.OperationRequest{Area: "services", Action: "restart", Name: "nginx", Confirm: true}); err != nil {
		t.Fatal(err)
	}
}

func TestCommandVocabularyUsesFixedPlatformCommands(t *testing.T) {
	unix, err := commandFor("linux", protocol.OperationRequest{Area: "ports", Action: "list"})
	if err != nil || unix != "ss -tulpen" {
		t.Fatalf("unix ports command = %q, %v", unix, err)
	}
	windows, err := commandFor("windows", protocol.OperationRequest{Area: "services", Action: "status", Name: "Spooler"})
	if err != nil || windows == "" || windows == "Spooler" {
		t.Fatalf("windows service command = %q, %v", windows, err)
	}
}
