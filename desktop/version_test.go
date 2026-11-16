//go:build windows

package main

import (
	"os"
	"strings"
	"testing"
)

func TestDisplayVersionPrefersTheProductVersion(t *testing.T) {
	savedVersion, savedProduct := Version, ProductVersion
	t.Cleanup(func() { Version, ProductVersion = savedVersion, savedProduct })
	Version, ProductVersion = "2.0.390", ""
	if displayVersion() != "2.0.390" {
		t.Fatalf("without a product version: %s", displayVersion())
	}
	ProductVersion = "1.0.0"
	if displayVersion() != "1.0.0" {
		t.Fatalf("with a product version: %s", displayVersion())
	}
}

// The file properties Windows shows come from app.rc, the version the
// client reports from VERSION; a new minor version must bump both.
func TestResourceVersionMatchesVERSION(t *testing.T) {
	raw, err := os.ReadFile("VERSION")
	if err != nil {
		t.Fatal(err)
	}
	version := strings.TrimSpace(string(raw))
	rc, err := os.ReadFile("app.rc")
	if err != nil {
		t.Fatal(err)
	}
	text := string(rc)
	numeric := strings.ReplaceAll(version, ".", ",") + ","
	for _, want := range []string{"FILEVERSION " + numeric, "PRODUCTVERSION " + numeric, `"FileVersion", "` + version + `.`, `"ProductVersion", "` + version + `.`} {
		if !strings.Contains(text, want) {
			t.Fatalf("app.rc does not carry version %s (missing %q); bump it and rebuild rsrc_windows_amd64.syso with build.sh --resources", version, want)
		}
	}
}
