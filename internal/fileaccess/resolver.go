// Package fileaccess resolves Agent filesystem requests against per-Agent policy.
package fileaccess

import (
	"errors"
	"path/filepath"
	"strings"
)

var ErrDenied = errors.New("path is outside the allowed roots")

// Policy is supplied by registered Agent configuration, never by browser input.
type Policy struct{ AllowedRoots []string }

// ResolveEntry is Resolve for operations on the directory entry itself
// (delete, rename, chmod): symlinks in the parent path are resolved and checked,
// the last component is not followed.
func (p Policy) ResolveEntry(value string) (string, error) {
	if value == "" || strings.IndexByte(value, 0) >= 0 {
		return "", ErrDenied
	}
	clean := filepath.Clean(value)
	parent, base := filepath.Dir(clean), filepath.Base(clean)
	if base == ".." {
		return "", ErrDenied
	}
	if parent == clean || base == "." || base == string(filepath.Separator) {
		return p.Resolve(value)
	}
	resolved, err := p.Resolve(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, base), nil
}

func (p Policy) Resolve(value string) (string, error) {
	if value == "" || strings.IndexByte(value, 0) >= 0 {
		return "", ErrDenied
	}
	for _, root := range p.AllowedRoots {
		root = filepath.Clean(root)
		if !filepath.IsAbs(root) {
			continue
		}
		if resolvedRoot, err := filepath.EvalSymlinks(root); err == nil {
			root = filepath.Clean(resolvedRoot)
		}
		candidate := filepath.Clean(value)
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(root, candidate)
		}
		// Resolve existing symlinks before the containment check. For a new
		// upload target, resolve its nearest existing parent so a symlinked
		// directory cannot redirect writes outside the configured root.
		original := candidate
		checked := candidate
		for {
			resolved, resolveErr := filepath.EvalSymlinks(checked)
			if resolveErr == nil {
				relative, relativeErr := filepath.Rel(checked, original)
				if relativeErr == nil {
					candidate = filepath.Clean(filepath.Join(resolved, relative))
				}
				break
			}
			parent := filepath.Dir(checked)
			if parent == checked {
				break
			}
			checked = parent
		}
		rel, err := filepath.Rel(root, candidate)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && filepath.VolumeName(root) == filepath.VolumeName(candidate) {
			if Forbidden(candidate) {
				return "", ErrForbidden
			}
			return candidate, nil
		}
	}
	return "", ErrDenied
}
