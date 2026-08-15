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

func (p Policy) Resolve(value string) (string, error) {
	if value == "" || strings.IndexByte(value, 0) >= 0 {
		return "", ErrDenied
	}
	for _, root := range p.AllowedRoots {
		root = filepath.Clean(root)
		if !filepath.IsAbs(root) {
			continue
		}
		candidate := filepath.Clean(value)
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(root, candidate)
		}
		rel, err := filepath.Rel(root, candidate)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && filepath.VolumeName(root) == filepath.VolumeName(candidate) {
			return candidate, nil
		}
	}
	return "", ErrDenied
}
