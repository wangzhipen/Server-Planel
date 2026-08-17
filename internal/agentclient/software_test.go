package agentclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

func TestFixedSoftwareCommandRejectsShellInput(t *testing.T) {
	if _, _, err := fixedSoftwareCommand(protocol.SoftwareRequest{Operation: "install", Software: "nginx; whoami", Version: "system"}); err == nil {
		t.Fatal("arbitrary software identifier must be rejected")
	}
	if _, _, err := fixedSoftwareCommand(protocol.SoftwareRequest{Operation: "install", Software: "nginx", Version: "1.24"}); err == nil {
		t.Fatal("unverified installer version must be rejected")
	}
}

func TestSoftwareTunnelHandlerUsesPurposeSession(t *testing.T) {
	operations := NewOperations(fileaccess.Policy{})
	frames := make(chan protocol.TunnelFrame, 4)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	operations.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "software-1", Purpose: "software"}, send)
	var opened protocol.TunnelFrame
	select {
	case opened = <-frames:
	default:
		t.Fatal("software session was not opened")
	}
	if opened.Type != "opened" || opened.Purpose != "software" {
		t.Fatalf("opened=%#v", opened)
	}
	payload, _ := json.Marshal(protocol.SoftwareRequest{Operation: "install", Software: "arbitrary; command", Version: "system"})
	operations.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: "software-1", Purpose: "software", Payload: payload}, send)
	response := <-frames
	if response.Type != "data" {
		t.Fatalf("unexpected frame=%#v", response)
	}
	var body protocol.SoftwareResponse
	if err := json.Unmarshal(response.Payload, &body); err != nil || body.Success || !strings.Contains(body.Error, "not allowed") {
		t.Fatalf("response=%#v err=%v", body, err)
	}
}
