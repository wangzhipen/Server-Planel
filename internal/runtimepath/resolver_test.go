package runtimepath

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveAnchorsRelativePathsToConfiguredBase(t *testing.T) {
	base := t.TempDir()
	paths, err := Resolve(Config{
		BaseDir:        base,
		ExecutablePath: filepath.Join(base, "bin", "panel"),
		StaticDir:      filepath.Join("release", "web", "static"),
		KernelDir:      "runtime-kernel",
		EmbeddedStatic: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if paths.StaticDir != filepath.Join(base, "release", "web", "static") || paths.KernelDir != filepath.Join(base, "runtime-kernel") {
		t.Fatalf("paths=%+v", paths)
	}
	if strings.Contains(paths.StaticDir, string(filepath.Separator)+".."+string(filepath.Separator)) {
		t.Fatal("resolved path retained traversal")
	}
}

func TestResolveRejectsRelativeEscape(t *testing.T) {
	_, err := Resolve(Config{BaseDir: t.TempDir(), StaticDir: filepath.Join("..", "outside")})
	if err == nil {
		t.Fatal("path escape was accepted")
	}
}

func TestEmbeddedStaticSkipsDiskValidationAndRuntimeDirsAreWritable(t *testing.T) {
	temp := t.TempDir()
	paths, err := Resolve(Config{BaseDir: temp, EmbeddedStatic: true, StaticDir: "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.ValidateStatic(); err != nil {
		t.Fatalf("embedded static validation failed: %v", err)
	}
	if err := paths.EnsureWritableRuntimeDirs(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths.CacheDir); err != nil {
		t.Fatalf("cache dir missing: %v", err)
	}
}
