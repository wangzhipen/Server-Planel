//go:build windows

package agentclient

import (
	"os"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

var ErrFilePath = fileaccess.ErrDenied

// CanonicalTestPath is retained for compatibility with the Windows Agent test
// seam; actual roots come from per-Agent configuration, not source constants.
func CanonicalTestPath(value string) (string, error) {
	roots := strings.FieldsFunc(os.Getenv("PANEL_AGENT_ALLOWED_ROOTS"), func(r rune) bool { return r == ';' })
	return fileaccess.Policy{AllowedRoots: roots}.Resolve(value)
}
