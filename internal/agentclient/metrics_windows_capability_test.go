//go:build windows

package agentclient

import "testing"

func TestVNCPresenceRequiresAHealthyManagedPolicy(t *testing.T) {
	if !vncPolicyValuesReady(5900, 1, 1, 1, 8) {
		t.Fatal("expected managed TightVNC policy to be accepted")
	}
	for _, values := range [][5]int{{5901, 1, 1, 1, 8}, {5900, 0, 1, 1, 8}, {5900, 1, 1, 0, 8}, {5900, 1, 1, 1, 0}} {
		if vncPolicyValuesReady(values[0], values[1], values[2], values[3], values[4]) {
			t.Fatalf("unsafe TightVNC policy accepted: %#v", values)
		}
	}
}

func TestDesktopCapabilityUsesVNCAsAHealthyDesktopSurface(t *testing.T) {
	home := desktopCapabilityFromLocalServices(true, false, false, true)
	if !home.Supported || !home.Enabled || !home.ServiceRunning || !home.Listening || home.PreferredProtocol != "vnc" {
		t.Fatalf("Windows Home VNC capability=%#v", home)
	}
	if len(home.AvailableProtocols) != 1 || home.AvailableProtocols[0] != "vnc" {
		t.Fatalf("Windows Home protocols=%#v", home.AvailableProtocols)
	}

	fallback := desktopCapabilityFromLocalServices(false, false, false, true)
	if !fallback.Supported || !fallback.Enabled || !fallback.Listening || fallback.PreferredProtocol != "vnc" {
		t.Fatalf("Windows Pro VNC fallback capability=%#v", fallback)
	}

	rdp := desktopCapabilityFromLocalServices(false, true, true, true)
	if rdp.PreferredProtocol != "rdp" || !rdp.Listening || !rdp.ServiceRunning {
		t.Fatalf("Windows Pro RDP preference capability=%#v", rdp)
	}
}

func TestDesktopCapabilityNeverAdvertisesRDPForWindowsHome(t *testing.T) {
	capability := desktopCapabilityFromLocalServices(true, true, true, true)
	if capability.PreferredProtocol != "vnc" || len(capability.AvailableProtocols) != 1 || capability.AvailableProtocols[0] != "vnc" {
		t.Fatalf("Windows Home capability=%#v", capability)
	}
}
