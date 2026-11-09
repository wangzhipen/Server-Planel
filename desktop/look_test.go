//go:build windows

package main

import "testing"

func TestLookKeepsOnlyPlainNames(t *testing.T) {
	look := Look{Palette: "ocean", Backdrop: "shanshui", AIAnswer: "paper", Photo: "s5", PhotoDark: "nd1"}.clean()
	if look != (Look{Palette: "ocean", Backdrop: "shanshui", AIAnswer: "paper", Photo: "s5", PhotoDark: "nd1", Set: true}) {
		t.Fatalf("plain names: %+v", look)
	}
	look = Look{Palette: "</script>", Backdrop: "Mountains", AIAnswer: "a-very-long-name-that-goes-on-and-on-forever"}.clean()
	if look != (Look{Set: true}) {
		t.Fatalf("odd names are dropped: %+v", look)
	}
}
