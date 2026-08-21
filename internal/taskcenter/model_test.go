package taskcenter

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestOperationSourceRoundTripIsClosedAndDurable(t *testing.T) {
	original := protocol.OperationRequest{Area: "services", Action: "status", Name: "sshd"}
	encoded := EncodeOperationSource("host-1", original)
	decoded, err := DecodeOperationSource(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.HostID != "host-1" || decoded.Request != original {
		t.Fatalf("decoded operation = %#v", decoded)
	}
	if _, err := DecodeOperationSource("sshd"); err == nil {
		t.Fatal("legacy free-form operation source unexpectedly accepted")
	}
}
