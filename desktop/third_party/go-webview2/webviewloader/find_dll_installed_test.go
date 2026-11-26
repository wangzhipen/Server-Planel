//go:build windows && !native_webview2loader

package webviewloader

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindClientDllInRootsPicksHighestCompatibleArch(t *testing.T) {
	root := t.TempDir()
	// Below minimum version (86.0.616.0): must be ignored.
	low := filepath.Join(root, "85.0.500.1", "EBWebView", "x64")
	// Compatible older & newer versions for x64.
	mid := filepath.Join(root, "120.0.2210.91", "EBWebView", "x64")
	high := filepath.Join(root, "131.0.2903.86", "EBWebView", "x64")
	// Higher version that only has x86 DLL: must not match x64.
	x86Only := filepath.Join(root, "140.0.0.1", "EBWebView", "x86")
	for _, dir := range []string{low, mid, high, x86Only} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "EmbeddedBrowserWebView.dll"), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	gotPath, gotVer, ok := findClientDllInRoots([]string{root}, "x64")
	if !ok {
		t.Fatal("expected to find x64 WebView2 DLL")
	}
	wantPath := filepath.Join(high, "EmbeddedBrowserWebView.dll")
	if gotPath != wantPath {
		t.Fatalf("path = %q, want %q", gotPath, wantPath)
	}
	if gotVer.String() != "131.0.2903.86" {
		t.Fatalf("version = %q, want 131.0.2903.86", gotVer.String())
	}

	gotX86, gotX86Ver, ok := findClientDllInRoots([]string{root}, "x86")
	if !ok || gotX86 != filepath.Join(x86Only, "EmbeddedBrowserWebView.dll") || gotX86Ver.String() != "140.0.0.1" {
		t.Fatalf("x86 lookup = (%q, %v, %v)", gotX86, gotX86Ver, ok)
	}
}
