//go:build windows

package agentclient

import (
	"errors"
	"path/filepath"
	"strings"
)

var ErrFilePath = errors.New("file path is outside the Agent file root")

// CanonicalTestPath resolves only paths under the explicitly authorized test
// root. The Panel never sends a drive target or arbitrary filesystem root.
func CanonicalTestPath(value string) (string, error) {
	if strings.IndexByte(value, 0) >= 0 || strings.TrimSpace(value) == "" {
		return "", ErrFilePath
	}
	root := filepath.Clean(`C:\ServerPanel-V4-Test`)
	clean := filepath.Clean(value)
	if !filepath.IsAbs(clean) {
		clean = filepath.Join(root, clean)
	}
	rel, err := filepath.Rel(root, clean)
	if err != nil || rel == ".." || strings.HasPrefix(rel, `..\`) || filepath.VolumeName(clean) != filepath.VolumeName(root) {
		return "", ErrFilePath
	}
	return clean, nil
}
