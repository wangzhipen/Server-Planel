//go:build windows

package main

import "testing"

func TestFrameBorderColorContrast(t *testing.T) {
	lightBg := [3]uint8{248, 240, 243}
	activeLight := frameBorderColor(lightBg, false, true)
	inactiveLight := frameBorderColor(lightBg, false, false)
	// Light theme borders must be noticeably darker than the pale background,
	// and stronger when active than when inactive.
	if activeLight[0] >= lightBg[0]-40 || activeLight[1] >= lightBg[1]-40 {
		t.Fatalf("light active border %v is too close to background %v", activeLight, lightBg)
	}
	if activeLight[0] >= inactiveLight[0] {
		t.Fatalf("active light border %v should be stronger than inactive %v", activeLight, inactiveLight)
	}

	darkBg := [3]uint8{22, 19, 24}
	activeDark := frameBorderColor(darkBg, true, true)
	inactiveDark := frameBorderColor(darkBg, true, false)
	// Dark theme borders must be noticeably lighter than the dark background.
	if activeDark[0] <= darkBg[0]+35 || activeDark[2] <= darkBg[2]+35 {
		t.Fatalf("dark active border %v is too close to background %v", activeDark, darkBg)
	}
	if activeDark[0] <= inactiveDark[0] {
		t.Fatalf("active dark border %v should be stronger than inactive %v", activeDark, inactiveDark)
	}
}
