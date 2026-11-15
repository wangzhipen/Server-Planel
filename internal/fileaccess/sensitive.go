package fileaccess

import (
	"errors"
	"path"
	"strings"
)

// sensitiveFiles hold password hashes, private keys or the panel's own
// secrets. Reading them needs manage permission on the host, because a
// copy of any of them is as good as root (or as the panel's master key).
var sensitiveFiles = map[string]bool{
	"/etc/shadow": true, "/etc/shadow-": true, "/etc/gshadow": true, "/etc/gshadow-": true,
	"/etc/security/opasswd": true, "/etc/sudoers": true,
}

// sensitiveTrees are directories whose whole contents are secret.
var sensitiveTrees = []string{
	"/etc/ssl/private/", "/etc/pki/tls/private/", "/etc/letsencrypt/archive/", "/etc/letsencrypt/live/", "/etc/letsencrypt/accounts/",
	"/var/lib/server-panel/", "/var/lib/server-panel-agent/", "/etc/server-panel-agent/", "/etc/server-panel/secrets/",
	"/var/lib/postgresql/", "/var/lib/mysql/", "/var/lib/redis/",
	"c:/programdata/serverpanel/",
}

// sensitiveNames are file names that are secret wherever they are.
var sensitiveNames = []string{
	"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "id_ecdsa_sk", "id_ed25519_sk",
	"identity", ".pgpass", ".my.cnf", ".netrc", ".git-credentials",
}

// SensitiveArchiveExcludes are name patterns left out of archives made by
// members without manage permission, so a folder archive cannot carry the
// files Sensitive guards.
var SensitiveArchiveExcludes = []string{
	"shadow", "shadow-", "gshadow", "gshadow-", "opasswd",
	"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "id_ecdsa_sk", "id_ed25519_sk",
	"ssh_host_*_key", "server-panel*.env", "*.key", "privkey*.pem", ".pgpass", ".my.cnf", ".netrc", ".git-credentials",
}

// Sensitive reports whether reading path would expose a credential: password
// hashes, SSH and TLS private keys, database and panel data, or the panel
// environment file that holds the master key. Linux and Windows paths.
func Sensitive(value string) bool {
	clean := strings.ReplaceAll(strings.TrimSpace(value), `\`, "/")
	if clean == "" {
		return false
	}
	windows := len(clean) >= 2 && clean[1] == ':'
	if windows {
		clean = strings.ToLower(clean)
	}
	clean = path.Clean(clean)
	if sensitiveFiles[clean] {
		return true
	}
	for _, tree := range sensitiveTrees {
		if strings.HasPrefix(clean+"/", tree) {
			return true
		}
	}
	base := path.Base(clean)
	for _, name := range sensitiveNames {
		if base == name {
			return true
		}
	}
	dir := path.Dir(clean)
	switch {
	case strings.HasPrefix(clean, "/etc/server-panel") && strings.HasSuffix(base, ".env"):
		return true
	case dir == "/etc/ssh" && strings.HasPrefix(base, "ssh_host_") && strings.HasSuffix(base, "_key"):
		return true
	case strings.HasPrefix(base, "privkey") && strings.HasSuffix(base, ".pem"):
		return true
	case strings.HasSuffix(base, ".key"):
		return true
	case strings.HasSuffix(dir, "/.ssh") && !strings.HasSuffix(base, ".pub") && base != "known_hosts" && base != "known_hosts.old" && base != "authorized_keys" && base != "config":
		// Private keys under ~/.ssh may have any name.
		return true
	}
	return false
}

// Forbidden reports whether path may not be read through the file manager
// by anyone: the panel environment file holds the master key that decrypts
// every stored credential. Administrators use the terminal for it.
func Forbidden(value string) bool {
	clean := path.Clean(strings.ReplaceAll(strings.TrimSpace(value), `\`, "/"))
	return clean == "/etc/server-panel.env"
}

// AnySensitive reports whether any of paths is Sensitive.
func AnySensitive(paths ...string) bool {
	for _, item := range paths {
		if Sensitive(item) {
			return true
		}
	}
	return false
}

// ErrSensitive refuses a sensitive path to a member without manage permission.
var ErrSensitive = errors.New("读取这个文件需要该主机的管理权限")

// ErrForbidden refuses the panel environment file to everyone.
var ErrForbidden = errors.New("面板主密钥文件不能通过文件管理读取，请使用终端")

// CheckRead refuses paths that are Forbidden, and Sensitive paths unless
// canManage reports manage permission on the host. canManage is only called
// when a sensitive path is present.
func CheckRead(canManage func() bool, paths ...string) error {
	for _, item := range paths {
		if Forbidden(item) {
			return ErrForbidden
		}
	}
	if AnySensitive(paths...) && (canManage == nil || !canManage()) {
		return ErrSensitive
	}
	return nil
}

// RequestPaths lists every path a file request names: its path, target and
// archive sources.
func RequestPaths(value, target string, sources []string) []string {
	out := make([]string, 0, 2+len(sources))
	for _, item := range append([]string{value, target}, sources...) {
		if strings.TrimSpace(item) != "" {
			out = append(out, item)
		}
	}
	return out
}
