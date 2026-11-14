//go:build windows

package main

import "testing"

func TestFitToWorkBringsAWindowFromAGoneDisplayBack(t *testing.T) {
	primary := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	// Last placed on a second display to the right that is no longer there.
	x, y, w, h := fitToWork(2200, 100, 1400, 900, primary)
	if x != 520 || y != 100 || w != 1400 || h != 900 {
		t.Fatalf("got %d,%d %dx%d", x, y, w, h)
	}
}

func TestFitToWorkShrinksAWindowLargerThanTheDisplay(t *testing.T) {
	laptop := rect{Left: 0, Top: 0, Right: 1366, Bottom: 728}
	// Sized for a 4K display.
	x, y, w, h := fitToWork(-300, -50, 3000, 1800, laptop)
	if x != 0 || y != 0 || w != 1366 || h != 728 {
		t.Fatalf("got %d,%d %dx%d", x, y, w, h)
	}
}

func TestFitToWorkLeavesAWindowThatFits(t *testing.T) {
	work := rect{Left: -1920, Top: 0, Right: 0, Bottom: 1040}
	x, y, w, h := fitToWork(-1800, 40, 1200, 800, work)
	if x != -1800 || y != 40 || w != 1200 || h != 800 {
		t.Fatalf("a window inside a display on the left must stay put, got %d,%d %dx%d", x, y, w, h)
	}
}
