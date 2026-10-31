package fileaccess

import "strings"

// protectedPaths cannot be deleted, moved or renamed from the file manager.
// Their contents can: /etc/nginx is an ordinary folder, /etc is not.
var protectedPaths = map[string]bool{
	"/": true, "/bin": true, "/boot": true, "/dev": true, "/etc": true, "/home": true, "/lib": true, "/lib32": true,
	"/lib64": true, "/libx32": true, "/media": true, "/mnt": true, "/opt": true, "/proc": true, "/root": true,
	"/run": true, "/sbin": true, "/srv": true, "/sys": true, "/tmp": true, "/usr": true, "/var": true,
	"/usr/bin": true, "/usr/include": true, "/usr/lib": true, "/usr/lib64": true, "/usr/libexec": true, "/usr/local": true,
	"/usr/sbin": true, "/usr/share": true, "/usr/local/bin": true, "/usr/local/sbin": true, "/usr/local/libexec": true,
	"/var/lib": true, "/var/log": true, "/var/run": true, "/var/spool": true, "/var/tmp": true, "/var/cache": true, "/var/www": true,
	"/etc/systemd": true, "/etc/ssh": true, "/etc/pam.d": true, "/etc/sudoers.d": true, "/etc/ssl": true, "/etc/default": true,
	"/etc/passwd": true, "/etc/shadow": true, "/etc/group": true, "/etc/gshadow": true, "/etc/fstab": true, "/etc/sudoers": true,
	"/etc/hosts": true, "/etc/resolv.conf": true, "/etc/crontab": true,
	"/opt/server-panel": true, "/opt/server-panel/apps": true, "/opt/server-panel/compose": true,
	"/etc/server-panel": true, "/etc/server-panel/compose": true, "/var/lib/server-panel": true, "/var/lib/server-panel/data": true,
	"/var/lib/docker": true, "/var/lib/mysql": true, "/var/lib/postgresql": true,
	// Windows, compared in lower case.
	"c:/": true, "c:/windows": true, "c:/program files": true, "c:/program files (x86)": true, "c:/programdata": true, "c:/users": true,
	"c:/programdata/serverpanel": true, "c:/program files/serverpanel": true,
}

// protectedTrees are removed from entirely: kernel interfaces, and the files
// that keep this Agent and its panel running.
var protectedTrees = []string{
	"/proc/", "/sys/", "/dev/", "/boot/",
	"/usr/local/libexec/server-panel", "/etc/server-panel-", "/etc/systemd/system/server-panel",
	"c:/windows/", "c:/programdata/serverpanel/", "c:/program files/serverpanel/",
}

// Protected reports whether deleting or moving path would break the host or
// its Agent. It takes Linux or Windows paths, from either transport.
func Protected(path string) bool {
	clean := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	// Linux paths are case-sensitive, but no real path differs from a
	// protected one only by case, and refusing one here is harmless.
	if len(clean) > 1 {
		if trimmed := strings.TrimRight(clean, "/"); trimmed != "" && !strings.HasSuffix(trimmed, ":") {
			clean = trimmed
		}
	}
	if len(clean) == 2 && clean[1] == ':' {
		return true
	}
	if len(clean) == 3 && clean[1] == ':' && clean[2] == '/' {
		return true
	}
	if protectedPaths[clean] {
		return true
	}
	for _, tree := range protectedTrees {
		if strings.HasPrefix(clean, tree) {
			return true
		}
	}
	return false
}
