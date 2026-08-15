package fileaccess

import "testing"

func TestPolicySeparatesHostRootsAndRejectsTraversal(t *testing.T) {
	windows := Policy{AllowedRoots: []string{`C:\ServerPanel-V4-Test`}}
	linux := Policy{AllowedRoots: []string{`/srv/panel`}}
	if _, err := windows.Resolve(`D:\data\x`); err == nil {
		t.Fatal("Windows policy accepted another volume")
	}
	if _, err := windows.Resolve(`..\Windows\win.ini`); err == nil {
		t.Fatal("Windows policy accepted traversal")
	}
	if _, err := linux.Resolve(`/etc/passwd`); err == nil {
		t.Fatal("Linux policy accepted another root")
	}
}
