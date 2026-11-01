package operations

import (
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestStoppedServiceStatusIsAnAnswer(t *testing.T) {
	status := protocol.OperationRequest{Area: "services", Action: "status"}
	if !serviceStatusAnswered(status, "Active: inactive (dead)") {
		t.Fatal("a stopped service's status report was treated as a failure")
	}
	if serviceStatusAnswered(status, "  ") {
		t.Fatal("a status query with no report is a failure")
	}
	if serviceStatusAnswered(protocol.OperationRequest{Area: "services", Action: "reload"}, "Failed to reload") {
		t.Fatal("a failed reload was treated as an answer")
	}
}

func TestAgentFailureCarriesTheCommandsReason(t *testing.T) {
	got := agentOperationError("operation failed", "one\ntwo\nthree\nJob type reload is not applicable for unit\n")
	if got.Error() != "two three Job type reload is not applicable for unit" {
		t.Fatalf("reason = %q", got)
	}
	if got = agentOperationError("operation failed", " \n"); got.Error() != "operation failed" {
		t.Fatalf("empty output should keep the Agent error, got %q", got)
	}
	if errors.Is(got, ErrInvalidRequest) {
		t.Fatal("unrelated error class")
	}
}

func TestTerminateRefusesInit(t *testing.T) {
	for _, pid := range []int{0, 1} {
		err := ValidateRequest(protocol.OperationRequest{Area: "processes", Action: "terminate", PID: pid, Confirm: true})
		if !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("pid %d: err = %v", pid, err)
		}
	}
	if err := ValidateRequest(protocol.OperationRequest{Area: "processes", Action: "terminate", PID: 4242, Confirm: true}); err != nil {
		t.Errorf("ordinary pid refused: %v", err)
	}
}
