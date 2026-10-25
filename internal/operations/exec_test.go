package operations

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestExecRequestValidation(t *testing.T) {
	valid := []protocol.OperationRequest{
		{Area: "exec", Action: "powershell", Command: "Get-Date", TimeoutSeconds: 60, Confirm: true},
		{Area: "exec", Action: "shell", Command: "uptime", TimeoutSeconds: 60, Confirm: true},
	}
	for _, request := range valid {
		if err := ValidateRequest(request); err != nil {
			t.Fatalf("%s: %v", request.Action, err)
		}
	}
	invalid := []protocol.OperationRequest{
		{Area: "exec", Action: "bash", Command: "uptime", Confirm: true},
		{Area: "exec", Action: "shell", Command: " ", Confirm: true},
		{Area: "exec", Action: "shell", Command: "a\x00b", Confirm: true},
		{Area: "exec", Action: "shell", Command: strings.Repeat("x", maxExecScript+1), Confirm: true},
		{Area: "exec", Action: "shell", Command: "uptime", TimeoutSeconds: 601, Confirm: true},
		{Area: "exec", Action: "shell", Command: "uptime"},
	}
	for index, request := range invalid {
		if err := ValidateRequest(request); err == nil {
			t.Fatalf("request %d should be rejected", index)
		}
	}
}
