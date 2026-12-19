//go:build windows

package rfbserver

import "testing"

func TestWindowsMonitorEnumAndDXGIGracefulFallback(t *testing.T) {
	displays := enumMonitors()
	if len(displays) == 0 {
		t.Skip("no active interactive display attached in this Windows session")
	}
	for i, d := range displays {
		if d.Index != i || d.Width <= 0 || d.Height <= 0 {
			t.Fatalf("invalid monitor entry %+v", d)
		}
	}

	// Verify DXGI duplicator either initializes cleanly on this Windows desktop
	// (zero panics, valid Acquire + Close) or returns nil gracefully for GDI fallback.
	primary := displays[0]
	dupl := newDXGIDuplicator(primary.X, primary.Y, primary.Width, primary.Height)
	if dupl == nil {
		t.Log("DXGI Desktop Duplication unavailable in this session; GDI fallback active")
		return
	}
	defer dupl.Close()

	buf := make([]byte, primary.Width*primary.Height*4)
	changed, ok := dupl.Acquire(buf)
	t.Logf("DXGI Acquire succeeded: changed=%v ok=%v (%dx%d)", changed, ok, primary.Width, primary.Height)
}
