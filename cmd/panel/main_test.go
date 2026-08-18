package main

import "testing"

func TestParseDirectFileRootsKeepsHostScopedAbsoluteValuesForRuntimeValidation(t *testing.T) {
	roots := parseDirectFileRoots("linux=/srv/panel| /var/www ;windows=C:/panel;ignored;linux=/tmp")
	if len(roots["linux"]) != 3 || roots["linux"][0] != "/srv/panel" || roots["linux"][1] != "/var/www" || roots["linux"][2] != "/tmp" {
		t.Fatalf("linux roots = %#v", roots["linux"])
	}
	if len(roots["windows"]) != 1 || roots["windows"][0] != "C:/panel" {
		t.Fatalf("windows roots = %#v", roots["windows"])
	}
}
