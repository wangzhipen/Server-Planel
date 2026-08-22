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

func TestDockerSourceRoundTripIsClosedAndDurable(t *testing.T) {
	original := protocol.DockerRequest{Action: "restart", ContainerID: "container-1", Confirm: true}
	encoded := EncodeDockerSource("host-1", original)
	decoded, err := DecodeDockerSource(encoded)
	if err != nil || decoded.HostID != "host-1" || decoded.Request != original {
		t.Fatalf("decoded docker source=%#v err=%v", decoded, err)
	}
	if _, err := DecodeDockerSource("docker run --privileged"); err == nil {
		t.Fatal("free-form docker source unexpectedly accepted")
	}
}
