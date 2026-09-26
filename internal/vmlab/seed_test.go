//go:build linux

package vmlab

import "testing"

func TestVerifySeedMediaRequiresOwnedInstanceAndExpectedCDROM(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	const seed = "/var/lib/server-panel/vm-data/instances/00000000-0000-4000-8000-000000000001/seed/seed.iso"
	attached := `<domain><uuid>` + id + `</uuid><devices><disk device='cdrom'><source file='` + seed + `'/><target dev='sda'/></disk></devices></domain>`
	if err := verifySeedMedia(attached, id, seed, true); err != nil {
		t.Fatalf("expected NoCloud media rejected before sealing: %v", err)
	}
	if err := verifySeedMedia(attached, id, seed, false); err == nil {
		t.Fatal("attached bootstrap media was accepted as sealed")
	}
	detached := `<domain><uuid>` + id + `</uuid><devices><disk device='cdrom'><target dev='sda'/></disk></devices></domain>`
	if err := verifySeedMedia(detached, id, seed, false); err != nil {
		t.Fatalf("detached NoCloud media rejected: %v", err)
	}
	wrongPath := `<domain><uuid>` + id + `</uuid><devices><disk device='cdrom'><source file='/tmp/other.iso'/><target dev='sda'/></disk></devices></domain>`
	if err := verifySeedMedia(wrongPath, id, seed, true); err == nil {
		t.Fatal("foreign host path was accepted as the managed seed")
	}
	wrongDomain := `<domain><uuid>00000000-0000-4000-8000-000000000002</uuid><devices><disk device='cdrom'><source file='` + seed + `'/><target dev='sda'/></disk></devices></domain>`
	if err := verifySeedMedia(wrongDomain, id, seed, true); err == nil {
		t.Fatal("seed media from another VM was accepted")
	}
}
