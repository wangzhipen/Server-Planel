package taskcenter

import (
	"strings"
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

func TestOperationSourceRedactsSecrets(t *testing.T) {
	encoded := EncodeOperationSource("host-1", protocol.OperationRequest{Area: "cron", Action: "run", Command: "curl https://example.invalid?token=do-not-store"})
	if strings.Contains(encoded, "do-not-store") {
		t.Fatalf("operation source leaked a secret: %s", encoded)
	}
	if !strings.Contains(encoded, "REDACTED") {
		t.Fatalf("operation source did not mark redacted data: %s", encoded)
	}
}

func TestDockerSourceRoundTripIsClosedAndDurable(t *testing.T) {
	original := protocol.DockerRequest{Action: "restart", ContainerID: "container-1", Confirm: true}
	encoded := EncodeDockerSourceWithMode("host-1", "ssh", original)
	decoded, err := DecodeDockerSource(encoded)
	if err != nil || decoded.HostID != "host-1" || decoded.AccessMode != "ssh" || decoded.Request != original {
		t.Fatalf("decoded docker source=%#v err=%v", decoded, err)
	}
	if _, err := DecodeDockerSource("docker run --privileged"); err == nil {
		t.Fatal("free-form docker source unexpectedly accepted")
	}
	if _, err := DecodeDockerSource(`{"hostId":"host-1","accessMode":"other","request":{"action":"status"}}`); err == nil {
		t.Fatal("unknown docker access mode unexpectedly accepted")
	}
}
