package vmlab

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/google/uuid"
)

var ErrDataDirInRelease = errors.New("VM data directory must be outside the release tree")

type DataLayout struct{ Root string }

func ResolveDataRoot(configured, projectRoot string) (string, error) {
	root := strings.TrimSpace(configured)
	if root == "" {
		if runtime.GOOS == "windows" {
			if strings.TrimSpace(projectRoot) == "" {
				return "", fmt.Errorf("project root is required when VM_DATA_DIR is unset")
			}
			root = filepath.Join(projectRoot, "vm-data")
		} else {
			root = "/var/lib/server-panel/vm-data"
		}
	}
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("VM_DATA_DIR must be an absolute persistent path")
	}
	return filepath.Clean(root), nil
}

func NewDataLayout(root, releaseDir string) (DataLayout, error) {
	if strings.TrimSpace(root) == "" || !filepath.IsAbs(root) {
		return DataLayout{}, fmt.Errorf("VM_DATA_DIR must be an absolute path")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return DataLayout{}, err
	}
	if filepath.Base(filepath.Clean(root)) != "vm-data" || filepath.Dir(filepath.Clean(root)) == filepath.Clean(root) {
		return DataLayout{}, fmt.Errorf("VM_DATA_DIR must name a dedicated vm-data directory")
	}
	if releaseDir != "" {
		releaseDir, err = filepath.Abs(releaseDir)
		if err != nil {
			return DataLayout{}, err
		}
		if pathWithin(root, releaseDir) {
			return DataLayout{}, ErrDataDirInRelease
		}
	}
	return DataLayout{Root: filepath.Clean(root)}, nil
}

func (l *DataLayout) Ensure(releaseDir string) error {
	if l.Root == "" {
		return fmt.Errorf("VM data layout is unavailable")
	}
	validated, err := NewDataLayout(l.Root, releaseDir)
	if err != nil {
		return err
	}
	if releaseDir != "" {
		resolvedRelease, resolveErr := resolveExistingPrefix(releaseDir)
		if resolveErr != nil {
			return fmt.Errorf("resolve release path: %w", resolveErr)
		}
		resolvedData, resolveErr := resolveExistingPrefix(validated.Root)
		if resolveErr != nil {
			return fmt.Errorf("resolve VM data path: %w", resolveErr)
		}
		if pathWithin(resolvedData, resolvedRelease) {
			return ErrDataDirInRelease
		}
	}
	if runtime.GOOS == "linux" {
		resolvedRoot, err := filepath.EvalSymlinks(validated.Root)
		if err != nil {
			return fmt.Errorf("resolve VM data root: %w", err)
		}
		if err := validateLinuxDataLayout(resolvedRoot); err != nil {
			return err
		}
		l.Root = resolvedRoot
		return nil
	}
	if err := os.MkdirAll(validated.Root, 0700); err != nil {
		return fmt.Errorf("create VM data root: %w", err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(validated.Root)
	if err != nil {
		return fmt.Errorf("resolve VM data root: %w", err)
	}
	if releaseDir != "" {
		resolvedRelease, resolveErr := filepath.EvalSymlinks(releaseDir)
		if resolveErr != nil && !errors.Is(resolveErr, os.ErrNotExist) {
			return fmt.Errorf("resolve release path: %w", resolveErr)
		}
		if resolveErr == nil && pathWithin(resolvedRoot, resolvedRelease) {
			return ErrDataDirInRelease
		}
	}
	if err := os.Chmod(resolvedRoot, 0700); err != nil {
		return fmt.Errorf("restrict VM data root permissions: %w", err)
	}
	for _, name := range []string{"images", "downloads", "instances", "backups", "tmp"} {
		dir := filepath.Join(resolvedRoot, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return fmt.Errorf("create VM data area %s: %w", name, err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			return fmt.Errorf("restrict VM data area %s: %w", name, err)
		}
	}
	l.Root = resolvedRoot
	return nil
}

// resolveExistingPrefix resolves symlinks in the nearest existing ancestor,
// then appends the still-missing suffix. It lets Ensure reject a path whose
// parent is a symlink into a release before creating any files there.
func resolveExistingPrefix(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	candidate := filepath.Clean(absolute)
	suffix := []string{}
	for {
		_, statErr := os.Lstat(candidate)
		if statErr == nil {
			resolved, resolveErr := filepath.EvalSymlinks(candidate)
			if resolveErr != nil {
				return "", resolveErr
			}
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return "", statErr
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			return "", statErr
		}
		suffix = append(suffix, filepath.Base(candidate))
		candidate = parent
	}
}

func (l DataLayout) InstanceDirs(instanceID string) (disks, seed string, err error) {
	id, parseErr := uuid.Parse(strings.TrimSpace(instanceID))
	if parseErr != nil || id.String() != strings.ToLower(strings.TrimSpace(instanceID)) {
		return "", "", fmt.Errorf("invalid VM instance identifier")
	}
	base := filepath.Join(l.Root, "instances", id.String())
	return filepath.Join(base, "disks"), filepath.Join(base, "seed"), nil
}

func pathWithin(candidate, parent string) bool {
	candidate = filepath.Clean(candidate)
	parent = filepath.Clean(parent)
	rel, err := filepath.Rel(parent, candidate)
	if err != nil {
		return false
	}
	return rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
