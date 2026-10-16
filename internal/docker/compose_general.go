package docker

import (
	pathpkg "path"
	"strings"
)

// Compose projects that already exist on a server (started by hand with
// `docker compose up` somewhere) are managed in place: any compose file with
// a standard name outside the system directories may be validated, inspected,
// started, stopped, restarted or taken down. `docker compose ls` finds them.

var composeFileNames = map[string]bool{"compose.yaml": true, "compose.yml": true, "docker-compose.yml": true, "docker-compose.yaml": true}

// GeneralComposePath reports whether value is an absolute, clean path to a
// standard compose file outside the protected system directories.
func GeneralComposePath(value string) bool {
	if value == "" || len(value) > 1024 || !pathpkg.IsAbs(value) || pathpkg.Clean(value) != value || strings.ContainsAny(value, "\x00\n\r") {
		return false
	}
	if !composeFileNames[pathpkg.Base(value)] {
		return false
	}
	dir := pathpkg.Dir(value)
	return dir != "/" && !ProtectedHostPath(dir)
}

// ComposeProjectName mirrors Compose's default project name: the compose
// file's directory name, lower-cased, keeping only [a-z0-9_-].
func ComposeProjectName(composeFile string) string {
	base := strings.ToLower(pathpkg.Base(pathpkg.Dir(strings.TrimSpace(composeFile))))
	var out strings.Builder
	for _, char := range base {
		if char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '_' || char == '-' {
			out.WriteRune(char)
		}
	}
	return strings.TrimLeft(out.String(), "_-")
}

// ComposeVerb is the compose sub-command for a compose_* action.
func ComposeVerb(action string) []string {
	return map[string][]string{
		"compose_validate": {"config"},
		"compose_services": {"config", "--services"},
		"compose_ps":       {"ps", "--all", "--format", "json"},
		"compose_pull":     {"pull"},
		"compose_up":       {"up", "-d"},
		"compose_down":     {"down"},
		"compose_start":    {"start"},
		"compose_stop":     {"stop"},
		"compose_restart":  {"restart"},
	}[strings.ToLower(strings.TrimSpace(action))]
}

// ComposeListArgs lists every Compose project Docker knows about, including
// stopped ones (Compose v2).
var ComposeListArgs = []string{"compose", "ls", "--all", "--format", "json"}
