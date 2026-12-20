//go:build windows

package agentclient

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

var ErrFilePath = fileaccess.ErrDenied

// CanonicalTestPath is retained for compatibility with the Windows Agent test
// seam; actual roots come from per-Agent configuration, not source constants.
func CanonicalTestPath(value string) (string, error) {
	roots := strings.FieldsFunc(os.Getenv("PANEL_AGENT_ALLOWED_ROOTS"), func(r rune) bool { return r == ';' })
	return fileaccess.Policy{AllowedRoots: roots}.Resolve(value)
}

// DefaultFileRoots returns accessible local and mapped drives (C:\, D:\ ...).
func DefaultFileRoots() []string {
	var roots []string
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return []string{`C:\`}
	}
	for letter := 0; letter < 26; letter++ {
		if mask&(1<<letter) == 0 {
			continue
		}
		root := string(rune('A'+letter)) + `:\`
		if path, _ := windows.UTF16PtrFromString(root); path != nil {
			dt := windows.GetDriveType(path)
			if dt == windows.DRIVE_FIXED || dt == windows.DRIVE_REMOTE || dt == windows.DRIVE_REMOVABLE {
				if _, statErr := os.Stat(root); statErr == nil {
					roots = append(roots, root)
				}
			}
		}
	}
	if len(roots) == 0 {
		return []string{`C:\`}
	}
	return roots
}
