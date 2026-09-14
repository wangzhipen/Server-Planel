package remote

import "testing"

func TestDesktopProvidersRejectNonLoopbackTargets(t *testing.T) {
	for _, provider := range []DesktopProvider{RDPProvider{}, VNCProvider{}} {
		if err := provider.ValidateTarget("10.0.0.5:3389"); err == nil {
			t.Fatalf("%s accepted a non-loopback target", provider.Name())
		}
	}
	if err := (RDPProvider{}).ValidateTarget("127.0.0.1:5900"); err == nil {
		t.Fatal("RDP accepted the VNC port")
	}
	if err := (VNCProvider{}).ValidateTarget("127.0.0.1:5901"); err != nil {
		t.Fatalf("VNC alternate display port rejected: %v", err)
	}
}
