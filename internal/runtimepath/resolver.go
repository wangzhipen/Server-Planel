// Package runtimepath resolves release-owned filesystem locations without
// relying on the caller's current working directory.
package runtimepath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Kind string

const (
	Static Kind = "static"
	Kernel Kind = "kernel"
	Temp   Kind = "temp"
	Cache  Kind = "cache"
	Logs   Kind = "logs"
)

// AssetError is safe to return to a caller that needs to explain why a
// runtime asset could not be used. It never includes process internals.
type AssetError struct {
	Kind   Kind
	Path   string
	Reason string
}

func (e *AssetError) Error() string {
	if e == nil {
		return "runtime asset is unavailable"
	}
	return fmt.Sprintf("%s runtime path %s: %s", e.Kind, e.Path, e.Reason)
}

type Config struct {
	BaseDir        string
	ExecutablePath string
	StaticDir      string
	LegacyRoot     string
	KernelDir      string
	TempDir        string
	CacheDir       string
	LogDir         string
	EmbeddedStatic bool
}

type Paths struct {
	BaseDir        string
	ExecutablePath string
	StaticDir      string
	LegacyRoot     string
	KernelDir      string
	TempDir        string
	CacheDir       string
	LogDir         string
	EmbeddedStatic bool
}

// RuntimePathResolver is intentionally side-effect free. Callers decide
// which runtime directories to create after resolving and validating them.
type RuntimePathResolver struct {
	config Config
}

func NewResolver(config Config) *RuntimePathResolver {
	return &RuntimePathResolver{config: config}
}

func Resolve(config Config) (Paths, error) {
	return NewResolver(config).Resolve()
}

func (r *RuntimePathResolver) Resolve() (Paths, error) {
	if r == nil {
		return Paths{}, errors.New("runtime path resolver is unavailable")
	}
	config := r.config
	executable := strings.TrimSpace(config.ExecutablePath)
	if executable == "" {
		var err error
		executable, err = os.Executable()
		if err != nil {
			return Paths{}, errors.New("executable path is unavailable")
		}
	}
	executable, err := filepath.Abs(filepath.Clean(executable))
	if err != nil {
		return Paths{}, errors.New("executable path is invalid")
	}
	base := strings.TrimSpace(config.BaseDir)
	if base == "" {
		base = filepath.Dir(executable)
	} else {
		base, err = absolute(base, filepath.Dir(executable))
		if err != nil {
			return Paths{}, errors.New("runtime base directory is invalid")
		}
	}
	resolve := func(value string, fallback ...string) (string, error) {
		value = strings.TrimSpace(value)
		if value == "" && len(fallback) > 0 {
			value = fallback[0]
		}
		if value == "" {
			return "", nil
		}
		return absolute(value, base)
	}
	staticDir, err := resolve(config.StaticDir)
	if err != nil {
		return Paths{}, errors.New("static asset path is invalid")
	}
	legacyRoot, err := resolve(config.LegacyRoot)
	if err != nil {
		return Paths{}, errors.New("legacy asset path is invalid")
	}
	kernelDir, err := resolve(config.KernelDir)
	if err != nil {
		return Paths{}, errors.New("kernel asset path is invalid")
	}
	tempDir, err := resolve(config.TempDir, filepath.Join(base, "tmp"))
	if err != nil {
		return Paths{}, errors.New("runtime temp path is invalid")
	}
	cacheDir, err := resolve(config.CacheDir, filepath.Join(base, "cache"))
	if err != nil {
		return Paths{}, errors.New("runtime cache path is invalid")
	}
	logDir, err := resolve(config.LogDir, filepath.Join(base, "logs"))
	if err != nil {
		return Paths{}, errors.New("runtime log path is invalid")
	}
	return Paths{BaseDir: base, ExecutablePath: executable, StaticDir: staticDir, LegacyRoot: legacyRoot, KernelDir: kernelDir, TempDir: tempDir, CacheDir: cacheDir, LogDir: logDir, EmbeddedStatic: config.EmbeddedStatic}, nil
}

func absolute(value, base string) (string, error) {
	clean := filepath.Clean(value)
	if filepath.IsAbs(clean) {
		return clean, nil
	}
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", errors.New("relative runtime path escapes its base")
	}
	return filepath.Clean(filepath.Join(base, clean)), nil
}

func (p Paths) ValidateStatic() error {
	if p.EmbeddedStatic {
		return nil
	}
	if p.StaticDir == "" {
		return &AssetError{Kind: Static, Reason: "path is not configured"}
	}
	info, err := os.Stat(p.StaticDir)
	if err != nil {
		return &AssetError{Kind: Static, Path: p.StaticDir, Reason: "directory is missing"}
	}
	if !info.IsDir() {
		return &AssetError{Kind: Static, Path: p.StaticDir, Reason: "path is not a directory"}
	}
	return nil
}

func (p Paths) ValidateKernel() error {
	if p.KernelDir == "" {
		return &AssetError{Kind: Kernel, Reason: "path is not configured"}
	}
	info, err := os.Stat(p.KernelDir)
	if err != nil {
		return &AssetError{Kind: Kernel, Path: p.KernelDir, Reason: "directory is missing"}
	}
	if !info.IsDir() {
		return &AssetError{Kind: Kernel, Path: p.KernelDir, Reason: "path is not a directory"}
	}
	return nil
}

// EnsureWritableRuntimeDirs creates only runtime-owned directories. It never
// creates or removes static/kernel assets, which must be supplied by release
// packaging or an explicit operator configuration.
func (p Paths) EnsureWritableRuntimeDirs() error {
	for _, item := range []struct {
		kind Kind
		path string
	}{
		{Temp, p.TempDir}, {Cache, p.CacheDir}, {Logs, p.LogDir},
	} {
		if item.path == "" {
			continue
		}
		if err := os.MkdirAll(item.path, 0o750); err != nil {
			return &AssetError{Kind: item.kind, Path: item.path, Reason: "directory is not writable"}
		}
		file, err := os.CreateTemp(item.path, ".runtime-write-")
		if err != nil {
			return &AssetError{Kind: item.kind, Path: item.path, Reason: "directory is not writable"}
		}
		name := file.Name()
		_ = file.Close()
		_ = os.Remove(name)
	}
	return nil
}
