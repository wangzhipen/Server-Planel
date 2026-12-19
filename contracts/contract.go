package contracts

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"sort"
)

//go:embed account.yaml host.yaml docker.yaml mcp.yaml ai.yaml dashboard.yaml plugin.yaml deployment.yaml session.yaml credential.yaml appcenter.yaml backup.yaml workflows.yaml software.yaml system.yaml database.yaml remote_desktop.yaml monitoring.yaml runtime.yaml vmlab.yaml market.yaml portmap.yaml security.yaml probe.yaml sitessl.yaml cron.yaml k8s.yaml storage.yaml dbreplica.yaml hostapps.yaml host_accounts.yaml
var files embed.FS

func HostYAML() []byte {
	data, _ := files.ReadFile("host.yaml")
	return data
}

// Sources returns the immutable V8 API contract sources. The map is copied so
// callers cannot mutate the embedded contract data used by the hash.
func Sources() map[string][]byte {
	names := []string{"account.yaml", "ai.yaml", "appcenter.yaml", "backup.yaml", "credential.yaml", "cron.yaml", "dashboard.yaml", "database.yaml", "dbreplica.yaml", "deployment.yaml", "docker.yaml", "host.yaml", "hostapps.yaml", "host_accounts.yaml", "k8s.yaml", "market.yaml", "mcp.yaml", "monitoring.yaml", "plugin.yaml", "portmap.yaml", "probe.yaml", "remote_desktop.yaml", "security.yaml", "sitessl.yaml", "runtime.yaml", "session.yaml", "software.yaml", "storage.yaml", "system.yaml", "vmlab.yaml", "workflows.yaml"}
	result := make(map[string][]byte, len(names))
	for _, name := range names {
		data, _ := files.ReadFile(name)
		result[name] = append([]byte(nil), data...)
	}
	return result
}

func Hash() string {
	return hashSources(Sources())
}

// hashSources normalizes checkout line endings before hashing. Go embeds the
// working-tree bytes, so Windows CRLF checkouts otherwise produce a different
// API identity from Linux release archives of the same Git commit.
func hashSources(sources map[string][]byte) string {
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	hasher := sha256.New()
	for _, name := range names {
		_, _ = hasher.Write([]byte(name))
		_, _ = hasher.Write([]byte{0})
		canonical := bytes.ReplaceAll(sources[name], []byte("\r\n"), []byte("\n"))
		_, _ = hasher.Write(canonical)
		_, _ = hasher.Write([]byte{0})
	}
	digest := hasher.Sum(nil)
	return hex.EncodeToString(digest)
}
