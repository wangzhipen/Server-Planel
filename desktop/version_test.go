//go:build windows

package main

import "testing"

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
