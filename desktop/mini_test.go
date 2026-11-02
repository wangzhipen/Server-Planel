//go:build windows

package main

import "testing"

func TestMiniIDIsNotMain(t *testing.T) {
	for _, id := range []string{"main", "m", "mabc", "d123"} {
		if miniID.MatchString(id) {
			t.Errorf("%q taken for a mini monitor", id)
		}
	}
	if !miniID.MatchString("m1762099200000") || !keptWindowID.MatchString("m1762099200000") {
		t.Error("a mini monitor's id is not recognised")
	}
	if keptWindowID.MatchString("main") {
		t.Error("the main window counted as a kept window")
	}
}
