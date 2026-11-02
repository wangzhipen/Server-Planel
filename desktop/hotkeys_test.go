//go:build windows

package main

import "testing"

func TestParseHotkey(t *testing.T) {
	good := map[string][2]uintptr{
		"Ctrl+Alt+K":       {modControl | modAlt, 'K'},
		"Ctrl+Shift+Space": {modControl | modShift, 0x20},
		"Alt+Win+7":        {modAlt | modWin, '7'},
		"Ctrl+F12":         {modControl, 0x7B},
	}
	for text, want := range good {
		mods, key, ok := parseHotkey(text)
		if !ok || mods != want[0] || key != want[1] {
			t.Errorf("%s: %x %x %v", text, mods, key, ok)
		}
	}
	for _, text := range []string{"", "K", "F5", "Ctrl+C", "Shift+Space", "Ctrl+Ctrl+K", "Ctrl+Alt+", "Ctrl+Alt+k", "Ctrl+Alt+F25", "Ctrl+Alt+F0", "Ctrl+Alt+Enter", "Hyper+Alt+K", "Ctrl+Alt+Fx"} {
		if _, _, ok := parseHotkey(text); ok {
			t.Errorf("%q accepted", text)
		}
	}
}
